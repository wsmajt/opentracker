package kimi

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

type Usage struct {
	Experimental bool     `json:"experimental"`
	Windows      []Window `json:"windows"`
}

type Window struct {
	ID          string     `json:"id"`
	UsedPercent float64    `json:"used_percent"`
	ResetAt     *time.Time `json:"reset_at,omitempty"`
}

type usageResponse struct {
	Usage  *counts `json:"usage"`
	Limits []struct {
		Window struct {
			Duration counter `json:"duration"`
			TimeUnit string  `json:"timeUnit"`
		} `json:"window"`
		Detail *counts `json:"detail"`
	} `json:"limits"`
	Usages map[string]json.RawMessage `json:"usages"`
}

type counts struct {
	Limit     *counter `json:"limit"`
	Used      *counter `json:"used"`
	Remaining *counter `json:"remaining"`
	ResetTime string   `json:"resetTime"`
}

type counter int64

func (c *counter) UnmarshalJSON(b []byte) error {
	s := string(b)
	if strings.HasPrefix(s, `"`) {
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return errors.New("invalid Kimi Code quota counter")
	}
	*c = counter(n)
	return nil
}

var errUsage = errors.New("unsupported Kimi Code usage response")

func (*kimiProvider) Parse(body string) (interface{}, error) {
	var response usageResponse
	if len(body) > maxBody || json.Unmarshal([]byte(body), &response) != nil {
		return nil, errUsage
	}
	result := Usage{Experimental: true}
	counters := map[string]*counts{"7d": response.Usage}
	for _, limit := range response.Limits {
		if limit.Window.Duration == 300 && limit.Window.TimeUnit == "TIME_UNIT_MINUTE" && limit.Detail != nil {
			if counters["5h"] != nil {
				return nil, errUsage
			}
			counters["5h"] = limit.Detail
		}
	}
	for _, id := range []string{"5h", "7d", "month_total", "month_code"} {
		countWindow, err := counters[id].window(id)
		if err != nil {
			return nil, err
		}
		var ratioWindow *Window
		if raw, ok := response.Usages["limit_"+id]; ok {
			var ratio struct {
				UsedRatio *float64 `json:"used_ratio"`
				ResetTime string   `json:"reset_time"`
			}
			if json.Unmarshal(raw, &ratio) != nil {
				return nil, errUsage
			}
			if ratio.UsedRatio != nil {
				percent := *ratio.UsedRatio * 100
				if percent < 0 || math.IsInf(percent, 0) {
					return nil, errUsage
				}
				ratioWindow = &Window{ID: id, UsedPercent: percent, ResetAt: resetAt(ratio.ResetTime)}
			}
		}
		window, err := reconcile(countWindow, ratioWindow)
		if err != nil {
			return nil, err
		}
		if window != nil {
			result.Windows = append(result.Windows, *window)
		}
	}
	if len(result.Windows) == 0 {
		return nil, errUsage
	}
	return result, nil
}

func (c *counts) window(id string) (*Window, error) {
	if c == nil || c.Limit == nil || *c.Limit == 0 {
		return nil, nil
	}
	used := c.Used
	if c.Remaining != nil {
		if *c.Remaining > *c.Limit || (used != nil && *c.Limit-*c.Remaining != *used) {
			return nil, errUsage
		}
		difference := *c.Limit - *c.Remaining
		used = &difference
	}
	if used == nil {
		return nil, nil
	}
	return &Window{ID: id, UsedPercent: float64(*used) / float64(*c.Limit) * 100, ResetAt: resetAt(c.ResetTime)}, nil
}

func reconcile(count, ratio *Window) (*Window, error) {
	if ratio == nil {
		return count, nil
	}
	if count == nil {
		return ratio, nil
	}
	if count.ResetAt == nil || ratio.ResetAt == nil {
		if math.Abs(count.UsedPercent-ratio.UsedPercent) > 1e-9 {
			return nil, errUsage
		}
		if ratio.ResetAt == nil {
			ratio.ResetAt = count.ResetAt
		}
		return ratio, nil
	}
	// The API can report zero in a ratio pool while the counter shows usage.
	// CodexBar's fixtures match the two windows if their resets differ by less than two seconds.
	if delta := count.ResetAt.Sub(*ratio.ResetAt); delta > -2*time.Second && delta < 2*time.Second && count.UsedPercent > ratio.UsedPercent {
		return count, nil
	}
	return ratio, nil
}

func resetAt(value string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}
