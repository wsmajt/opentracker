package antigravity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func stubAGY(t *testing.T, script string) string {
	t.Helper()
	if !supportsProcessGroups {
		t.Skip("fixture requires Unix process groups")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AGY_CLI_DISABLE_AUTO_UPDATE", "false")
	t.Setenv("ANTIGRAVITY_CLI_PATH", "/invalid/agy")
	t.Setenv("ANTIGRAVITY_OAUTH_CREDENTIALS_JSON", "private-token")
	t.Setenv("BROWSER", "/invalid/browser")
	t.Setenv("SHELL", "/invalid/shell")
	t.Setenv("EDITOR", "/invalid/editor")
	t.Setenv("VISUAL", "/invalid/visual")
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte("#!/bin/sh\nset -eu\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFetchRunsOnlyTheVersionCheckAndUsageCommand(t *testing.T) {
	dir := stubAGY(t, `
[ "$AGY_CLI_DISABLE_AUTO_UPDATE" = true ]
[ -z "${ANTIGRAVITY_OAUTH_CREDENTIALS_JSON+x}" ]
[ -z "${ANTIGRAVITY_CLI_PATH+x}" ]
[ "$PWD" != "$HOME" ]
[ "$PATH" = "$PWD/bin" ]
for path in "$BROWSER" "$SHELL" "$EDITOR" "$VISUAL"; do
  [ "$path" = "$PATH/disabled" ] && [ ! -e "$path" ] || exit 9
done
if [ "$#" = 1 ] && [ "$1" = --version ]; then
  printf 'version\n' >> "$HOME/calls"
  printf '1.5.22\n'
  exit 0
fi
[ "$#" = 3 ] && [ "$1" = usage ] && [ "$2" = --output-format ] && [ "$3" = json ] || exit 8
printf 'usage\n' >> "$HOME/calls"
printf '{}'
`)
	got, err := (antigravityProvider{}).Fetch(t.Context())
	if err != nil || got != "{}" {
		t.Fatalf("Fetch() = %q, %v", got, err)
	}
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || string(calls) != "version\nusage\n" {
		t.Fatalf("calls = %q, %v", calls, err)
	}
}

func TestFetchDoesNotRunUsageWithUnsupportedVersions(t *testing.T) {
	for _, version := range []string{"1.1.11", "1.4.99", "1.5.21", "1.5.22-preview", "1.5.22.3", "+1.5.22", "", "private-version"} {
		t.Run(version, func(t *testing.T) {
			dir := stubAGY(t, `
if [ "$#" = 1 ] && [ "$1" = --version ]; then
  printf '%s\n' '`+version+`'
  exit 0
fi
printf 'unexpected' > "$HOME/usage"
`)
			_, err := (antigravityProvider{}).Fetch(t.Context())
			if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "1.5.22") || strings.Contains(err.Error(), "private-version") {
				t.Fatalf("Fetch error = %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "usage")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("usage command ran or marker check failed: %v", err)
			}
		})
	}
}

func TestRunReturnsSafeErrors(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"failed", "printf 'private-stderr' >&2; printf 'private-stdout'; exit 2"},
		{"oversized", "printf 'private-output'"},
		{"timeout", "while :; do :; done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := stubAGY(t, tc.script)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			got, err := run(ctx, filepath.Join(dir, "agy"), dir, []string{}, 8)
			if got != "" || err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("run() = %q, %v", got, err)
			}
			if tc.name == "timeout" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected deadline error, got %v", err)
			}
			if tc.name == "oversized" && !errors.Is(err, errOutputLimit) {
				t.Fatalf("expected output limit error, got %v", err)
			}
		})
	}
}
