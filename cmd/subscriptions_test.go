package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"opentracker/internal/provider/cliproxyapi"
)

func TestSubscriptionsCodexOutputAndCacheIndependence(t *testing.T) {
	for _, tc := range []struct {
		name, files string
		wantWarning bool
		wantRows    int
	}{
		{name: "empty list", files: `[]`},
		{name: "partial results", files: `[{"provider":"codex","auth_index":"index","id_token":{"chatgpt_account_id":"acct","chatgpt_subscription_active_until":"2030-03-15"}},{"provider":"codex","auth_index":"missing","chatgpt_account_id":"missing"}]`, wantWarning: true, wantRows: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
			t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v8/management/credentials":
					_, _ = fmt.Fprintf(w, `{"files":%s}`, tc.files)
				case "/v8/management/requests/api-call":
					_, _ = fmt.Fprint(w, `{"status_code":503,"body":"private upstream error"}`)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
			}))
			defer server.Close()
			t.Setenv(cliproxyapi.EnvURL, server.URL)
			t.Setenv(cliproxyapi.EnvKey, "private-management-key")
			var out, stderr strings.Builder
			cmd, _, err := rootCmd.Find([]string{"subscriptions", "codex"})
			if err != nil || cmd != subscriptionsCodexCmd {
				t.Fatalf("cannot find subscriptions codex: %v", err)
			}
			cmd.SetContext(t.Context())
			cmd.SetOut(&out)
			cmd.SetErr(&stderr)
			defer cmd.SetOut(nil)
			defer cmd.SetErr(nil)
			if err := cmd.RunE(cmd, nil); err != nil {
				t.Fatal(err)
			}
			var rows []map[string]any
			if err := json.Unmarshal([]byte(out.String()), &rows); err != nil || rows == nil || len(rows) != tc.wantRows {
				t.Fatalf("unexpected output %q, err=%v", out.String(), err)
			}
			if len(rows) == 1 && (len(rows[0]) != 3 || rows[0]["accountId"] != "acct" || rows[0]["source"] != "token" || rows[0]["activeUntil"] != "2030-03-15T00:00:00Z") {
				t.Fatalf("unexpected fallback row %+v", rows[0])
			}
			if tc.wantWarning != strings.Contains(stderr.String(), "Warning:") || strings.Contains(out.String()+stderr.String(), "private") {
				t.Fatalf("unexpected output=%q stderr=%q", out.String(), stderr.String())
			}
			if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
				t.Fatalf("command wrote files under HOME: %v, err=%v", entries, err)
			}
		})
	}
}
