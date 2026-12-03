package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"opentracker/internal/config"
	"opentracker/internal/provider/cliproxyapi"
)

func doctorFixture(t *testing.T) doctorDeps {
	t.Helper()
	t.Setenv(cliproxyapi.EnvKey, "")
	t.Setenv(cliproxyapi.EnvURL, "")
	return doctorDeps{
		load:      func() (*config.Config, error) { return &config.Config{}, nil },
		routerGet: func(string) (string, error) { return "", keyring.ErrNotFound },
		verify:    cliproxyapi.VerifyManagementKey,
		timeout:   time.Second,
	}
}

func TestDoctorWithNoProviderConfig(t *testing.T) {
	deps := doctorFixture(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	deps.load = config.Load
	deps.verify = func(context.Context, string) error { t.Fatal("unexpected network probe"); return nil }
	cmd := newDoctorCmd(deps)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var report doctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Config.Status != "no provider entries" || report.Keyring.Status != "no saved credential found" || report.Proxy.Status != "not configured" || report.Reachable != "not checked" {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestDoctorRedactsConfigAndKeyringErrors(t *testing.T) {
	for _, source := range []string{"config", "keyring"} {
		t.Run(source, func(t *testing.T) {
			deps := doctorFixture(t)
			const private = "secret-token owner@example.com private-id /home/private-user"
			deps.load = func() (*config.Config, error) {
				if source == "config" {
					return nil, errors.New(private)
				}
				return &config.Config{Providers: map[string]json.RawMessage{"cliproxyapi": json.RawMessage(`{"credentialId":"private-id"}`)}}, nil
			}
			deps.proxyGet = func(string) (string, error) { return "", errors.New(private) }
			cmd := newDoctorCmd(deps)
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected check failure")
			}
			for _, part := range strings.Fields(private) {
				if strings.Contains(out.String()+err.Error(), part) {
					t.Fatalf("diagnostics leaked %q", part)
				}
			}
			want := "Keyring: unavailable"
			if source == "config" {
				want = "Config: unreadable"
			}
			if !strings.Contains(out.String(), want) {
				t.Fatalf("expected %q in %q", want, out.String())
			}
		})
	}
}

func TestDoctorChecksOnlyTheManagementList(t *testing.T) {
	for _, tt := range []struct {
		name                    string
		status                  int
		reachable, auth, result string
	}{
		{"accepted", http.StatusOK, "yes", "yes", "authenticated"},
		{"denied", http.StatusForbidden, "yes", "no", "denied"},
		{"rate limited", http.StatusTooManyRequests, "yes", "not checked", "rate limited"},
		{"server error", http.StatusInternalServerError, "yes", "not checked", "server error"},
		{"invalid reply", http.StatusAccepted, "yes", "not checked", "invalid reply"},
		{"connection error", 0, "no", "not checked", "unreachable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deps := doctorFixture(t)
			t.Setenv(cliproxyapi.EnvKey, "private-token")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/v8/management/credentials" || r.Header.Get("Authorization") != "Bearer private-token" {
					t.Error("unexpected management request")
				}
				w.WriteHeader(tt.status)
				if tt.status == http.StatusAccepted {
					_, _ = w.Write([]byte(`{"unexpected":true}`))
					return
				}
				_, _ = w.Write([]byte(`{"files":[{"email":"owner@example.com","id":"private-id"}]}`))
			}))
			defer server.Close()
			if tt.status == 0 {
				server.Close()
			}
			t.Setenv(cliproxyapi.EnvURL, server.URL)
			report, failed := runDoctor(context.Background(), deps)
			if report.Reachable != tt.reachable || report.Auth != tt.auth || report.Proxy.Status != tt.result || failed != (tt.status != http.StatusOK) {
				t.Fatalf("unexpected report: %+v, failed=%t", report, failed)
			}
			encoded, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{"private-token", "owner@example.com", "private-id", server.URL} {
				if bytes.Contains(encoded, []byte(private)) {
					t.Fatalf("diagnostics leaked %q", private)
				}
			}
		})
	}
}

func TestDoctorDistinguishesOpenCodeConfigAndLegacyFiles(t *testing.T) {
	for _, tt := range []struct {
		name, entry, status string
		legacyFile, failed  bool
	}{
		{"absent", "", "not configured", false, false},
		{"null", `null`, "invalid config", false, true},
		{"wrong type", `{"workspace":42}`, "invalid config", false, true},
		{"missing workspace", `{"credentialId":"private-id"}`, "invalid config", false, true},
		{"missing legacy file", `{"workspace":"private-workspace"}`, "legacy cookie file missing", false, true},
		{"legacy file present", `{"workspace":"private-workspace"}`, "legacy cookie file present", true, false},
		{"keyring reference", `{"workspace":"private-workspace","credentialId":"private-id"}`, "keyring credential configured", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deps := doctorFixture(t)
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			deps.load = func() (*config.Config, error) {
				cfg := &config.Config{Providers: make(map[string]json.RawMessage)}
				if tt.entry != "" {
					cfg.Providers["opencode"] = json.RawMessage(tt.entry)
				}
				return cfg, nil
			}
			deps.codeGet = func(string) (string, error) { return "private-token", nil }
			if tt.legacyFile {
				dir := filepath.Join(home, ".config", "opentracker")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				fixture := "# Netscape HTTP Cookie File\nopencode.ai\tFALSE\t/\tTRUE\t0\t__Host-console_session\tprivate-token\n"
				if err := os.WriteFile(filepath.Join(dir, "opencode-cookies.txt"), []byte(fixture), 0600); err != nil {
					t.Fatal(err)
				}
			}
			report, failed := runDoctor(context.Background(), deps)
			if report.OpenCode.Status != tt.status || failed != tt.failed {
				t.Fatalf("unexpected OpenCode check: %+v, failed=%t", report.OpenCode, failed)
			}
		})
	}
}

func TestDoctorBoundsKeyringAndNetworkWaits(t *testing.T) {
	t.Run("keyring", func(t *testing.T) {
		deps := doctorFixture(t)
		deps.timeout = 20 * time.Millisecond
		unblock := make(chan struct{})
		defer close(unblock)
		deps.routerGet = func(string) (string, error) { <-unblock; return "", keyring.ErrNotFound }
		report, failed := runDoctor(context.Background(), deps)
		if !failed || report.Keyring.Status != "check interrupted" {
			t.Fatalf("unexpected report: %+v", report)
		}
	})
	t.Run("network", func(t *testing.T) {
		deps := doctorFixture(t)
		deps.timeout = 100 * time.Millisecond
		t.Setenv(cliproxyapi.EnvKey, "private-token")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer server.Close()
		t.Setenv(cliproxyapi.EnvURL, server.URL)
		start := time.Now()
		report, failed := runDoctor(context.Background(), deps)
		if !failed || report.Proxy.Status != "timed out" || time.Since(start) > 2*time.Second {
			t.Fatalf("unexpected report or timing: %+v (%s)", report, time.Since(start))
		}
	})
}

func TestDoctorDistinguishesExecutableLocations(t *testing.T) {
	home := t.TempDir()
	for path, want := range map[string]string{
		filepath.Join(home, ".local", "bin", "opentracker"): "user-local",
		filepath.Join("/", "usr", "bin", "opentracker"):     "system",
		filepath.Join(home, "private", "opentracker"):       "other",
	} {
		if got := doctorExecutableSource(path, home); got != want {
			t.Errorf("location category = %q, want %q", got, want)
		}
	}
}

func TestDoctorReportsUnreadableConfigWithEnvironmentOverride(t *testing.T) {
	deps := doctorFixture(t)
	t.Setenv(cliproxyapi.EnvKey, "private-token")
	deps.load = func() (*config.Config, error) { return nil, errors.New("malformed config") }
	deps.verify = func(context.Context, string) error { return nil }
	report, failed := runDoctor(context.Background(), deps)
	if !failed || report.Config.Status != "unreadable" || report.Selection != "environment override" || report.Proxy.Status != "authenticated" {
		t.Fatalf("unexpected report: %+v, failed=%t", report, failed)
	}
}
