package opencode

import (
	"fmt"
	"testing"
)

func TestParseGoSubscription(t *testing.T) {
	const start = "2030-01-01T00:00:00Z"
	const end = "2030-02-01T00:00:00.125Z"
	fixture := fmt.Sprintf(goStatusJSON, start, end, start, start, start, start)
	for _, tc := range []struct {
		name, body string
		cancels    bool
		invalid    bool
	}{
		{name: "captured status", body: fixture, cancels: true},
		{name: "no cancellation field", body: `{"access":{"endsAt":"` + end + `"}}`},
		{name: "false does not confirm renewal", body: `{"access":{"endsAt":"` + end + `","cancelAtPeriodEnd":false}}`},
		{name: "conflicting flags", body: `{"cancelAtPeriodEnd":true,"access":{"endsAt":"` + end + `","cancelAtPeriodEnd":false}}`},
		{name: "meter reset is not the period end", body: `{"access":{"meters":{"month":{"resetsAt":"` + end + `"}}}}`, invalid: true},
		{name: "invalid period end", body: `{"access":{"endsAt":"invalid"}}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row, err := parseGoSubscription([]byte(tc.body))
			if tc.invalid {
				if err == nil {
					t.Fatal("expected an invalid period end error")
				}
				return
			}
			if err != nil || row.ActiveUntil != end {
				t.Fatalf("got %+v, %v; want period end %s", row, err, end)
			}
			if tc.cancels && (row.WillRenew == nil || *row.WillRenew) || !tc.cancels && row.WillRenew != nil {
				t.Fatalf("unexpected renewal status: %+v", row)
			}
		})
	}
}
