package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCursorStatusFindsExecutableWithoutRunningIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("The executable stub requires a POSIX shell.")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	marker := filepath.Join(dir, "ran")
	t.Setenv("CURSOR_TEST_MARKER", marker)
	stub := []byte("#!/bin/sh\n: > \"$CURSOR_TEST_MARKER\"\nprintf '%s\\n' private-account@example.invalid\n")
	if err := os.WriteFile(filepath.Join(dir, "cursor-agent"), stub, 0700); err != nil {
		t.Fatal(err)
	}

	checkCursorStatus(t, "cursor-agent is available on PATH. Sign-in status was not checked. Cursor usage quota is unavailable.\n")
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Expected no execution marker, got %v", err)
	}
}

func TestCursorStatusReportsMissingExecutable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	checkCursorStatus(t, "cursor-agent is not available on PATH. Sign-in status was not checked. Cursor usage quota is unavailable.\n")
}

func checkCursorStatus(t *testing.T, want string) {
	t.Helper()
	var output bytes.Buffer
	cmd := newCursorCmd()
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"status"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != want {
		t.Fatalf("Got %q, want %q", got, want)
	}
}
