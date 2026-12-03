package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"opentracker/internal/provider/deepseek"
	"opentracker/internal/snapshot"
)

func TestNormalizedAntigravityRejectsHistoryBeforeFetching(t *testing.T) {
	oldFormat, oldRecord := fetchFormat, recordHistory
	t.Cleanup(func() { fetchFormat, recordHistory = oldFormat, oldRecord })
	fetchFormat, recordHistory = "normalized", true
	t.Setenv("PATH", t.TempDir())
	err := fetchCmd.RunE(fetchCmd, []string{"antigravity"})
	if err == nil || !strings.Contains(err.Error(), "agy usage does not identify the account") {
		t.Fatalf("expected history rejection, got %v", err)
	}
}

func TestNormalizedFetchDoesNotRecordUnconfiguredObservations(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("private history is supported on Linux and macOS")
	}
	home := t.TempDir()
	state := filepath.Join(home, "state")
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv(deepseek.EnvKey, "")
	keyring.MockInit()

	for _, flags := range [][2]bool{{false, false}, {true, false}, {true, true}} {
		r, err := collectFetchReport(t.Context(), "deepseek", flags[0], flags[1])
		if err == nil || r.SchemaVersion != 1 || len(r.Observations) != 0 || len(r.Errors) != 1 || r.Errors[0].Code != snapshot.CodeNotConfigured || r.Errors[0].SourceID != nil {
			t.Fatalf("report with flags %v = %+v, %v", flags, r, err)
		}
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("unconfigured fetch created a history file or directory: %v", err)
	}
}
