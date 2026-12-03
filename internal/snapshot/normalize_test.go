package snapshot

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"opentracker/internal/provider/opencode"
)

func TestNormalizeOpenCodeMeasuredOmitsMissingMetersAndCountdowns(t *testing.T) {
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	usage := opencode.GoUsage{
		Rolling: &opencode.UsageWindow{UsedPercent: 0, WindowMinutes: 60},
		Monthly: &opencode.UsageWindow{UsedPercent: 25, ResetsAt: "2027-01-01T01:00:00.123+01:00"},
	}
	o, err := NormalizeOpenCodeMeasured(usage, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(o)
	const want = `{"provider":"opencode-go","transport":"direct","sourceId":null,"observedAt":"2026-12-03T09:00:00Z","windows":[{"key":"rolling","usedPercent":0},{"key":"monthly","usedPercent":25,"resetsAt":"2027-01-01T00:00:00.123Z"}]}`
	if err != nil || string(got) != want {
		t.Fatalf("got %s (%v), want %s", got, err, want)
	}
	if _, err := NormalizeOpenCodeMeasured(opencode.GoUsage{}, now); err != CodeInvalidResponse {
		t.Fatalf("empty measured Go usage returned %v", err)
	}
	if _, err := Normalize("opencode-go", usage, now); err != CodeUnsupported {
		t.Fatalf("generic normalization accepted ambiguous Go usage: %v", err)
	}
}

func TestNormalize(t *testing.T) {
	observed := time.Date(2026, 12, 3, 10, 0, 0, 0, time.FixedZone("local", 3600))
	tests := []struct {
		provider string
		fixture  string
		want     string
	}{
		{"opencode-zen", `{"billingMode":"prepaid","balanceMicroCents":"123456789012345678901","creditLimitMicroCents":null,"availableMicroCents":"0","balanceDollars":1}`, `"amounts":[{"kind":"balance","value":"1234567890123.45678901","currency":"USD"},{"kind":"remaining","value":"0.00000000","currency":"USD"}],"billing":{"mode":"prepaid"}`},
		{"opencode-zen", `{"rolling":{"usedPercent":0,"windowMinutes":5}}`, `"windows":[{"key":"rolling","usedPercent":0}]`},
		{"codex", `{"primary":{"usedPercent":0,"windowSeconds":120},"secondary":{"windowSeconds":60},"creditsRemaining":0,"resetCredits":{"applicable":0},"plan":"private-marker","accountEmail":"private-marker","resetTarget":{"accountId":"private-marker"}}`, `"windows":[{"key":"primary","usedPercent":0,"windowSeconds":120}],"creditUsage":[{"kind":"balance","value":"0"},{"kind":"reset_applicable","value":"0"}]`},
		{"claude", `{"fiveHour":{"usedPercent":1.25,"windowSeconds":18000,"resetsAt":"2026-12-03T11:00:00+01:00"},"sevenDay":{"resetsAt":"private-marker"},"source":"private-marker","updatedAt":"private-marker"}`, `"windows":[{"key":"fiveHour","usedPercent":1.25,"windowSeconds":18000,"resetsAt":"2026-12-03T10:00:00Z"}]`},
		{"zai", `{"weekly":{"usedPercent":13,"windowMinutes":10080},"plan":"private-marker"}`, `"windows":[{"key":"weekly","usedPercent":13,"windowSeconds":604800}]`},
		{"openrouter", `{"currency":"USD","dailySpendUsd":0.000,"monthlySpendUsd":1234567890123456789.123456789,"hasLimit":false,"limitReset":"private-marker"}`, `"amounts":[{"kind":"spend","value":"0.000","currency":"USD","period":"daily"},{"kind":"spend","value":"1234567890123456789.123456789","currency":"USD","period":"monthly"}],"billing":{"hasLimit":false}`},
		{"deepseek", `{"available":false,"balances":[{"total":"0.00","currency":"USD"},{"total":"1.23","currency":"CNY"},{"total":"0","currency":"private-marker"}]}`, `"amounts":[{"kind":"balance","value":"1.23","currency":"CNY"},{"kind":"balance","value":"0.00","currency":"USD"}],"billing":{"available":false}`},
		{"copilot", `{"timePeriod":{"year":2026,"month":2},"usageItems":[{"product":"copilot","sku":"private-marker","model":"private-marker","unitType":"private-marker","grossQuantity":2.00,"discountQuantity":1e0,"netQuantity":1},{"product":"Copilot","unitType":"another-unit","grossQuantity":0,"discountQuantity":0,"netQuantity":0}]}`, `"creditUsage":[{"kind":"usage","unit":"unknown","period":"2026-02","grossQuantity":"0","discountQuantity":"0","netQuantity":"0"},{"kind":"usage","unit":"unknown","period":"2026-02","grossQuantity":"2.00","discountQuantity":"1e0","netQuantity":"1"}]`},
		{"kimi", `{"experimental":true,"windows":[{"id":"7d","used_percent":18},{"id":"private-marker","used_percent":1},{"id":"5h","used_percent":0,"reset_at":"2026-12-03T11:00:00Z"}]}`, `"windows":[{"key":"5h","usedPercent":0,"resetsAt":"2026-12-03T11:00:00Z"},{"key":"7d","usedPercent":18}],"experimental":true`},
		{"cursor", `{"experimental":true,"plan":"private-marker","windows":[{"id":"monthly","usedPercent":0,"resetsAt":"2026-12-30T00:00:00Z"},{"id":"private-marker","usedPercent":3}]}`, `"windows":[{"key":"monthly","usedPercent":0,"resetsAt":"2026-12-30T00:00:00Z"}],"experimental":true`},
		{"cursor", `{"experimental":true,"windows":[],"spendUsd":"12.4800"}`, `"amounts":[{"kind":"spend","value":"12.4800","currency":"USD"}],"experimental":true`},
		{"antigravity", `{"experimental":true,"groups":[{"label":"Gemini Models","windows":[{"id":"weekly","usedPercent":0,"resetsAt":"2026-12-30T00:00:00Z"}]},{"label":"Claude and GPT models","windows":[{"id":"weekly","usedPercent":24}]},{"label":"private-marker","windows":[{"id":"5h","usedPercent":10}]}]}`, `"windows":[{"key":"weekly","group":"Gemini Models","usedPercent":0,"resetsAt":"2026-12-30T00:00:00Z"},{"key":"weekly","group":"Claude and GPT models","usedPercent":24}],"experimental":true`},
	}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			o, err := Normalize(tt.provider, json.RawMessage(tt.fixture), observed)
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(o)
			want := `{"provider":"` + tt.provider + `","transport":"direct","sourceId":null,"observedAt":"2026-12-03T09:00:00Z",` + tt.want + `}`
			if err != nil || string(got) != want || strings.Contains(string(got), "private-marker") {
				t.Fatalf("got %s (%v), want %s", got, err, want)
			}
		})
	}
}

func TestNormalizeRejectsMissingMeasurements(t *testing.T) {
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	if _, err := Normalize("opencode-go", json.RawMessage(`{"rolling":{"usedPercent":0,"windowMinutes":0}}`), now); err != CodeUnsupported {
		t.Fatalf("Go normalization returned %v", err)
	}
	if _, err := Normalize("claude", json.RawMessage(`{"updatedAt":"2026-12-03T09:00:00Z","fiveHour":{"windowSeconds":18000}}`), now); err != CodeInvalidResponse {
		t.Fatalf("Claude normalization returned %v for missing usage", err)
	}
	if _, err := Normalize("claude", json.RawMessage(`{"updatedAt":"2026-12-03T09:00:00Z","fiveHour":{"usedPercent":0}}`), time.Time{}); err != CodeInvalidResponse {
		t.Fatalf("Claude normalization returned %v for missing fetch time", err)
	}
}

func TestReportUsesEmptyLists(t *testing.T) {
	got, err := json.Marshal(NewReport())
	const want = `{"schemaVersion":1,"observations":[],"errors":[]}`
	if err != nil || string(got) != want {
		t.Fatalf("got %s (%v), want %s", got, err, want)
	}
}
