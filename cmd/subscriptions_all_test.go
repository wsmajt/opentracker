package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/provider/opencode"
)

func TestSubscriptionsAllKeepsRowsOnPartialFailure(t *testing.T) {
	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&output)
	const date = "2030-02-01T00:00:00Z"
	err := runSubscriptionsAll(cmd, func(context.Context) ([]cliproxyapi.Subscription, string, error) {
		return []cliproxyapi.Subscription{
			{AccountID: "private-one", ActiveUntil: date, Plan: "plus", Source: "live"},
			{AccountID: "private-two", ActiveUntil: date, Plan: "plus", Source: "live"},
		}, "Check the Codex credentials in CLIProxyAPI and retry.", nil
	}, func(context.Context) (opencode.GoSubscription, error) {
		return opencode.GoSubscription{ActiveUntil: date}, nil
	})
	if err == nil || !strings.Contains(err.Error(), "Check the Codex credentials") {
		t.Fatalf("expected an actionable partial failure, got %v", err)
	}
	if strings.Contains(output.String(), "private") || strings.Contains(output.String(), "accountId") || strings.Contains(output.String(), "willRenew") {
		t.Fatalf("unexpected fields in output: %s", output.String())
	}
	var rows []subscriptionRow
	if err := json.Unmarshal(output.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Provider != "codex" || rows[1].Provider != "codex" || rows[2] != (subscriptionRow{Provider: "opencode-go", Plan: "go", ActiveUntil: date, Source: "live"}) {
		t.Fatalf("unexpected rows: %+v", rows)
	}
}
