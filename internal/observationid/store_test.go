//go:build linux || darwin

package observationid

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func mustOpen(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIDUsesInstallationProviderAndCredential(t *testing.T) {
	dir := tempDir(t)
	s := mustOpen(t, dir)
	const credential = "example-private-credential"
	id := s.ID("openrouter", credential)
	if !regexp.MustCompile(`^v1-[0-9a-f]{64}$`).MatchString(id) || strings.Contains(id, credential) {
		t.Fatal("ID is not an opaque v1 identifier")
	}
	if mustOpen(t, dir).ID("openrouter", credential) != id {
		t.Fatal("reopening the store changed the ID")
	}
	if s.ID("openrouter", credential+"2") == id || s.ID("deepseek", credential) == id ||
		mustOpen(t, tempDir(t)).ID("openrouter", credential) == id {
		t.Fatal("ID did not change with the credential, provider, or installation")
	}
	if s.ID("a", "bc") == s.ID("ab", "c") {
		t.Fatal("ID did not distinguish provider and credential boundaries")
	}
	if s.ID("openrouter", "") != "" || s.ID("", credential) != "" || (&Store{}).ID("openrouter", credential) != "" {
		t.Fatal("generated an ID without all inputs")
	}
	serialized, err := json.Marshal(s) //nolint:staticcheck // The store must not expose its key in JSON.
	if err != nil || string(serialized) != "{}" {
		t.Fatal("store exposed data in JSON")
	}
}

func TestDefaultUsesOpenTrackerConfig(t *testing.T) {
	home := tempDir(t)
	t.Setenv("HOME", home)
	s, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if mustOpen(t, filepath.Join(home, ".config", "opentracker")).ID("zai", "example") != s.ID("zai", "example") {
		t.Fatal("Default did not use the key in the OpenTracker config directory")
	}
}

func TestConcurrentOpenUsesOneKey(t *testing.T) {
	dir := filepath.Join(tempDir(t), "new")
	const workers = 24
	type result struct {
		id  string
		err error
	}
	start, results := make(chan struct{}), make(chan result, workers)
	for range workers {
		go func() {
			<-start
			s, err := Open(dir)
			results <- result{s.ID("deepseek", "example"), err}
		}()
	}
	close(start)
	want := mustOpen(t, dir).ID("deepseek", "example")
	for range workers {
		got := <-results
		if got.err != nil || got.id != want {
			t.Errorf("concurrent open did not load the same key: %v", got.err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != keyName {
		t.Fatalf("expected only the final key after concurrent creation: %v", err)
	}
}

func TestOpenRejectsUnsafeKeys(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup func(string) error
	}{
		{"public file", func(path string) error {
			if err := os.WriteFile(path, make([]byte, keySize), 0600); err != nil {
				return err
			}
			return os.Chmod(path, 0644)
		}},
		{"oversized file", func(path string) error { return os.WriteFile(path, make([]byte, keySize+1), 0600) }},
		{"truncated file", func(path string) error { return os.WriteFile(path, nil, 0600) }},
		{"directory", func(path string) error { return os.Mkdir(path, 0700) }},
		{"FIFO", func(path string) error { return unix.Mkfifo(path, 0600) }},
		{"dangling symlink", func(path string) error { return os.Symlink("missing", path) }},
		{"hard link", func(path string) error {
			other := path + ".copy"
			if err := os.WriteFile(other, make([]byte, keySize), 0600); err != nil {
				return err
			}
			return os.Link(other, path)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := tempDir(t)
			path := filepath.Join(dir, keyName)
			if err := test.setup(path); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(dir); s != nil || err == nil {
				t.Fatal("opened an unsafe key")
			}
		})
	}
}

func TestOpenRejectsUnsafeDirectories(t *testing.T) {
	dir := tempDir(t)
	alias := filepath.Join(tempDir(t), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(alias); s != nil || err == nil {
		t.Fatal("opened a symlink directory")
	}
	if s, err := Open(filepath.Join(alias, "private")); s != nil || err == nil {
		t.Fatal("opened a directory under a symlink")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(dir); s != nil || err == nil {
		t.Fatal("opened a nonprivate directory")
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(filepath.Join(dir, "private")); s != nil || err == nil {
		t.Fatal("opened a directory under a writable ancestor")
	}
}
