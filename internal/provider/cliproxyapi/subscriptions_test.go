package cliproxyapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSubscriptionsGroupSeatsAndKeepPartialResults(t *testing.T) {
	responses := map[string]string{
		"team-1":    `{"status_code":403,"body":"private failure"}`,
		"team-2":    `{"status_code":200,"body":{"id":"team","active_until":"2030-07-14T10:15:00.123Z","next_invoice_at":"2030-07-15T10:15:00Z","plan_type":"team","billing_period":"monthly","will_renew":false}}`,
		"plus":      `{"status_code":200,"body":"{\"active_until\":\"invalid date\"}"}`,
		"missing":   `{"status_code":200,"body":{"active_until":"2030-11-15","account_id":"missing","chatgptAccountId":"other-account"}}`,
		"uncertain": `{"status_code":200,"body":"{\"active_until\":\"2030-03-16\",\"chatgpt_account_id\":\"uncertain\",\"will_renew\":\"true\"}"}`,
	}
	accounts := map[string]string{"team-1": "team", "team-2": "team", "plus": "plus", "missing": "missing", "uncertain": "uncertain"}
	files := `{"files":[
		{"provider":"codex","auth_index":"team-2","chatgpt_account_id":"team","id_token":{"chatgpt_account_id":"team","chatgpt_subscription_active_until":"2030-01-01"}},
		{"provider":"codex","auth_index":"team-1","chatgpt_account_id":"team"},
		{"provider":"codex","auth_index":"team-3","chatgpt_account_id":"team"},
		{"provider":"codex","auth_index":"plus","id_token":{"chatgpt_account_id":"plus","plan_type":"plus","chatgpt_subscription_active_until":"2030-03-15T00:00:00Z","will_renew":true,"billing_period":"monthly"}},
		{"provider":"codex","auth_index":"missing","chatgpt_account_id":"missing"},
		{"provider":"codex","auth_index":"uncertain","chatgpt_account_id":"uncertain"},
		{"provider":"codex","auth_index":"bad","chatgpt_account_id":"bad","id_token":{"chatgpt_account_id":"different","chatgpt_subscription_active_until":"2030-03-15"}},
		{"provider":"codex","auth_index":"disabled","chatgpt_account_id":"disabled","disabled":true},
		{"provider":"claude","auth_index":"claude","chatgpt_account_id":"claude"}
	]}`
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer management-key" {
			t.Error("management request has the wrong authorization")
		}
		switch {
		case r.URL.Path == "/v8/management/credentials" && r.Method == http.MethodGet:
			_, _ = fmt.Fprint(w, files)
		case r.URL.Path == "/v8/management/requests/api-call" && r.Method == http.MethodPost:
			var req apiCallRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			calls = append(calls, req.AuthIndex)
			id := accounts[req.AuthIndex]
			if id == "" || req.Method != http.MethodGet || req.URL != subscriptionsURL+"?account_id="+id || req.Header["Authorization"] != "Bearer $TOKEN$" || req.Header["Chatgpt-Account-Id"] != id {
				t.Errorf("unexpected subscription request: %+v", req)
			}
			_, _ = fmt.Fprint(w, responses[req.AuthIndex])
		default:
			t.Errorf("unexpected management request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	t.Setenv(EnvURL, server.URL)
	rows, warning, err := fetchCodexSubscriptions(t.Context(), "management-key")
	if err != nil || !strings.Contains(warning, "does not match") || len(rows) != 3 {
		t.Fatalf("rows=%+v warning=%q err=%v", rows, warning, err)
	}
	wantFalse := false
	want := []Subscription{
		{AccountID: "plus", Plan: "plus", ActiveUntil: "2030-03-15T00:00:00Z", Source: "token"},
		{AccountID: "team", Plan: "team", ActiveUntil: "2030-07-14T10:15:00.123Z", ExactDate: true, Source: "live", WillRenew: &wantFalse, BillingPeriod: "monthly"},
		{AccountID: "uncertain", ActiveUntil: "2030-03-16T00:00:00Z", AccountVerified: true, Source: "live"},
	}
	if !reflect.DeepEqual(rows, want) || !reflect.DeepEqual(calls, []string{"missing", "plus", "team-1", "team-2", "uncertain"}) {
		t.Fatalf("rows=%+v calls=%v", rows, calls)
	}
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), `"exactDate":true`) != 1 || strings.Contains(string(data), `"exactDate":false`) || strings.Contains(strings.ToLower(string(data)), "invoice") {
		t.Fatalf("unexpected subscription JSON: %s", data)
	}
	if strings.Count(string(data), `"accountVerified":true`) != 1 || strings.Contains(string(data), `"accountVerified":false`) {
		t.Fatalf("unexpected account verification in subscription JSON: %s", data)
	}
}

func TestSubscriptionsLimitSiblingRetries(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v8/management/credentials" {
			_, _ = fmt.Fprint(w, `{"files":[
				{"provider":"codex","auth_index":"seat-1","chatgpt_account_id":"a"},
				{"provider":"codex","auth_index":"seat-2","chatgpt_account_id":"a"},
				{"provider":"codex","auth_index":"seat-3","chatgpt_account_id":"a"},
				{"provider":"codex","auth_index":"other","chatgpt_account_id":"b"}
			]}`)
			return
		}
		var req apiCallRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		calls = append(calls, req.AuthIndex)
		if req.AuthIndex == "other" {
			_, _ = fmt.Fprint(w, `{"status_code":200,"body":{"active_until":"2030-03-15"}}`)
		} else {
			_, _ = fmt.Fprint(w, `{"status_code":403}`)
		}
	}))
	defer server.Close()
	t.Setenv(EnvURL, server.URL)
	rows, warning, err := fetchCodexSubscriptions(t.Context(), "management-key")
	if err != nil || len(rows) != 1 || rows[0].AccountID != "b" || !strings.Contains(warning, "Authorization failed") || !reflect.DeepEqual(calls, []string{"seat-1", "seat-2", "other"}) {
		t.Fatalf("rows=%+v warning=%q err=%v calls=%v", rows, warning, err, calls)
	}
}

func TestSubscriptionsRejectAmbiguousSelectorsAndConflictingFallbackDates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v8/management/credentials" {
			t.Errorf("unexpected management request %s", r.URL.Path)
			return
		}
		_, _ = fmt.Fprint(w, `{"files":[
			{"provider":"codex","auth_index":"duplicate","id_token":{"chatgpt_account_id":"team","chatgpt_subscription_active_until":"2030-04-15"}},
			{"provider":"codex","auth_index":"duplicate","id_token":{"chatgpt_account_id":"team","chatgpt_subscription_active_until":"2030-04-16"}},
			{"provider":"codex","auth_index":"a","authIndex":"b","chatgpt_account_id":"unrelated"}
		]}`)
	}))
	defer server.Close()
	t.Setenv(EnvURL, server.URL)
	rows, warning, err := fetchCodexSubscriptions(t.Context(), "management-key")
	if len(rows) != 0 || warning != "" || err == nil || !strings.Contains(err.Error(), "Check the Codex credentials") || strings.Contains(err.Error(), "unrelated") {
		t.Fatalf("rows=%+v warning=%q err=%v", rows, warning, err)
	}
}

func TestSubscriptionsRateLimitSkipsSiblingAndAllowsJWTFallback(t *testing.T) {
	for _, useJWT := range []bool{false, true} {
		t.Run(fmt.Sprintf("JWT fallback=%t", useJWT), func(t *testing.T) {
			var token string
			if useJWT {
				payload := base64.RawURLEncoding.EncodeToString([]byte(`{"https://api.openai.com/auth":{"chatgpt_account_id":"acct","chatgpt_subscription_active_until":"2030-03-15","chatgpt_plan_type":"team","will_renew":true}}`))
				token = fmt.Sprintf(`,"id_token":"x.%s.x"`, payload)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v8/management/credentials" {
					_, _ = fmt.Fprintf(w, `{"files":[{"provider":"codex","auth_index":"a","chatgpt_account_id":"acct"%s},{"provider":"codex","auth_index":"b","chatgpt_account_id":"acct"}]}`, token)
					return
				}
				var req apiCallRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.AuthIndex != "a" {
					t.Errorf("unexpected sibling attempt %q, err=%v", req.AuthIndex, err)
				}
				if useJWT {
					w.WriteHeader(http.StatusTooManyRequests)
				} else {
					_, _ = fmt.Fprint(w, `{"status_code":429,"body":"private rate limit"}`)
				}
			}))
			defer server.Close()
			t.Setenv(EnvURL, server.URL)
			rows, warning, err := fetchCodexSubscriptions(t.Context(), "management-key")
			if !useJWT {
				if err == nil || !strings.Contains(err.Error(), "HTTP 429") || strings.Contains(err.Error(), "private") || len(rows) != 0 {
					t.Fatalf("rows=%+v err=%v", rows, err)
				}
				return
			}
			want := []Subscription{{AccountID: "acct", ActiveUntil: "2030-03-15T00:00:00Z", Source: "token", Plan: "team"}}
			if err != nil || warning != "" || !reflect.DeepEqual(rows, want) {
				t.Fatalf("rows=%+v warning=%q err=%v", rows, warning, err)
			}
		})
	}
}

func TestSubscriptionsDeadlineKeepsSuccessfulRows(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprintf("partial=%t", partial), func(t *testing.T) {
			var first string
			if partial {
				first = `{"provider":"codex","auth_index":"fast","chatgpt_account_id":"a"},`
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v8/management/credentials" {
					_, _ = fmt.Fprintf(w, `{"files":[%s{"provider":"codex","auth_index":"slow","chatgpt_account_id":"b"}]}`, first)
					return
				}
				var req apiCallRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				if req.AuthIndex == "fast" {
					_, _ = fmt.Fprint(w, `{"status_code":200,"body":{"active_until":"2030-03-15"}}`)
					return
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			t.Setenv(EnvURL, server.URL)
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			rows, warning, err := fetchCodexSubscriptions(ctx, "management-key")
			if partial {
				if err != nil || len(rows) != 1 || rows[0].AccountID != "a" || !strings.Contains(warning, "timed out") {
					t.Fatalf("rows=%+v warning=%q err=%v", rows, warning, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "timed out") || len(rows) != 0 {
				t.Fatalf("rows=%+v err=%v", rows, err)
			}
		})
	}
}
