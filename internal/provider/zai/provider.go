package zai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode"

	"opentracker/internal/config"
	"opentracker/internal/provider"
)

const (
	Name             = "zai"
	quotaURL         = "https://api.z.ai/api/monitor/usage/quota/limit"
	maxResponseBytes = 64 << 10
)

type Usage struct {
	Plan     string  `json:"plan,omitempty"`
	FiveHour *Window `json:"fiveHour,omitempty"`
	Weekly   *Window `json:"weekly,omitempty"`
}

type Window struct {
	UsedPercent   float64    `json:"usedPercent"`
	ResetsAt      *time.Time `json:"resetsAt,omitempty"`
	WindowMinutes int        `json:"windowMinutes"`
}

type quotaProvider struct {
	key       string
	transport http.RoundTripper
}

func init() {
	provider.Register(Name, func(_ *config.Config) (provider.Provider, error) {
		key, err := resolveKey(NewCredentialStore())
		if err != nil {
			return nil, err
		}
		return &quotaProvider{key: key}, nil
	})
}

func (*quotaProvider) Name() string { return Name }

func (p *quotaProvider) Fetch(ctx context.Context) (string, error) {
	if p.key == "" || strings.ContainsFunc(p.key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", errors.New("invalid z.ai API key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, quotaURL, nil)
	if err != nil {
		return "", errors.New("cannot create z.ai quota request")
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Accept", "application/json")
	client := http.Client{
		Transport:     p.transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", quotaRequestError(ctx, err, "z.ai quota request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", provider.WithFailure(provider.FailureAuth, errors.New("z.ai rejected the API key"))
	case http.StatusTooManyRequests:
		return "", provider.WithFailure(provider.FailureRateLimit, errors.New("z.ai rate limit reached (HTTP 429); retry later"))
	default:
		return "", fmt.Errorf("z.ai quota endpoint returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return "", quotaRequestError(ctx, err, "cannot read z.ai quota response")
	}
	if len(body) > maxResponseBytes {
		return "", errors.New("z.ai quota response is too large")
	}
	return string(body), nil
}

func quotaRequestError(ctx context.Context, err error, fallback string) error {
	var networkError net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()) {
		return provider.WithFailure(provider.FailureNetwork, errors.New("z.ai quota request timed out; check your connection and retry"))
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return context.Canceled
	}
	return provider.WithFailure(provider.FailureNetwork, errors.New(fallback))
}

func (*quotaProvider) Parse(body string) (interface{}, error) {
	return parseUsage(body, time.Now())
}

func parseUsage(body string, now time.Time) (Usage, error) {
	var response struct {
		Code    *int  `json:"code"`
		Success *bool `json:"success"`
		Data    *struct {
			Level  string `json:"level"`
			Limits []struct {
				Type          string          `json:"type"`
				Unit          json.RawMessage `json:"unit"`
				Number        json.RawMessage `json:"number"`
				Percentage    json.RawMessage `json:"percentage"`
				NextResetTime json.RawMessage `json:"nextResetTime"`
			} `json:"limits"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(body), &response) != nil || response.Code == nil || response.Success == nil {
		return Usage{}, errors.New("invalid z.ai quota response")
	}
	if !*response.Success || *response.Code != 200 {
		return Usage{}, fmt.Errorf("z.ai rejected the quota request (code %d); check the Global API key and plan", *response.Code)
	}
	if response.Data == nil {
		return Usage{}, errors.New("z.ai quota response has no data")
	}
	var usage Usage
	switch plan := strings.ToLower(strings.TrimSpace(response.Data.Level)); plan {
	case "lite", "pro", "max":
		usage.Plan = plan
	}
	for _, kind := range []string{"CREDIT_LIMIT", "TOKENS_LIMIT"} {
		for _, limit := range response.Data.Limits {
			if limit.Type != kind {
				continue
			}
			var unit, number int
			if json.Unmarshal(limit.Unit, &unit) != nil || json.Unmarshal(limit.Number, &number) != nil {
				continue
			}
			var window **Window
			var duration time.Duration
			switch {
			case unit == 3 && number == 5:
				window, duration = &usage.FiveHour, 5*time.Hour
			case unit == 6 && number == 1:
				window, duration = &usage.Weekly, 7*24*time.Hour
			default:
				continue
			}
			var percent *float64
			if *window != nil || json.Unmarshal(limit.Percentage, &percent) != nil || percent == nil || *percent < 0 || *percent > 100 {
				continue
			}
			w := &Window{UsedPercent: *percent, WindowMinutes: int(duration / time.Minute)}
			var millis int64
			if json.Unmarshal(limit.NextResetTime, &millis) == nil && millis > 0 {
				reset := time.UnixMilli(millis).UTC()
				if reset.After(now) && !reset.After(now.Add(duration+time.Minute)) {
					w.ResetsAt = &reset
				}
			}
			*window = w
		}
	}
	if usage.FiveHour == nil && usage.Weekly == nil {
		return Usage{}, errors.New("z.ai quota response has no supported usage windows")
	}
	return usage, nil
}
