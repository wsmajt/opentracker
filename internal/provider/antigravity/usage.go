package antigravity

import (
	"encoding/json"
	"errors"
	"time"
)

type Usage struct {
	Experimental bool    `json:"experimental"`
	Groups       []Group `json:"groups"`
}

type Group struct {
	Label   string   `json:"label"`
	Windows []Window `json:"windows"`
}

type Window struct {
	ID          string     `json:"id"`
	UsedPercent float64    `json:"usedPercent"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
}

func (antigravityProvider) Parse(raw string) (interface{}, error) {
	var report struct {
		Status  string `json:"status"`
		Command struct {
			Name string `json:"name"`
			Data struct {
				Groups []struct {
					Name        string            `json:"name"`
					DisplayName string            `json:"displayName"`
					Buckets     []json.RawMessage `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if json.Unmarshal([]byte(raw), &report) != nil || report.Status != "SUCCESS" || report.Command.Name != "usage" {
		return nil, errors.New("agy did not return a successful usage report")
	}
	usage := Usage{Experimental: true}
	seenGroups := make(map[string]bool)
	for _, source := range report.Command.Data.Groups {
		label := source.Name
		if label == "" {
			label = source.DisplayName
		}
		switch label {
		case "Gemini Models", "Claude and GPT models", "Gemini 4 Argon":
		default:
			continue
		}
		if seenGroups[label] {
			continue
		}
		group := Group{Label: label}
		seenWindows := make(map[string]bool)
		for _, rawBucket := range source.Buckets {
			var bucket struct {
				Window    string          `json:"window"`
				Remaining *float64        `json:"remaining_fraction"`
				Reset     json.RawMessage `json:"reset_time"`
				Disabled  bool            `json:"disabled"`
			}
			if json.Unmarshal(rawBucket, &bucket) != nil || bucket.Disabled ||
				(bucket.Window != "5h" && bucket.Window != "weekly") || seenWindows[bucket.Window] ||
				bucket.Remaining == nil || *bucket.Remaining < 0 || *bucket.Remaining > 1 {
				continue
			}
			window := Window{ID: bucket.Window, UsedPercent: (1 - *bucket.Remaining) * 100}
			var reset time.Time
			if len(bucket.Reset) != 0 && json.Unmarshal(bucket.Reset, &reset) == nil && !reset.IsZero() {
				utc := reset.UTC()
				if utc.Year() >= 0 && utc.Year() <= 9999 {
					window.ResetsAt = &utc
				}
			}
			group.Windows = append(group.Windows, window)
			seenWindows[bucket.Window] = true
		}
		if len(group.Windows) > 0 {
			usage.Groups = append(usage.Groups, group)
			seenGroups[group.Label] = true
		}
	}
	if len(usage.Groups) == 0 {
		return nil, errors.New("agy usage report contains no supported quota measurements")
	}
	return usage, nil
}
