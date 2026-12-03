package cliproxyapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider/claude"
	"opentracker/internal/provider/codex"
)

func isolateProxyProviderEnvironment(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv(EnvKey, "")
	t.Setenv(EnvURL, "")
}

func int64Ptr(value int64) *int64 { return &value }

func TestFetchCodexCredentials(t *testing.T) {
	isolateProxyProviderEnvironment(t)
	idToken := map[string]any{"chatgpt_account_id": "acct-1"}
	var apiCall map[string]any
	var usageCall map[string]any
	resetCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer management-secret" {
			t.Errorf("management authorization missing")
		}
		switch r.URL.Path {
		case "/v8/management/credentials":
			credentials, _ := json.Marshal(map[string]any{"files": []any{
				map[string]any{"name": "codex.json", "auth_index": "idx-1", "type": "codex", "email": "same@example.test", "metadata": map[string]any{"id_token": idToken}},
				map[string]any{"name": "codex-two.json", "authIndex": "idx-2", "provider": "codex", "email": "same@example.test", "id_token": map[string]any{"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct-2"}}},
				map[string]any{"name": "off.json", "auth_index": "idx-3", "provider": "claude"},
			}})
			_, _ = w.Write(credentials)
		case "/v8/management/requests/api-call":
			if err := json.NewDecoder(r.Body).Decode(&apiCall); err != nil {
				t.Error(err)
			}
			if apiCall["url"] == resetCreditsURL {
				resetCalls++
			} else {
				encoded, _ := json.Marshal(apiCall)
				_ = json.Unmarshal(encoded, &usageCall)
			}
			_, _ = w.Write([]byte(`{"status_code":200,"body":"{\"plan_type\":\"plus\",\"rate_limit\":{\"primary_window\":{\"used_percent\":25}},\"rate_limit_reset_credits\":{\"available_count\":3}}"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv(EnvURL, server.URL)
	t.Setenv(EnvKey, "management-secret")
	accounts, failures, err := FetchCodexWithConfig(context.Background(), &config.Config{Providers: map[string]json.RawMessage{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(failures) != 0 || len(accounts) != 2 {
		t.Fatalf("accounts=%d failures=%d", len(accounts), len(failures))
	}
	if resetCalls != 2 {
		t.Fatalf("reset-credit requests=%d, want 1 per Codex account", resetCalls)
	}
	usage, ok := accounts[0].Usage.(codex.UsageSnapshot)
	if accounts[0].ID != "acct-1" || accounts[0].Email != "same@example.test" || !accounts[0].ResetSelectorSafe || !ok || usage.Plan != "plus" || accounts[1].ID != "acct-2" || !accounts[1].ResetSelectorSafe {
		t.Fatalf("unexpected account: %+v", accounts[0])
	}
	if accounts[0].ResetTarget == nil || accounts[0].ResetTarget.AccountID != "acct-1" || accounts[0].ResetTarget.AuthIndex != "idx-1" {
		t.Fatalf("missing verified reset target: %#v", accounts[0].ResetTarget)
	}
	if usageCall["method"] != "GET" || usageCall["url"] != usageURL || usageCall["authIndex"] != "idx-2" {
		t.Fatalf("unexpected usage request: %#v", usageCall)
	}
	header := usageCall["header"].(map[string]any)
	if header["Authorization"] != "Bearer $TOKEN$" || header["Content-Type"] != "application/json" || header["User-Agent"] != requestUserAgent || header["Chatgpt-Account-Id"] != "acct-2" {
		t.Fatalf("unexpected headers: %#v", header)
	}
	serialized, _ := json.Marshal(accounts)
	transport, _ := json.Marshal(accountTransport(accounts[0]))
	if strings.Contains(strings.ToLower(string(serialized)+string(transport)), "observedat") {
		t.Fatal("observation time appeared in legacy JSON")
	}
	if strings.Contains(string(serialized), "management-secret") || strings.Contains(string(serialized), "chatgpt_account_id\":\"acct-1\"") || strings.Contains(string(serialized), "resetSelectorSafe") {
		t.Fatal("credential leaked into account result")
	}
}

func TestFetchCodexResetCreditsFallback(t *testing.T) {
	for _, tc := range []struct {
		name          string
		response      string
		status        int
		wantAvailable *int64
		wantCredits   int
	}{
		{name: "integer", response: `{"available_count":4,"credits":[{"reset_type":"codex_rate_limits","status":"available","expires_at":"2026-04-05T06:07:08Z"},{"reset_type":"codex_rate_limits","status":"available","expires_at":null}]}`, status: http.StatusOK, wantAvailable: int64Ptr(4), wantCredits: 2},
		{name: "zero", response: `{"available_count":0}`, status: http.StatusOK, wantAvailable: int64Ptr(0)},
		{name: "absent", response: `{}`, status: http.StatusOK},
		{name: "null", response: `{"available_count":null}`, status: http.StatusOK},
		{name: "rate limited", response: `private response`, status: http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateProxyProviderEnvironment(t)
			resetCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v8/management/credentials" {
					_, _ = w.Write([]byte(`{"files":[{"auth_index":"codex-1","provider":"codex","chatgpt_account_id":"acct-1"}]}`))
					return
				}
				var request apiCallRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					return
				}
				switch request.URL {
				case usageURL:
					_, _ = w.Write([]byte(`{"status_code":200,"body":"{\"plan_type\":\"plus\",\"rate_limit\":{\"primary_window\":{\"used_percent\":25}}}"}`))
				case resetCreditsURL:
					resetCalls++
					if request.Method != http.MethodGet || request.AuthIndex != "codex-1" {
						t.Errorf("unexpected reset request: %+v", request)
					}
					if request.Header["Authorization"] != "Bearer $TOKEN$" || request.Header["Accept"] != "application/json" || request.Header["OpenAI-Beta"] != "codex-1" || request.Header["Originator"] != "Codex Desktop" || request.Header["Chatgpt-Account-Id"] != "acct-1" {
						t.Errorf("unexpected reset request headers: %+v", request.Header)
					}
					body, _ := json.Marshal(tc.response)
					_, _ = fmt.Fprintf(w, `{"status_code":%d,"body":%s}`, tc.status, body)
				default:
					t.Errorf("unexpected upstream URL %q", request.URL)
				}
			}))
			defer server.Close()
			t.Setenv(EnvURL, server.URL)
			t.Setenv(EnvKey, "management-test-key")

			accounts, failures, err := FetchCodexWithConfig(t.Context(), &config.Config{Providers: map[string]json.RawMessage{}})
			if err != nil || len(failures) != 0 || len(accounts) != 1 {
				t.Fatalf("accounts=%d failures=%v err=%v", len(accounts), failures, err)
			}
			if resetCalls != 1 {
				t.Fatalf("reset-credit requests=%d, want 1", resetCalls)
			}
			usage, ok := accounts[0].Usage.(codex.UsageSnapshot)
			if !ok || usage.Primary == nil || usage.ResetCredits == nil && tc.wantAvailable != nil {
				t.Fatalf("Codex usage = %#v", accounts[0].Usage)
			}
			if tc.wantAvailable == nil {
				if usage.ResetCredits != nil {
					t.Fatalf("ResetCredits = %#v, want absent", usage.ResetCredits)
				}
				return
			}
			if usage.ResetCredits.Available == nil || *usage.ResetCredits.Available != *tc.wantAvailable {
				t.Fatalf("ResetCredits = %#v, want available=%d", usage.ResetCredits, *tc.wantAvailable)
			}
			if len(usage.ResetCredits.Credits) != tc.wantCredits {
				t.Fatalf("reset-credit details=%#v, want %d", usage.ResetCredits.Credits, tc.wantCredits)
			}
		})
	}
}

func TestFetchFinishesCoreUsageBeforeOptionalResetCredits(t *testing.T) {
	for _, stop := range []string{"timeout", "upstream enrichment 429", "management enrichment 429", "upstream usage 429", "management usage 429"} {
		t.Run(stop, func(t *testing.T) {
			isolateProxyProviderEnvironment(t)
			var mu sync.Mutex
			var calls []string
			var enrichmentStarted time.Time
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v8/management/credentials" {
					_, _ = w.Write([]byte(`{"files":[{"auth_index":"z","provider":"codex","chatgpt_account_id":"acct-z"},{"auth_index":"a","provider":"codex","chatgpt_account_id":"acct-a"},{"auth_index":"b","provider":"codex","chatgpt_account_id":"acct-b"}]}`))
					return
				}
				var request apiCallRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				calls = append(calls, request.URL+" "+request.AuthIndex)
				mu.Unlock()
				switch request.URL {
				case usageURL:
					if request.AuthIndex == "a" {
						switch stop {
						case "upstream usage 429":
							_, _ = w.Write([]byte(`{"status_code":429}`))
							return
						case "management usage 429":
							w.WriteHeader(http.StatusTooManyRequests)
							return
						}
					}
					_, _ = w.Write([]byte(`{"status_code":200,"body":{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":25}},"rate_limit_reset_credits":{"available_count":2,"applicable_available_count":1}}}`))
				case resetCreditsURL:
					mu.Lock()
					enrichmentStarted = time.Now()
					mu.Unlock()
					if request.AuthIndex != "z" {
						t.Errorf("unexpected enrichment for %q", request.AuthIndex)
						return
					}
					switch stop {
					case "timeout":
						<-r.Context().Done()
					case "upstream enrichment 429":
						_, _ = w.Write([]byte(`{"status_code":429}`))
					case "management enrichment 429":
						w.WriteHeader(http.StatusTooManyRequests)
					}
				default:
					t.Errorf("unexpected upstream URL %q", request.URL)
				}
			}))
			defer server.Close()
			t.Setenv(EnvURL, server.URL)
			t.Setenv(EnvKey, "management-test-key")

			accounts, failures, err := FetchCodexWithConfig(t.Context(), &config.Config{})
			wantIndexes := []string{"a", "b", "z"}
			wantCalls := []string{usageURL + " z", usageURL + " a", usageURL + " b", resetCreditsURL + " z"}
			wantFailures := 0
			if strings.HasSuffix(stop, "usage 429") {
				wantIndexes = wantIndexes[1:]
				wantCalls = wantCalls[:3]
				wantFailures = 1
			}
			if err != nil || len(failures) != wantFailures || len(accounts) != len(wantIndexes) {
				t.Fatalf("accounts=%d failures=%v err=%v", len(accounts), failures, err)
			}
			if wantFailures != 0 && (failures[0].Account != 2 || failures[0].Provider != "codex") {
				t.Fatalf("failure = %+v, want Codex credential 2", failures[0])
			}
			mu.Lock()
			gotCalls := slices.Clone(calls)
			started := enrichmentStarted
			mu.Unlock()
			if !slices.Equal(gotCalls, wantCalls) {
				t.Fatalf("requests = %v, want %v", gotCalls, wantCalls)
			}
			for i, idx := range wantIndexes {
				account := accounts[i]
				if account.ObservedAt.IsZero() || (!started.IsZero() && account.ObservedAt.After(started)) {
					t.Fatalf("observation time for %q = %s, optional enrichment started at %s", idx, account.ObservedAt, started)
				}
				if account.AuthIndex != idx || account.ResetTarget == nil || account.ResetTarget.AuthIndex != idx || account.ResetTarget.AccountID != "acct-"+idx {
					t.Fatalf("account %d = %+v, want reset target for %q", i, account, idx)
				}
				usage := account.Usage.(codex.UsageSnapshot)
				credits := usage.ResetCredits
				if usage.Primary == nil || credits == nil || credits.Available == nil || *credits.Available != 2 || credits.Applicable == nil || *credits.Applicable != 1 {
					t.Fatalf("usage for %q = %+v; want core usage and inline reset credits", idx, usage)
				}
			}
		})
	}
}

func TestFetchCodexResetCreditsWithoutQuotaWindows(t *testing.T) {
	isolateProxyProviderEnvironment(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v8/management/credentials" {
			_, _ = w.Write([]byte(`{"files":[{"auth_index":"codex-1","provider":"codex"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"status_code":200,"body":"{\"rate_limit_reset_credits\":{\"available_count\":2,\"applicable_available_count\":1}}"}`))
	}))
	defer server.Close()
	t.Setenv(EnvURL, server.URL)
	t.Setenv(EnvKey, "management-test-key")

	accounts, failures, err := FetchCodexWithConfig(t.Context(), &config.Config{Providers: map[string]json.RawMessage{}})
	if err != nil || len(failures) != 0 || len(accounts) != 1 {
		t.Fatalf("accounts=%d failures=%v err=%v", len(accounts), failures, err)
	}
	usage, ok := accounts[0].Usage.(codex.UsageSnapshot)
	if !ok || usage.ResetCredits == nil || usage.ResetCredits.Available == nil || *usage.ResetCredits.Available != 2 || usage.ResetCredits.Applicable == nil || *usage.ResetCredits.Applicable != 1 {
		t.Fatalf("Codex usage = %#v", accounts[0].Usage)
	}
}

func TestFetchMixedCodexAndClaudeCredentials(t *testing.T) {
	isolateProxyProviderEnvironment(t)
	var calls []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v8/management/credentials" {
			_, _ = w.Write([]byte(`{"files":[{"auth_index":"codex-1","provider":"codex"},{"auth_index":"claude-1","type":"claude","email":"same@example.test"},{"auth_index":"disabled","provider":"claude","disabled":true},{"auth_index":"ignored","provider":"gemini"}]}`))
			return
		}
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		calls = append(calls, request)
		if request["url"] == claudeUsageURL {
			_, _ = w.Write([]byte(`{"status_code":200,"body":"{\"five_hour\":{\"utilization\":42}}"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status_code":200,"body":"{\"plan_type\":\"plus\",\"rate_limit_reset_credits\":{\"available_count\":2}}"}`))
	}))
	defer server.Close()
	t.Setenv(EnvURL, server.URL)
	t.Setenv(EnvKey, "management-test-key")
	accounts, failures, err := FetchWithConfig(t.Context(), &config.Config{Providers: map[string]json.RawMessage{}})
	if err != nil || len(failures) != 0 || len(accounts) != 2 {
		t.Fatalf("accounts=%d failures=%v err=%v", len(accounts), failures, err)
	}
	if accounts[0].AccountProvider != "claude" || accounts[0].Email != "same@example.test" || accounts[1].AccountProvider != "codex" {
		t.Fatalf("unexpected mixed results: %+v", accounts)
	}
	claudeUsage, ok := accounts[0].Usage.(claude.UsageSnapshot)
	if !ok || claudeUsage.FiveHour == nil || claudeUsage.FiveHour.UsedPercent != 42 {
		t.Fatalf("Claude parser result = %#v", accounts[0].Usage)
	}
	if len(calls) != 3 {
		t.Fatalf("api-call count=%d want 3", len(calls))
	}
	claudeCall := calls[1]
	if claudeCall["url"] != claudeUsageURL || claudeCall["authIndex"] != "claude-1" {
		t.Fatalf("unexpected Claude request: %#v", claudeCall)
	}
	headers := claudeCall["header"].(map[string]any)
	if headers["Authorization"] != "Bearer $TOKEN$" || headers["anthropic-beta"] != "oauth-2025-04-20" || headers["Accept"] != "application/json" || headers["Content-Type"] != "application/json" || headers["User-Agent"] != "claude-cli/2.1.280 (external, cli)" {
		t.Fatalf("unexpected Claude headers: %#v", headers)
	}
}

func TestClaudeFilterAndRateLimitFailure(t *testing.T) {
	isolateProxyProviderEnvironment(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v8/management/credentials" {
			_, _ = w.Write([]byte(`{"files":[{"auth_index":"codex","provider":"codex"},{"auth_index":"claude","provider":"claude"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"status_code":429,"body":"private error body"}`))
	}))
	defer server.Close()
	t.Setenv(EnvURL, server.URL)
	t.Setenv(EnvKey, "management-test-key")
	accounts, failures, err := FetchClaudeWithConfig(t.Context(), &config.Config{Providers: map[string]json.RawMessage{}})
	if err != nil || len(accounts) != 0 || len(failures) != 1 || failures[0].Provider != "claude" {
		t.Fatalf("accounts=%v failures=%v err=%v", accounts, failures, err)
	}
	if !strings.Contains(failures[0].Err.Error(), "HTTP 429") || !strings.Contains(failures[0].Err.Error(), "retry later") || strings.Contains(failures[0].Err.Error(), "private") {
		t.Fatalf("unsafe/incomplete rate-limit error: %v", failures[0].Err)
	}
}

func TestClaudeUsageWithoutQuotaWindowsFails(t *testing.T) {
	isolateProxyProviderEnvironment(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v8/management/credentials" {
			_, _ = w.Write([]byte(`{"files":[{"auth_index":"claude-empty","provider":"claude"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"status_code":200,"body":"{}"}`))
	}))
	defer server.Close()
	t.Setenv(EnvURL, server.URL)
	t.Setenv(EnvKey, "management-test-key")
	accounts, failures, err := FetchClaudeWithConfig(context.Background(), &config.Config{Providers: map[string]json.RawMessage{}})
	if err != nil || len(accounts) != 0 || len(failures) != 1 || !strings.Contains(failures[0].Err.Error(), "no quota windows") {
		t.Fatalf("accounts=%v failures=%v err=%v", accounts, failures, err)
	}
}

func TestEndpointRejectsUnsafeURLs(t *testing.T) {
	isolateProxyProviderEnvironment(t)
	for _, raw := range []string{"http://example.test:8317", "http://127.0.0.1:8317@evil.test", "http://127.0.0.1:8317?x=1"} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv(EnvURL, raw)
			if _, err := endpoint(); err == nil {
				t.Fatal("expected URL rejection")
			}
		})
	}
}

func TestFetchRejectsMalformedListsPartialFailuresAndRedirects(t *testing.T) {
	isolateProxyProviderEnvironment(t)
	for _, tc := range []struct{ name, list, status, want string }{
		{"missing-files", `{}`, ``, "no files list"},
		{"null-files", `{"files":null}`, ``, "no files list"},
		{"bad-files", `{"files":{}}`, ``, "invalid files list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(tc.list)) }))
			defer s.Close()
			t.Setenv(EnvURL, s.URL)
			t.Setenv(EnvKey, "secret")
			_, _, err := Fetch(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v want %q", err, tc.want)
			}
		})
	}
	t.Run("partial", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v8/management/credentials" {
				_, _ = w.Write([]byte(`{"files":[{"auth_index":"good","provider":"codex"},{"auth_index":"bad","provider":"codex"}]}`))
				return
			}
			var request map[string]any
			_ = json.NewDecoder(r.Body).Decode(&request)
			if request["authIndex"] == "bad" {
				_, _ = w.Write([]byte(`{"status_code":403,"body":"sensitive upstream error"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status_code":200,"body":"{\"plan_type\":\"plus\"}"}`))
		}))
		defer s.Close()
		t.Setenv(EnvURL, s.URL)
		t.Setenv(EnvKey, "secret")
		accounts, failures, err := Fetch(context.Background())
		if err != nil || len(accounts) != 1 || len(failures) != 1 || failures[0].Account != 2 {
			t.Fatalf("accounts=%d failures=%d err=%v", len(accounts), len(failures), err)
		}
		if strings.Contains(failures[0].Err.Error(), "sensitive") {
			t.Fatal("upstream response leaked")
		}
	})
	t.Run("malformed usage body", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v8/management/credentials" {
				_, _ = w.Write([]byte(`{"files":[{"auth_index":"one","provider":"codex"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"status_code":200,"body":"not-json"}`))
		}))
		defer s.Close()
		t.Setenv(EnvURL, s.URL)
		t.Setenv(EnvKey, "secret")
		accounts, failures, err := Fetch(context.Background())
		if err != nil || len(accounts) != 0 || len(failures) != 1 || !strings.Contains(failures[0].Err.Error(), "invalid Codex usage") {
			t.Fatalf("accounts=%d failures=%v err=%v", len(accounts), failures, err)
		}
	})
	t.Run("oversized response", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", maxResponseSize+1)))
		}))
		defer s.Close()
		t.Setenv(EnvURL, s.URL)
		t.Setenv(EnvKey, "secret")
		_, _, err := Fetch(context.Background())
		if err == nil || !strings.Contains(err.Error(), "size limit") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("redirect", func(t *testing.T) {
		called := false
		target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
		defer target.Close()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) }))
		defer server.Close()
		t.Setenv(EnvURL, server.URL)
		t.Setenv(EnvKey, "secret")
		_, _, err := Fetch(context.Background())
		if err == nil || called {
			t.Fatalf("redirect followed or not rejected: called=%v err=%v", called, err)
		}
	})
}

func TestAccountIDUsesOnlyAuthoritativeClaims(t *testing.T) {
	isolateProxyProviderEnvironment(t)
	if got := accountID(credential{IDToken: map[string]any{"chatgpt_account_id": "acct-object"}}); got != "acct-object" {
		t.Fatalf("got %q", got)
	}
	if got := accountID(credential{Email: "acct-object"}); got != "" {
		t.Fatalf("email used as account ID: %q", got)
	}
	if got := accountID(credential{IDToken: map[string]any{"email": "acct-object"}}); got != "" {
		t.Fatalf("email claim used as account ID: %q", got)
	}
}

func TestMarkSafeResetSelectors(t *testing.T) {
	for _, tc := range []struct {
		name        string
		credentials []credential
		want        []bool
	}{
		{name: "unique codex account", credentials: []credential{{AuthIndex: "idx", Provider: "codex", ChatGPTAccountID: "acct"}}, want: []bool{true}},
		{name: "missing account ID", credentials: []credential{{AuthIndex: "idx", Provider: "codex"}}, want: []bool{false}},
		{name: "duplicate account ID", credentials: []credential{{AuthIndex: "one", Provider: "codex", ChatGPTAccountID: "acct"}, {AuthIndex: "two", Type: "codex", ChatGPTAccountID: "acct"}}, want: []bool{false, false}},
		{name: "duplicate index across providers", credentials: []credential{{AuthIndex: "same", Provider: "codex", ChatGPTAccountID: "acct"}, {AuthIndex: "same", Provider: "claude"}}, want: []bool{false, false}},
		{name: "conflicting auth fields", credentials: []credential{{AuthIndex: "one", AuthIndexCamel: "two", Provider: "codex", ChatGPTAccountID: "acct"}}, want: []bool{false}},
		{name: "conflicting account claims", credentials: []credential{{AuthIndex: "idx", Provider: "codex", ChatGPTAccountID: "acct-one", ChatGPTAccountIDCamel: "acct-two"}}, want: []bool{false}},
		{name: "top-level token claim with empty auth object", credentials: []credential{{AuthIndex: "idx", Provider: "codex", IDToken: map[string]any{"chatgpt_account_id": "acct", "https://api.openai.com/auth": map[string]any{}}}}, want: []bool{true}},
		{name: "empty snake-case token claim with camel-case claim", credentials: []credential{{AuthIndex: "idx", Provider: "codex", IDToken: map[string]any{"chatgpt_account_id": "", "chatgptAccountId": "acct"}}}, want: []bool{true}},
		{name: "conflicting top-level and nested token claims", credentials: []credential{{AuthIndex: "idx", Provider: "codex", IDToken: map[string]any{"chatgpt_account_id": "acct-one", "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct-two"}}}}, want: []bool{false}},
		{name: "provider types conflict", credentials: []credential{{AuthIndex: "idx", Provider: "codex", Type: "claude", ChatGPTAccountID: "acct"}}, want: []bool{false}},
		{name: "conflicting row taints duplicate ID", credentials: []credential{{AuthIndex: "one", Provider: "codex", ChatGPTAccountID: "acct-a"}, {AuthIndex: "two", Provider: "codex", Type: "claude", ChatGPTAccountID: "acct-a"}}, want: []bool{false, false}},
		{name: "unsupported provider", credentials: []credential{{AuthIndex: "idx", Provider: "gemini", ChatGPTAccountID: "acct"}}, want: []bool{false}},
		{name: "malformed token claims", credentials: []credential{{AuthIndex: "idx", Provider: "codex", ChatGPTAccountID: "acct", IDToken: "not-a-jwt"}}, want: []bool{false}},
		{name: "collect ID after invalid metadata", credentials: []credential{{AuthIndex: "one", Provider: "codex", ChatGPTAccountID: "acct-a"}, {AuthIndex: "two", Provider: "codex", Metadata: map[string]any{"chatgpt_account_id": 42}, Attributes: map[string]any{"chatgpt_account_id": "acct-a"}}}, want: []bool{false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markSafeResetSelectors(tc.credentials)
			for i, want := range tc.want {
				if got := tc.credentials[i].ResetSelectorSafe; got != want {
					t.Errorf("credential %d selector safe=%t, want %t", i, got, want)
				}
			}
		})
	}
}

func TestFetchEmitsOnlyVerifiedResetTargets(t *testing.T) {
	for _, tc := range []struct {
		name      string
		files     string
		wantCount int
		wantSafe  int
	}{
		{name: "single credential", files: `{"files":[{"auth_index":"one","provider":"codex","chatgpt_account_id":"acct-a"}]}`, wantCount: 1, wantSafe: 1},
		{name: "duplicate auth index", files: `{"files":[{"auth_index":"same","provider":"codex","chatgpt_account_id":"acct-a"},{"auth_index":"same","provider":"codex","chatgpt_account_id":"acct-b"}]}`, wantCount: 2},
		{name: "duplicate account ID", files: `{"files":[{"auth_index":"one","provider":"codex","chatgpt_account_id":"acct-a"},{"auth_index":"two","provider":"codex","chatgpt_account_id":"acct-a"}]}`, wantCount: 2},
		{name: "conflicting auth fields", files: `{"files":[{"auth_index":"one","authIndex":"two","provider":"codex","chatgpt_account_id":"acct-a"}]}`, wantCount: 1},
		{name: "top-level token claim with empty auth object", files: `{"files":[{"auth_index":"one","provider":"codex","id_token":{"chatgpt_account_id":"acct-a","https://api.openai.com/auth":{}}}]}`, wantCount: 1, wantSafe: 1},
		{name: "empty snake-case token claim with camel-case claim", files: `{"files":[{"auth_index":"one","provider":"codex","id_token":{"chatgpt_account_id":"","chatgptAccountId":"acct-a"}}]}`, wantCount: 1, wantSafe: 1},
		{name: "conflicting token claims", files: `{"files":[{"auth_index":"one","provider":"codex","id_token":{"chatgpt_account_id":"acct-a","https://api.openai.com/auth":{"chatgpt_account_id":"acct-b"}}}]}`, wantCount: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateProxyProviderEnvironment(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v8/management/credentials" {
					_, _ = fmt.Fprint(w, tc.files)
					return
				}
				var request apiCallRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					return
				}
				if request.URL == resetCreditsURL {
					_, _ = fmt.Fprint(w, `{"status_code":200,"body":"{}"}`)
					return
				}
				_, _ = fmt.Fprint(w, `{"status_code":200,"body":"{\"plan_type\":\"plus\"}"}`)
			}))
			defer server.Close()
			t.Setenv(EnvURL, server.URL)
			t.Setenv(EnvKey, "management-test-key")
			accounts, failures, err := FetchCodexWithConfig(t.Context(), &config.Config{Providers: map[string]json.RawMessage{}})
			if err != nil || len(failures) != 0 || len(accounts) != tc.wantCount {
				t.Fatalf("accounts=%d failures=%v err=%v", len(accounts), failures, err)
			}
			serialized, err := json.Marshal(accounts)
			if err != nil {
				t.Fatal(err)
			}
			safeCount := 0
			for _, account := range accounts {
				if account.ResetTarget != nil {
					safeCount++
					if account.ResetTarget.AccountID != account.ID || account.ResetTarget.AuthIndex != account.AuthIndex {
						t.Fatalf("reset target does not match account: %#v", account)
					}
				}
			}
			if safeCount != tc.wantSafe {
				t.Fatalf("safe targets=%d want %d; JSON=%s", safeCount, tc.wantSafe, serialized)
			}
			if tc.wantSafe == 0 && strings.Contains(string(serialized), `"resetTarget"`) {
				t.Fatalf("unsafe reset target emitted: %s", serialized)
			}
		})
	}
}
