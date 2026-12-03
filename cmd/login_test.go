package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"opentracker/internal/app"
	"opentracker/internal/cache"
	"opentracker/internal/config"
	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/provider/opencode"
)

func TestLoginAntigravityPrintsInstructionsWithoutLaunchingAGY(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var out bytes.Buffer
	cmd := *loginCmd
	cmd.SetOut(&out)
	if err := cmd.RunE(&cmd, []string{"antigravity"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Sign in through Antigravity CLI 1.5.22 or later") {
		t.Fatalf("login output = %q", out.String())
	}
}

type testCredentialStore struct {
	values    map[string]string
	putCount  int
	putErr    error
	getErr    error
	deleteErr error
	deleted   []string
}

func newTestCredentialStore() *testCredentialStore {
	return &testCredentialStore{values: make(map[string]string)}
}

func (s *testCredentialStore) Put(id, value string) error {
	s.putCount++
	if s.putErr != nil {
		return s.putErr
	}
	s.values[id] = value
	return nil
}

func TestLoginOpenCodeWithWorkspaceListSelection(t *testing.T) {
	tests := []struct {
		name          string
		workspaceIDs  []string
		choice        string
		listErr       error
		wantWorkspace string
		wantError     bool
	}{
		{name: "single workspace auto-select", workspaceIDs: []string{"wrk_only"}, wantWorkspace: "wrk_only"},
		{name: "organization ID auto-select", workspaceIDs: []string{"org_only"}, wantWorkspace: "org_only"},
		{name: "multiple workspace valid choice", workspaceIDs: []string{"wrk_first", "wrk_second"}, choice: "2\n", wantWorkspace: "wrk_second"},
		{name: "multiple workspace invalid choice", workspaceIDs: []string{"wrk_first", "wrk_second"}, choice: "wrk_attacker\n", wantError: true},
		{name: "multiple workspace out of range", workspaceIDs: []string{"wrk_first", "wrk_second"}, choice: "3\n", wantError: true},
		{name: "endpoint failure", listErr: errors.New("/console/api/orgs failed"), wantError: true},
		{name: "empty endpoint result", workspaceIDs: []string{}, wantError: true},
		{name: "selection EOF", workspaceIDs: []string{"wrk_first", "wrk_second"}, choice: "2", wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			store := newTestCredentialStore()
			store.values["old-id"] = "old keyring value"
			old := json.RawMessage(`{"workspace":"wrk_old","credentialId":"old-id"}`)
			if err := (&config.Config{Providers: map[string]json.RawMessage{"opencode": old}}).Save(); err != nil {
				t.Fatal(err)
			}
			legacy := filepath.Join(home, ".config", "opentracker", "opencode-cookies.txt")
			if err := os.WriteFile(legacy, []byte("legacy plaintext"), 0o600); err != nil {
				t.Fatal(err)
			}
			cookies := []*http.Cookie{{Name: "__Host-console_session", Value: "new-session", Domain: "opencode.ai"}}
			got, err := loginOpenCodeWithWorkspaceList(cookies, store, func([]*http.Cookie) ([]string, error) {
				return tt.workspaceIDs, tt.listErr
			}, strings.NewReader(tt.choice))
			if tt.wantError {
				if err == nil || got != "" {
					t.Fatalf("login result = %q, %v; want selection/detection failure", got, err)
				}
				if store.putCount != 0 {
					t.Fatalf("credential store Put called %d times on failed selection/detection", store.putCount)
				}
				cfg, err := config.Load()
				if err != nil {
					t.Fatal(err)
				}
				var selected struct {
					Workspace string `json:"workspace"`
					ID        string `json:"credentialId"`
				}
				if err := json.Unmarshal(cfg.Providers["opencode"], &selected); err != nil {
					t.Fatal(err)
				}
				if selected.Workspace != "wrk_old" || selected.ID != "old-id" {
					t.Fatalf("failed selection/detection changed config: %+v", selected)
				}
				if _, err := os.Stat(legacy); err != nil {
					t.Fatalf("failed selection/detection changed legacy cookie file: %v", err)
				}
				if _, ok := store.values["old-id"]; !ok || len(store.deleted) != 0 {
					t.Fatalf("failed selection/detection changed old keyring entry: values=%v deleted=%v", store.values, store.deleted)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.wantWorkspace {
				t.Fatalf("selected workspace = %q, want %q", got, tt.wantWorkspace)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			var selected struct {
				Workspace string `json:"workspace"`
			}
			if err := json.Unmarshal(cfg.Providers["opencode"], &selected); err != nil {
				t.Fatal(err)
			}
			if selected.Workspace != tt.wantWorkspace {
				t.Fatalf("config workspace = %q, want %q", selected.Workspace, tt.wantWorkspace)
			}
		})
	}
}

func (s *testCredentialStore) Get(id string) (string, error) {
	if s.getErr != nil {
		return "", s.getErr
	}
	value, ok := s.values[id]
	if !ok {
		return "", errors.New("not found")
	}
	return value, nil
}

func (s *testCredentialStore) Delete(id string) error {
	s.deleted = append(s.deleted, id)
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.values, id)
	return nil
}

func TestCompleteOpenCodeLoginSwitchesVerifiedSessionAndCleansOldCredential(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store := newTestCredentialStore()
	store.values["old-id"] = "old credential"
	old, _ := json.Marshal(struct {
		Workspace string `json:"workspace"`
		ID        string `json:"credentialId"`
	}{"wrk_old", "old-id"})
	if err := (&config.Config{Providers: map[string]json.RawMessage{"opencode": old}}).Save(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".config", "opentracker")
	cookieFile := filepath.Join(dir, "opencode-cookies.txt")
	legacyWorkspace := filepath.Join(dir, "opencode-workspace.txt")
	for _, path := range []string{cookieFile, legacyWorkspace} {
		if err := os.WriteFile(path, []byte("legacy secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	usageCache := cache.New(filepath.Join(home, ".cache", "opentracker"))
	for _, plan := range []string{"opencode-go", "opencode-zen"} {
		for _, key := range []string{plan, app.OpenCodeCacheKey(plan, "wrk_old", "old-id")} {
			if err := usageCache.Set(key, "old-account-usage", 90*time.Second); err != nil {
				t.Fatal(err)
			}
		}
	}
	cookies := []*http.Cookie{{Name: "__Host-console_session", Value: "new-session", Domain: "opencode.ai", Path: "/", Secure: true}}
	if err := completeOpenCodeLoginWithStore(cookies, "wrk_new", store); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var selected struct {
		Workspace string `json:"workspace"`
		ID        string `json:"credentialId"`
	}
	if err := json.Unmarshal(got.Providers["opencode"], &selected); err != nil {
		t.Fatal(err)
	}
	if selected.Workspace != "wrk_new" || selected.ID == "" || selected.ID == "old-id" {
		t.Fatalf("active selector = %+v; want new workspace and immutable credential ID", selected)
	}
	if _, err := opencode.LoadCredential(store, selected.ID, "wrk_new"); err != nil {
		t.Fatalf("active credential is not readable: %v", err)
	}
	if _, ok := store.values["old-id"]; ok {
		t.Fatal("old credential was not deleted after successful switch")
	}
	for _, path := range []string{cookieFile, legacyWorkspace} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("legacy file %s remains: %v", path, err)
		}
	}
	for _, plan := range []string{"opencode-go", "opencode-zen"} {
		for _, key := range []string{plan, app.OpenCodeCacheKey(plan, "wrk_old", "old-id")} {
			var cached string
			if usageCache.Get(key, &cached) {
				t.Errorf("%s cache key %q still serves old-account usage", plan, key)
			}
		}
	}
}

func TestCompleteOpenCodeLoginBlockedStoreLeavesConfigAndLegacyFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := json.RawMessage(`{"workspace":"wrk_old","credentialId":"old-id"}`)
	if err := (&config.Config{Providers: map[string]json.RawMessage{"opencode": old}}).Save(); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, ".config", "opentracker", "opencode-cookies.txt")
	if err := os.WriteFile(legacy, []byte("legacy plaintext"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := newTestCredentialStore()
	store.putErr = errors.New("keyring locked")
	usageCache := cache.New(filepath.Join(home, ".cache", "opentracker"))
	for _, plan := range []string{"opencode-go", "opencode-zen"} {
		for _, key := range []string{plan, app.OpenCodeCacheKey(plan, "wrk_old", "old-id")} {
			if err := usageCache.Set(key, "old-account-usage", 90*time.Second); err != nil {
				t.Fatal(err)
			}
		}
	}
	cookies := []*http.Cookie{{Name: "__Host-console_session", Value: "new", Domain: "opencode.ai"}}
	if err := completeOpenCodeLoginWithStore(cookies, "wrk_new", store); err == nil {
		t.Fatal("expected keyring failure")
	}
	got, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var selected struct {
		Workspace string `json:"workspace"`
		ID        string `json:"credentialId"`
	}
	if err := json.Unmarshal(got.Providers["opencode"], &selected); err != nil {
		t.Fatal(err)
	}
	if selected.Workspace != "wrk_old" || selected.ID != "old-id" {
		t.Fatalf("config changed despite blocked store: %+v", selected)
	}
	if data, err := os.ReadFile(legacy); err != nil || string(data) != "legacy plaintext" {
		t.Fatalf("legacy cookie file changed: %q, %v", data, err)
	}
	if len(store.deleted) != 0 {
		t.Fatalf("deleted credentials after store failure: %v", store.deleted)
	}
	for _, plan := range []string{"opencode-go", "opencode-zen"} {
		for _, key := range []string{plan, app.OpenCodeCacheKey(plan, "wrk_old", "old-id")} {
			var cached string
			if !usageCache.Get(key, &cached) || cached != "old-account-usage" {
				t.Errorf("cache key %q was not preserved after keyring failure", key)
			}
		}
	}
}

func TestCompleteOpenCodeLoginDeleteFailureDoesNotRollBackSwitch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store := newTestCredentialStore()
	store.values["old-id"] = "old credential"
	store.deleteErr = errors.New("keyring unavailable")
	old := json.RawMessage(`{"workspace":"wrk_old","credentialId":"old-id"}`)
	if err := (&config.Config{Providers: map[string]json.RawMessage{"opencode": old}}).Save(); err != nil {
		t.Fatal(err)
	}
	cookies := []*http.Cookie{{Name: "__Host-console_session", Value: "new", Domain: "opencode.ai"}}
	if err := completeOpenCodeLoginWithStore(cookies, "wrk_new", store); err != nil {
		t.Fatalf("successful selector switch was rolled back after cleanup failure: %v", err)
	}
	got, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var selected struct {
		Workspace string `json:"workspace"`
	}
	if err := json.Unmarshal(got.Providers["opencode"], &selected); err != nil || selected.Workspace != "wrk_new" {
		t.Fatalf("active workspace = %+v, %v; want wrk_new", selected, err)
	}
	if _, ok := store.values["old-id"]; !ok {
		t.Fatal("old credential should remain when deletion fails")
	}
}

func TestCompleteOpenCodeLoginPreCommitErrorKeepsOldSelectionAndLegacyData(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store := newTestCredentialStore()
	store.values["old-id"] = "old credential"
	old := json.RawMessage(`{"workspace":"wrk_old","credentialId":"old-id"}`)
	if err := (&config.Config{Providers: map[string]json.RawMessage{"opencode": old}}).Save(); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, ".config", "opentracker", "opencode-cookies.txt")
	if err := os.WriteFile(legacy, []byte("legacy plaintext"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("pre-commit failure")
	cookies := []*http.Cookie{{Name: "__Host-console_session", Value: "new", Domain: "opencode.ai"}}
	err := completeOpenCodeLoginWithStoreAndUpdate(cookies, "wrk_new", store, func(*config.Config, string, json.RawMessage) error {
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want pre-commit error", err)
	}
	got, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var selected struct {
		Workspace string `json:"workspace"`
		ID        string `json:"credentialId"`
	}
	if err := json.Unmarshal(got.Providers["opencode"], &selected); err != nil {
		t.Fatal(err)
	}
	if selected.Workspace != "wrk_old" || selected.ID != "old-id" {
		t.Fatalf("pre-commit failure changed selector: %+v", selected)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("legacy cookie file was removed before commit: %v", err)
	}
	if _, ok := store.values["old-id"]; !ok || len(store.deleted) != 0 {
		t.Fatalf("old credential was deleted on failed commit: store=%v deleted=%v", store.values, store.deleted)
	}
}

func TestCompleteOpenCodeLoginPostRenameErrorRecognizesCommittedSwitch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store := newTestCredentialStore()
	store.values["old-id"] = "old credential"
	old := json.RawMessage(`{"workspace":"wrk_old","credentialId":"old-id"}`)
	if err := (&config.Config{Providers: map[string]json.RawMessage{"opencode": old}}).Save(); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, ".config", "opentracker", "opencode-cookies.txt")
	if err := os.WriteFile(legacy, []byte("legacy plaintext"), 0o600); err != nil {
		t.Fatal(err)
	}
	usageCache := cache.New(filepath.Join(home, ".cache", "opentracker"))
	for _, plan := range []string{"opencode-go", "opencode-zen"} {
		for _, key := range []string{plan, app.OpenCodeCacheKey(plan, "wrk_old", "old-id")} {
			if err := usageCache.Set(key, "old-account-usage", 90*time.Second); err != nil {
				t.Fatal(err)
			}
		}
	}
	postRenameErr := errors.New("directory sync failed after rename")
	cookies := []*http.Cookie{{Name: "__Host-console_session", Value: "new", Domain: "opencode.ai"}}
	err := completeOpenCodeLoginWithStoreAndUpdate(cookies, "wrk_new", store, func(cfg *config.Config, name string, raw json.RawMessage) error {
		if err := cfg.UpdateProvider(name, raw); err != nil {
			return err
		}
		return postRenameErr
	})
	if err != nil {
		t.Fatalf("verified post-rename commit was not treated as success: %v", err)
	}
	got, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var selected struct {
		Workspace string `json:"workspace"`
		ID        string `json:"credentialId"`
	}
	if err := json.Unmarshal(got.Providers["opencode"], &selected); err != nil {
		t.Fatal(err)
	}
	if selected.Workspace != "wrk_new" || selected.ID == "" {
		t.Fatalf("selector after recognized commit = %+v", selected)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy cookie file remains after confirmed commit: %v", err)
	}
	if _, ok := store.values["old-id"]; ok {
		t.Fatal("previous credential was not cleaned up after confirmed commit")
	}
	for _, plan := range []string{"opencode-go", "opencode-zen"} {
		for _, key := range []string{plan, app.OpenCodeCacheKey(plan, "wrk_old", "old-id")} {
			var cached string
			if usageCache.Get(key, &cached) {
				t.Errorf("old cache key %q survived confirmed commit", key)
			}
		}
	}
}

func TestCompleteOpenCodeLoginSequentialSwitchesUseLatestSelector(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	store := newTestCredentialStore()
	store.values["initial-id"] = "initial credential"
	initial := json.RawMessage(`{"workspace":"wrk_initial","credentialId":"initial-id"}`)
	if err := (&config.Config{Providers: map[string]json.RawMessage{"opencode": initial}}).Save(); err != nil {
		t.Fatal(err)
	}
	cookies := []*http.Cookie{{Name: "__Host-console_session", Value: "session", Domain: "opencode.ai"}}
	if err := completeOpenCodeLoginWithStore(cookies, "wrk_first", store); err != nil {
		t.Fatal(err)
	}
	firstConfig, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var first struct {
		Workspace string `json:"workspace"`
		ID        string `json:"credentialId"`
	}
	if err := json.Unmarshal(firstConfig.Providers["opencode"], &first); err != nil {
		t.Fatal(err)
	}
	if first.Workspace != "wrk_first" || first.ID == "" || first.ID == "initial-id" {
		t.Fatalf("first selector = %+v", first)
	}
	if err := completeOpenCodeLoginWithStore(cookies, "wrk_final", store); err != nil {
		t.Fatal(err)
	}
	finalConfig, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var final struct {
		Workspace string `json:"workspace"`
		ID        string `json:"credentialId"`
	}
	if err := json.Unmarshal(finalConfig.Providers["opencode"], &final); err != nil {
		t.Fatal(err)
	}
	if final.Workspace != "wrk_final" || final.ID == "" || final.ID == first.ID {
		t.Fatalf("final selector = %+v; want latest sequential switch", final)
	}
	if _, err := opencode.LoadCredential(store, final.ID, "wrk_final"); err != nil {
		t.Fatalf("final credential not active: %v", err)
	}
	if _, ok := store.values["initial-id"]; ok {
		t.Fatal("initial credential remained after sequential switches")
	}
	if _, ok := store.values[first.ID]; ok {
		t.Fatal("intermediate credential remained after sequential switches")
	}
}

func TestLoginClaudeValidatesExistingCredentialsWithoutWriting(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{name: "valid", content: `{"claudeAiOauth":{"accessToken":"valid-token"}}`},
		{name: "missing", want: "not found"},
		{name: "malformed", content: "not-json", want: "cannot parse"},
		{name: "expired", content: `{"claudeAiOauth":{"accessToken":"old-token","expiresAt":1}}`, want: "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
			t.Setenv("CLAUDE_SECURESTORAGE_CONFIG_DIR", "")
			t.Setenv("OPENTRACKER_CLAUDE_ACCESS_TOKEN", "placeholder")
			if err := os.Unsetenv("OPENTRACKER_CLAUDE_ACCESS_TOKEN"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, "claude", ".credentials.json")
			if tc.content != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := tc.content
			err := loginClaude()
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("login error = %v, want %q", err, tc.want)
			}
			if tc.content != "" {
				after, readErr := os.ReadFile(path)
				if readErr != nil || string(after) != before {
					t.Fatalf("credentials changed: %q, %v", after, readErr)
				}
			}
			if _, err := os.Stat(filepath.Join(home, ".config", "opentracker", "config.json")); !os.IsNotExist(err) {
				t.Fatalf("login wrote config: %v", err)
			}
		})
	}
}

func TestLoginCLIProxyAPIVerifiesAndStoresWithoutPrintingKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(cliproxyapi.EnvKey, "")
	const secret = "management-private-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v8/management/credentials" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("key was not sent for verification")
		}
		_, _ = fmt.Fprint(w, `{"files":[]}`)
	}))
	defer server.Close()
	t.Setenv(cliproxyapi.EnvURL, server.URL)
	store := newTestCredentialStore()
	var prompt strings.Builder
	err := loginCLIProxyAPIWithPrompt(context.Background(), &prompt, func() ([]byte, error) { return []byte(secret), nil }, store)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt.String(), secret) {
		t.Fatal("management key appeared in prompt output")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	serialized, _ := json.Marshal(cfg)
	if strings.Contains(string(serialized), secret) {
		t.Fatal("management key was written to config")
	}
	if len(store.values) != 1 {
		t.Fatalf("keyring values=%d, want 1", len(store.values))
	}
	var selected cliproxyapiConfigTest
	if err := json.Unmarshal(cfg.Providers["cliproxyapi"], &selected); err != nil || selected.CredentialID == "" {
		t.Fatalf("credential reference=%+v err=%v", selected, err)
	}
	if store.values[selected.CredentialID] != secret {
		t.Fatal("verified key was not stored in keyring")
	}
}

func TestLoginCLIProxyAPIFailureKeepsPreviousKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(cliproxyapi.EnvKey, "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "management-private-response", http.StatusUnauthorized)
	}))
	defer server.Close()
	t.Setenv(cliproxyapi.EnvURL, server.URL)
	store := newTestCredentialStore()
	store.values["old-id"] = "old-secret"
	oldRef, _ := json.Marshal(cliproxyapiConfigTest{CredentialID: "old-id"})
	if err := (&config.Config{Providers: map[string]json.RawMessage{"cliproxyapi": oldRef}}).Save(); err != nil {
		t.Fatal(err)
	}
	var prompt strings.Builder
	err := loginCLIProxyAPIWithPrompt(context.Background(), &prompt, func() ([]byte, error) { return []byte("new-secret"), nil }, store)
	if err == nil || strings.Contains(err.Error(), "management-private-response") {
		t.Fatalf("unsafe verification error: %v", err)
	}
	cfg, loadErr := config.Load()
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	var selected cliproxyapiConfigTest
	if json.Unmarshal(cfg.Providers["cliproxyapi"], &selected) != nil || selected.CredentialID != "old-id" {
		t.Fatalf("old config changed: %+v", selected)
	}
	if store.values["old-id"] != "old-secret" || len(store.values) != 1 {
		t.Fatalf("old key changed: %#v", store.values)
	}
}

func TestLoginCLIProxyAPIRejectsMalformedVerificationBeforeReplacingKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(cliproxyapi.EnvKey, "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"status":"ok"}`)
	}))
	defer server.Close()
	t.Setenv(cliproxyapi.EnvURL, server.URL)
	store := newTestCredentialStore()
	store.values["old-id"] = "old-secret"
	oldRef, _ := json.Marshal(cliproxyapiConfigTest{CredentialID: "old-id"})
	if err := (&config.Config{Providers: map[string]json.RawMessage{"cliproxyapi": oldRef}}).Save(); err != nil {
		t.Fatal(err)
	}
	var prompt strings.Builder
	err := loginCLIProxyAPIWithPrompt(context.Background(), &prompt, func() ([]byte, error) { return []byte("new-secret"), nil }, store)
	if err == nil {
		t.Fatal("malformed credentials response passed verification")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	var selected cliproxyapiConfigTest
	if json.Unmarshal(cfg.Providers["cliproxyapi"], &selected) != nil || selected.CredentialID != "old-id" {
		t.Fatalf("malformed response replaced existing selector: %+v", selected)
	}
	if len(store.values) != 1 || store.values["old-id"] != "old-secret" {
		t.Fatalf("existing key changed: %#v", store.values)
	}
}

type cliproxyapiConfigTest struct {
	CredentialID string `json:"credentialId"`
}
