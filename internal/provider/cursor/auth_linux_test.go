package cursor

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLinuxAuthPath(t *testing.T) {
	for _, tc := range []struct{ xdg, home, account, want string }{
		{"/config", "/home/test", "/account", "/config/cursor/auth.json"},
		{"relative", "/home/test", "/account", "/home/test/.config/cursor/auth.json"},
		{"", "relative", "/account", "/account/.config/cursor/auth.json"},
		{"$HOME/config", "/home/test", "/account", "/home/test/.config/cursor/auth.json"},
		{"relative", "relative", "relative", ""},
	} {
		got, err := authPath(tc.xdg, tc.home, func() string { return tc.account })
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Fatalf("authPath(%q, %q, %q) = %q, %v; want %q", tc.xdg, tc.home, tc.account, got, err, tc.want)
		}
	}
}

func TestLinuxAgentSession(t *testing.T) {
	now := time.Unix(1000, 0)
	token := func(claims string) string {
		return "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".fixture"
	}
	dir := t.TempDir()
	auth := filepath.Join(dir, "auth.json")
	if _, err := readSession(auth, now); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing auth: %v", err)
	}
	for _, tc := range []struct {
		name, body, cookie string
		want               error
	}{
		{"valid", fmt.Sprintf(`{"accessToken":%q,"refreshToken":"unused"}`, token(`{"sub":"auth0|test-user","exp":1061}`)), "WorkosCursorSessionToken=test-user%3A%3A" + token(`{"sub":"auth0|test-user","exp":1061}`), nil},
		{"expires within one minute", fmt.Sprintf(`{"accessToken":%q}`, token(`{"sub":"auth0|test-user","exp":1060}`)), "", errExpiredAuth},
		{"expired", fmt.Sprintf(`{"accessToken":%q}`, token(`{"sub":"auth0|test-user","exp":1}`)), "", errExpiredAuth},
		{"missing expiry", fmt.Sprintf(`{"accessToken":%q}`, token(`{"sub":"test-user"}`)), "", errInvalidAuth},
		{"invalid cookie ID", fmt.Sprintf(`{"accessToken":%q}`, token(`{"sub":"test-user; private-test-value","exp":1061}`)), "", errInvalidAuth},
		{"invalid JSON", `{"accessToken":"private-test-value"`, "", errInvalidAuth},
		{"missing access token", `{"refreshToken":"private-test-value"}`, "", errInvalidAuth},
		{"oversized file", strings.Repeat("x", maxAuthBytes+1), "", errReadAuth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(auth, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			session := func() (string, error) { return readSession(auth, now) }
			cookie, err := session()
			if cookie != tc.cookie || !errors.Is(err, tc.want) || err != nil && strings.Contains(err.Error(), "private-test-value") {
				t.Fatalf("cookie=%q, error=%v", cookie, err)
			}
			if tc.want != nil {
				_, err := fetchUsage(t.Context(), session, roundTripFunc(func(*http.Request) (*http.Response, error) {
					t.Fatal("sent a request with an unusable login")
					return nil, nil
				}))
				if !errors.Is(err, tc.want) {
					t.Fatal(err)
				}
			}
		})
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSession(fifo, now); !errors.Is(err, errReadAuth) {
		t.Fatalf("FIFO: %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(auth, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readSession(link, now); !errors.Is(err, errReadAuth) {
		t.Fatalf("symlink: %v", err)
	}
}
