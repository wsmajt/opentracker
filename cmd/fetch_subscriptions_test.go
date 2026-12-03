package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/snapshot"
)

func TestFetchSubscriptionReportOmitsSubscriptionsByDefault(t *testing.T) {
	data, err := json.Marshal(snapshot.NewReport())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"subscriptions"`) {
		t.Fatalf("unexpected subscriptions field: %s", data)
	}
}

func TestFetchSubscriptionReportKeepsSafeRowsOnPartialFailure(t *testing.T) {
	report := snapshot.NewReport()
	report.Observations = append(report.Observations, snapshot.Observation{Provider: "claude"})
	report.Errors = append(report.Errors, snapshot.Error{Provider: "claude", Code: snapshot.CodeAuth})
	willRenew := false
	calls := 0
	err := addFetchSubscriptions(context.Background(), &report, func(context.Context) ([]cliproxyapi.Subscription, string, error) {
		calls++
		return []cliproxyapi.Subscription{
			{AccountID: "private-live-id", Plan: "team", ActiveUntil: "2030-07-14T10:15:00Z", ExactDate: true, Source: "live", WillRenew: &willRenew, BillingPeriod: "monthly"},
			{AccountID: "private-token-id", Plan: "plus", ActiveUntil: "2030-03-15T00:00:00Z", Source: "token"},
		}, "private warning", nil
	})
	if calls != 1 || err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("subscription fetch called %d times, error: %v", calls, err)
	}
	if len(report.Observations) != 1 || len(report.Errors) != 2 || report.Errors[0].Provider != "claude" || report.Errors[1].Code != snapshot.CodeUnavailable {
		t.Fatalf("unexpected partial report: %+v", report)
	}
	data, err := json.Marshal(report.Subscriptions)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"provider":"codex","plan":"team","activeUntil":"2030-07-14T10:15:00Z","exactDate":true,"willRenew":false,"source":"live","billingPeriod":"monthly"},{"provider":"codex","plan":"plus","activeUntil":"2030-03-15T00:00:00Z","source":"token"}]`
	if string(data) != want {
		t.Fatalf("subscriptions = %s; want %s", data, want)
	}
}
