package snapshot

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"time"

	"opentracker/internal/provider/opencode"
)

type object map[string]json.RawMessage

// NormalizeOpenCodeMeasured accepts Go usage from the read-only ParseObservation path.
// Do not pass legacy Go usage, which fills in missing meters with zeros.
func NormalizeOpenCodeMeasured(usage opencode.GoUsage, observedAt time.Time) (Observation, error) {
	if observedAt.IsZero() {
		return Observation{}, CodeInvalidResponse
	}
	o := Observation{Provider: "opencode-go", Transport: "direct", ObservedAt: observedAt.UTC()}
	for _, meter := range []struct {
		key    string
		window *opencode.UsageWindow
	}{{"rolling", usage.Rolling}, {"weekly", usage.Weekly}, {"monthly", usage.Monthly}} {
		if meter.window == nil {
			continue
		}
		w := Window{Key: meter.key, UsedPercent: float64(meter.window.UsedPercent), ResetsAt: resetTime(meter.window.ResetsAt)}
		o.Windows = append(o.Windows, w)
	}
	if len(o.Windows) == 0 {
		return Observation{}, CodeInvalidResponse
	}
	return o, nil
}

// Normalize projects a provider's public usage DTO. observedAt must be the fresh fetch time.
func Normalize(providerName string, usage any, observedAt time.Time) (Observation, error) {
	switch providerName {
	case "opencode-zen", "codex", "claude", "zai", "openrouter", "deepseek", "copilot", "kimi", "cursor", "antigravity":
	default:
		// OpenCode Go's public DTO does not distinguish absent meters from zero usage.
		return Observation{}, CodeUnsupported
	}
	if observedAt.IsZero() {
		return Observation{}, CodeInvalidResponse
	}
	raw, err := json.Marshal(usage)
	var data object
	if err != nil || json.Unmarshal(raw, &data) != nil || data == nil {
		return Observation{}, CodeInvalidResponse
	}
	o := Observation{Provider: providerName, Transport: "direct", ObservedAt: observedAt.UTC()}
	switch providerName {
	case "opencode-zen":
		o.addWindows(data, "", "rolling", "weekly")
		o.addZen(data)
	case "codex":
		o.addWindows(data, "windowSeconds", "primary", "secondary")
		o.addCredit("balance", data["creditsRemaining"])
		reset := get[object](data["resetCredits"])
		o.addCredit("reset_available", reset["available"])
		o.addCredit("reset_applicable", reset["applicable"])
	case "claude":
		o.addWindows(data, "windowSeconds", "fiveHour", "sevenDay", "sonnet", "opus")
	case "zai":
		o.addWindows(data, "windowMinutes", "fiveHour", "weekly")
		switch plan := get[string](data["plan"]); plan {
		case "lite", "pro", "max":
			o.Billing = &Billing{Plan: plan}
		}
	case "openrouter":
		o.addOpenRouter(data)
	case "deepseek":
		o.addDeepSeek(data)
	case "copilot":
		if !o.addCopilot(data) {
			return Observation{}, CodeInvalidResponse
		}
		return o, nil
	case "kimi":
		o.addKimi(data)
	case "antigravity":
		if !get[bool](data["experimental"]) {
			return Observation{}, CodeInvalidResponse
		}
		experimental := true
		o.Experimental = &experimental
		seen := map[[2]string]bool{}
		for _, group := range get[[]object](data["groups"]) {
			label := get[string](group["label"])
			switch label {
			case "Gemini Models", "Claude and GPT models", "Gemini 4 Argon":
			default:
				continue
			}
			for _, row := range get[[]object](group["windows"]) {
				key := get[string](row["id"])
				identity := [2]string{label, key}
				if (key != "5h" && key != "weekly") || seen[identity] {
					continue
				}
				if w, ok := usageWindow(key, row["usedPercent"], row["resetsAt"]); ok && w.UsedPercent >= 0 && w.UsedPercent <= 100 {
					w.Group = label
					o.Windows = append(o.Windows, w)
					seen[identity] = true
				}
			}
		}
	case "cursor":
		if !get[bool](data["experimental"]) {
			return Observation{}, CodeInvalidResponse
		}
		experimental := true
		o.Experimental = &experimental
		seen := map[string]bool{}
		for _, row := range get[[]object](data["windows"]) {
			key := get[string](row["id"])
			if (key != "monthly" && key != "plan") || seen[key] {
				continue
			}
			if w, ok := usageWindow(key, row["usedPercent"], row["resetsAt"]); ok && w.UsedPercent >= 0 {
				o.Windows = append(o.Windows, w)
				seen[key] = true
			}
		}
		if spend := get[string](data["spendUsd"]); digits.MatchString(spend) && !strings.HasPrefix(spend, "-") {
			o.addAmount(Spend, spend, "USD", "")
		}
	}
	if len(o.Windows) == 0 && len(o.Amounts) == 0 && len(o.CreditUsage) == 0 && o.Billing == nil {
		return Observation{}, CodeInvalidResponse
	}
	return o, nil
}

func get[T any](raw json.RawMessage) T {
	var v T
	if json.Unmarshal(raw, &v) != nil {
		var zero T
		return zero
	}
	return v
}

func (o *Observation) addWindows(data object, duration string, keys ...string) {
	for _, key := range keys {
		row := get[object](data[key])
		w, ok := usageWindow(key, row["usedPercent"], row["resetsAt"])
		if !ok {
			continue
		}
		if n := get[*int64](row[duration]); n != nil && *n >= 0 {
			if duration == "windowMinutes" {
				if *n <= math.MaxInt64/60 {
					*n *= 60
					w.WindowSeconds = n
				}
			} else {
				w.WindowSeconds = n
			}
		}
		o.Windows = append(o.Windows, w)
	}
}

func usageWindow(key string, used, reset json.RawMessage) (Window, bool) {
	pct := get[*float64](used)
	if pct == nil {
		return Window{}, false
	}
	return Window{Key: key, UsedPercent: *pct, ResetsAt: resetTime(get[string](reset))}, true
}

func resetTime(value string) *time.Time {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		t = t.UTC()
		return &t
	}
	return nil
}

var digits = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?$`)

func number(raw json.RawMessage) string {
	if len(raw) == 0 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return ""
	}
	return get[json.Number](raw).String()
}

func (o *Observation) addAmount(kind AmountKind, value, currency, period string) {
	if value != "" {
		o.Amounts = append(o.Amounts, Amount{Kind: kind, Value: value, Currency: currency, Period: period})
	}
}

func (o *Observation) addCredit(kind string, raw json.RawMessage) {
	if value := number(raw); value != "" {
		o.CreditUsage = append(o.CreditUsage, Credit{Kind: kind, Value: value})
	}
}

func (o *Observation) addZen(data object) {
	o.addAmount(Balance, dollars(data["balanceMicroCents"]), "USD", "")
	o.addAmount(Limit, dollars(data["creditLimitMicroCents"]), "USD", "")
	o.addAmount(Remaining, dollars(data["availableMicroCents"]), "USD", "")
	if get[string](data["billingMode"]) == "prepaid" {
		o.Billing = &Billing{Mode: "prepaid"}
	}
}

func dollars(raw json.RawMessage) string {
	n, ok := new(big.Int).SetString(get[string](raw), 10)
	if !ok {
		return ""
	}
	return new(big.Rat).SetFrac(n, big.NewInt(100_000_000)).FloatString(8)
}

func (o *Observation) addOpenRouter(data object) {
	if get[string](data["currency"]) != "USD" {
		return
	}
	period := get[string](data["limitReset"])
	switch period {
	case "daily", "weekly", "monthly":
	default:
		period = ""
	}
	o.addAmount(Spend, number(data["spendUsd"]), "USD", "")
	o.addAmount(Spend, number(data["dailySpendUsd"]), "USD", "daily")
	o.addAmount(Spend, number(data["weeklySpendUsd"]), "USD", "weekly")
	o.addAmount(Spend, number(data["monthlySpendUsd"]), "USD", "monthly")
	o.addAmount(Limit, number(data["limitUsd"]), "USD", period)
	o.addAmount(Remaining, number(data["remainingUsd"]), "USD", period)
	if limited, byok := get[*bool](data["hasLimit"]), get[*bool](data["includesByok"]); limited != nil || byok != nil || period != "" {
		o.Billing = &Billing{HasLimit: limited, LimitReset: period, IncludesBYOK: byok}
	}
}

func (o *Observation) addDeepSeek(data object) {
	if available := get[*bool](data["available"]); available != nil {
		o.Billing = &Billing{Available: available}
	}
	for _, row := range get[[]object](data["balances"]) {
		currency, total := get[string](row["currency"]), get[string](row["total"])
		if (currency == "USD" || currency == "CNY") && digits.MatchString(total) {
			o.addAmount(Balance, total, currency, "")
			for _, part := range []struct{ field, period string }{{"granted", "granted"}, {"toppedUp", "topped_up"}} {
				if value := get[string](row[part.field]); digits.MatchString(value) {
					o.addAmount(Balance, value, currency, part.period)
				}
			}
		}
	}
	sort.Slice(o.Amounts, func(i, j int) bool {
		a, b := o.Amounts[i], o.Amounts[j]
		if a.Currency != b.Currency {
			return a.Currency < b.Currency
		}
		if a.Period != b.Period {
			return a.Period < b.Period
		}
		return a.Value < b.Value
	})
}

func (o *Observation) addCopilot(data object) bool {
	p := get[object](data["timePeriod"])
	year, month := get[int](p["year"]), get[int](p["month"])
	rows := get[[]object](data["usageItems"])
	if year < 1000 || year > 9999 || month < 1 || month > 12 || rows == nil {
		return false
	}
	period := fmt.Sprintf("%04d-%02d", year, month)
	for _, row := range rows {
		if !strings.EqualFold(get[string](row["product"]), "copilot") {
			continue
		}
		gross, discount, net := number(row["grossQuantity"]), number(row["discountQuantity"]), number(row["netQuantity"])
		if gross != "" && discount != "" && net != "" {
			// Keep mixed-unit rows separate without publishing unverified labels.
			o.CreditUsage = append(o.CreditUsage, Credit{Kind: "usage", Unit: "unknown", Period: period, Gross: gross, Discount: discount, Net: net})
		}
	}
	sort.Slice(o.CreditUsage, func(i, j int) bool {
		a, b := o.CreditUsage[i], o.CreditUsage[j]
		if a.Gross != b.Gross {
			return a.Gross < b.Gross
		}
		if a.Discount != b.Discount {
			return a.Discount < b.Discount
		}
		return a.Net < b.Net
	})
	return len(rows) == 0 || len(o.CreditUsage) != 0
}

func (o *Observation) addKimi(data object) {
	o.Experimental = get[*bool](data["experimental"])
	for _, row := range get[[]object](data["windows"]) {
		key := get[string](row["id"])
		switch key {
		case "5h", "7d", "month_total", "month_code":
			if w, ok := usageWindow(key, row["used_percent"], row["reset_at"]); ok {
				o.Windows = append(o.Windows, w)
			}
		}
	}
	sort.SliceStable(o.Windows, func(i, j int) bool { return o.Windows[i].Key < o.Windows[j].Key })
}
