package cursor

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type usage struct {
	Experimental bool     `json:"experimental"`
	Plan         string   `json:"plan,omitempty"`
	Windows      []window `json:"windows"`
	SpendUSD     string   `json:"spendUsd,omitempty"`
}

type window struct {
	ID          string  `json:"id"`
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    string  `json:"resetsAt,omitempty"`
}

type pool struct {
	Used  *int64 `json:"used"`
	Limit *int64 `json:"limit"`
}

func (p pool) percent() (float64, bool) {
	if p.Used == nil || *p.Used < 0 || p.Limit == nil || *p.Limit <= 0 {
		return 0, false
	}
	return 100 * float64(*p.Used) / float64(*p.Limit), true
}

func (cursorProvider) Parse(body string) (interface{}, error) {
	var summary struct {
		MembershipType string `json:"membershipType"`
		BillingStart   string `json:"billingCycleStart"`
		BillingEnd     string `json:"billingCycleEnd"`
		Individual     struct {
			Plan struct {
				pool
				Enabled          *bool    `json:"enabled"`
				TotalPercentUsed *float64 `json:"totalPercentUsed"`
			} `json:"plan"`
		} `json:"individualUsage"`
	}
	if json.Unmarshal([]byte(body), &summary) != nil {
		return nil, errors.New("invalid Cursor usage summary")
	}
	result := usage{Experimental: true, Windows: []window{}}
	switch summary.MembershipType {
	case "enterprise", "express", "free", "free_trial", "hobby", "pro", "pro_student", "pro_plus", "team", "ultra":
		result.Plan = summary.MembershipType
	}
	plan := summary.Individual.Plan
	if plan.Enabled != nil && !*plan.Enabled {
		return nil, errors.New("plan usage is disabled in the Cursor summary")
	}
	percent, ok := plan.percent()
	if plan.TotalPercentUsed != nil && *plan.TotalPercentUsed >= 0 {
		percent, ok = *plan.TotalPercentUsed, true
	}
	if ok {
		w := window{ID: "plan", UsedPercent: percent}
		if reset, err := time.Parse(time.RFC3339, summary.BillingEnd); err == nil && !reset.IsZero() {
			w.ResetsAt = reset.UTC().Format(time.RFC3339Nano)
			if start, err := time.Parse(time.RFC3339, summary.BillingStart); err == nil && !start.IsZero() && reset.Equal(nextMonth(start)) {
				w.ID = "monthly"
			}
		}
		result.Windows = append(result.Windows, w)
	} else if plan.Used != nil && *plan.Used >= 0 {
		result.SpendUSD = fmt.Sprintf("%d.%02d", *plan.Used/100, *plan.Used%100)
	}
	if len(result.Windows) == 0 && result.SpendUSD == "" {
		return nil, errors.New("no supported usage data in the Cursor summary")
	}
	return result, nil
}

func nextMonth(start time.Time) time.Time {
	day := start.Day()
	last := time.Date(start.Year(), start.Month()+2, 0, 0, 0, 0, 0, start.Location()).Day()
	return time.Date(start.Year(), start.Month()+1, min(day, last), start.Hour(), start.Minute(), start.Second(), start.Nanosecond(), start.Location())
}
