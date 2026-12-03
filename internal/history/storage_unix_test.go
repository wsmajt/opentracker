//go:build linux || darwin

package history

import (
	"os"
	"path/filepath"
	"testing"
)

func privateTestRoot(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRejectsUnsafeHistoryAncestors(t *testing.T) {
	for _, kind := range []string{"symlink", "replaceable", "foreign"} {
		t.Run(kind, func(t *testing.T) {
			root := privateTestRoot(t)
			parent := filepath.Join(root, "parent")
			actual := parent
			if kind == "symlink" {
				actual = filepath.Join(root, "target")
			}
			if err := os.MkdirAll(filepath.Join(actual, "history"), 0700); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "symlink":
				if err := os.Symlink(actual, parent); err != nil {
					t.Fatal(err)
				}
			case "replaceable":
				if err := os.Chmod(parent, 0777); err != nil {
					t.Fatal(err)
				}
			case "foreign":
				if os.Geteuid() != 0 {
					t.Skip("changing the ancestor owner requires root")
				}
				if err := os.Chown(parent, 65534, -1); err != nil {
					t.Fatal(err)
				}
			}
			store := NewStore(filepath.Join(parent, "history"))
			if _, err := store.Read(now); err == nil {
				t.Error("read accepted unsafe ancestor")
			}
			if err := store.Record(reportWith(matches("zai", "a", now)), now); err == nil {
				t.Error("write accepted unsafe ancestor")
			}
			if _, err := os.Lstat(filepath.Join(actual, "history", ".lock")); !os.IsNotExist(err) {
				t.Fatalf("opened a lock under the unsafe ancestor: %v", err)
			}
		})
	}
}

func TestRejectsUnsafeHistoryFiles(t *testing.T) {
	for _, name := range []string{".lock", fileName} {
		for _, kind := range []string{"symlink", "hardlink", "public", "directory", "foreign"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				root := privateTestRoot(t)
				store := NewStore(filepath.Join(root, "history"))
				if err := os.Mkdir(store.dir, 0700); err != nil {
					t.Fatal(err)
				}
				victim := filepath.Join(root, "victim")
				if err := os.WriteFile(victim, []byte(`{"schemaVersion":1,"observations":[]}`), 0600); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(store.dir, name)
				var err error
				switch kind {
				case "symlink":
					err = os.Symlink(victim, path)
				case "hardlink":
					err = os.Link(victim, path)
				case "public":
					if err = os.Rename(victim, path); err == nil {
						err = os.Chmod(path, 0644)
					}
				case "directory":
					err = os.Mkdir(path, 0700)
				case "foreign":
					if os.Geteuid() != 0 {
						t.Skip("changing the file owner requires root")
					}
					if err = os.Rename(victim, path); err == nil {
						err = os.Chown(path, 65534, -1)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				if name == fileName {
					if _, err := store.Read(now); err == nil {
						t.Error("read accepted unsafe history file")
					}
				}
				if err := store.Record(reportWith(matches("zai", "a", now)), now); err == nil {
					t.Error("write accepted unsafe history file")
				}
			})
		}
	}
}

func TestHistoryOperationsStayInTheOpenedDirectory(t *testing.T) {
	root := privateTestRoot(t)
	path := filepath.Join(root, "history")
	dir, err := openDirectory(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.close()
	moved := filepath.Join(root, "moved")
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := dir.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := dir.write(emptyHistory()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{fileName, ".lock"} {
		if _, err := os.Stat(filepath.Join(moved, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(path, name)); !os.IsNotExist(err) {
			t.Fatalf("used replacement directory: %v", err)
		}
	}
}
