package history

import (
	"math"
	"regexp"
	"time"

	"opentracker/internal/snapshot"
)

type Observation struct {
	Provider   string    `json:"provider"`
	SourceID   string    `json:"sourceId"`
	ObservedAt time.Time `json:"observedAt"`
	Windows    []Window  `json:"windows,omitempty"`
	Amounts    []Amount  `json:"amounts,omitempty"`
}

type Window struct {
	Key           string     `json:"key"`
	UsedPercent   float64    `json:"usedPercent"`
	WindowSeconds *int64     `json:"windowSeconds,omitempty"`
	ResetsAt      *time.Time `json:"resetsAt,omitempty"`
}

type Amount struct {
	Kind     snapshot.AmountKind `json:"kind"`
	Value    string              `json:"value"`
	Currency string              `json:"currency"`
	Period   string              `json:"period,omitempty"`
}

var sourceID = regexp.MustCompile(`^v1-[0-9a-f]{64}$`)
var decimal = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$`)

func validIdentity(provider, id string) bool {
	switch provider {
	case "openrouter", "deepseek", "zai", "kimi", "opencode-go", "opencode-zen", "claude", "codex":
		return sourceID.MatchString(id)
	default:
		return false
	}
}

func fromSnapshot(o snapshot.Observation, now time.Time) (Observation, bool) {
	if (o.Transport != "" && o.Transport != "direct") || o.SourceID == nil || !validIdentity(o.Provider, *o.SourceID) || !retained(o.ObservedAt, now) {
		return Observation{}, false
	}
	row := Observation{Provider: o.Provider, SourceID: *o.SourceID, ObservedAt: o.ObservedAt}
	for _, w := range o.Windows {
		addWindow(&row, Window{Key: w.Key, UsedPercent: w.UsedPercent, WindowSeconds: w.WindowSeconds, ResetsAt: w.ResetsAt})
	}
	for _, a := range o.Amounts {
		addAmount(&row, Amount(a))
	}
	row.ObservedAt = row.ObservedAt.UTC()
	return row, row.hasMetrics()
}

func (o Observation) hasMetrics() bool {
	return len(o.Windows) > 0 || len(o.Amounts) > 0
}

func sanitize(o Observation) Observation {
	row := Observation{Provider: o.Provider, SourceID: o.SourceID, ObservedAt: o.ObservedAt.UTC()}
	for _, w := range o.Windows {
		addWindow(&row, w)
	}
	for _, a := range o.Amounts {
		addAmount(&row, a)
	}
	return row
}

func addWindow(o *Observation, w Window) {
	allowed := false
	switch o.Provider {
	case "opencode-go":
		allowed = w.Key == "rolling" || w.Key == "weekly" || w.Key == "monthly"
	case "zai":
		allowed = w.Key == "fiveHour" || w.Key == "weekly"
	case "kimi":
		allowed = w.Key == "5h" || w.Key == "7d" || w.Key == "month_total" || w.Key == "month_code"
	case "codex":
		allowed = w.Key == "primary" || w.Key == "secondary"
	case "claude":
		allowed = w.Key == "fiveHour" || w.Key == "sevenDay" || w.Key == "sonnet" || w.Key == "opus"
	}
	if !allowed || math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) || w.UsedPercent < 0 {
		return
	}
	for _, existing := range o.Windows {
		if existing.Key == w.Key {
			return
		}
	}
	if w.WindowSeconds != nil {
		if v := *w.WindowSeconds; v >= 0 {
			w.WindowSeconds = &v
		} else {
			w.WindowSeconds = nil
		}
	}
	if w.ResetsAt != nil {
		t := w.ResetsAt.UTC()
		if t.IsZero() || t.Year() < 1 || t.Year() > 9999 {
			w.ResetsAt = nil
		} else {
			w.ResetsAt = &t
		}
	}
	o.Windows = append(o.Windows, w)
}

func addAmount(o *Observation, a Amount) {
	if len(a.Value) > 80 || !decimal.MatchString(a.Value) {
		return
	}
	switch o.Provider {
	case "opencode-zen":
		if a.Currency != "USD" || a.Kind != snapshot.Balance || a.Period != "" {
			return
		}
	case "openrouter":
		if a.Currency != "USD" || (a.Kind != snapshot.Spend && a.Kind != snapshot.Limit && a.Kind != snapshot.Remaining) {
			return
		}
		switch a.Period {
		case "", "daily", "weekly", "monthly":
		default:
			return
		}
	case "deepseek":
		if (a.Currency != "USD" && a.Currency != "CNY") || a.Kind != snapshot.Balance || a.Period != "" {
			return
		}
	default:
		return
	}
	for _, existing := range o.Amounts {
		if existing.Kind == a.Kind && existing.Currency == a.Currency && existing.Period == a.Period {
			return
		}
	}
	o.Amounts = append(o.Amounts, a)
}
