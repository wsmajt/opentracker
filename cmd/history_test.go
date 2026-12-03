package cmd

import (
	"bytes"
	"encoding/json"
	"testing"

	"opentracker/internal/history"
)

func TestHistoryCommandPrintsVersionedEmptyJSON(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var output bytes.Buffer
	previous := historyCmd.OutOrStdout()
	historyCmd.SetOut(&output)
	t.Cleanup(func() { historyCmd.SetOut(previous) })
	if err := historyCmd.RunE(historyCmd, nil); err != nil {
		t.Fatal(err)
	}
	var got history.History
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != 1 || got.Observations == nil || len(got.Observations) != 0 {
		t.Fatalf("history = %s", output.String())
	}
}
