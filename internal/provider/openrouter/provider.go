package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
)

const (
	Name             = "openrouter"
	keyURL           = "https://openrouter.ai/api/v1/key"
	maxResponseBytes = 64 << 10
)

type Usage struct {
	Currency        string       `json:"currency"`
	SpendUSD        *json.Number `json:"spendUsd,omitempty"`
	DailySpendUSD   *json.Number `json:"dailySpendUsd,omitempty"`
	WeeklySpendUSD  *json.Number `json:"weeklySpendUsd,omitempty"`
	MonthlySpendUSD *json.Number `json:"monthlySpendUsd,omitempty"`
	HasLimit        *bool        `json:"hasLimit,omitempty"`
	LimitUSD        *json.Number `json:"limitUsd,omitempty"`
	RemainingUSD    *json.Number `json:"remainingUsd,omitempty"`
	LimitReset      *string      `json:"limitReset,omitempty"`
	IncludesBYOK    *bool        `json:"includesByok,omitempty"`
}

type keyInfo struct {
	SpendUSD        *money          `json:"usage"`
	DailySpendUSD   *money          `json:"usage_daily"`
	WeeklySpendUSD  *money          `json:"usage_weekly"`
	MonthlySpendUSD *money          `json:"usage_monthly"`
	Limit           json.RawMessage `json:"limit"`
	RemainingUSD    *money          `json:"limit_remaining"`
	LimitReset      *string         `json:"limit_reset"`
	IncludesBYOK    *bool           `json:"include_byok_in_limit"`
	Management      bool            `json:"is_management_key"`
	Provisioning    bool            `json:"is_provisioning_key"`
}

type money json.Number

func (m *money) UnmarshalJSON(raw []byte) error {
	var n json.Number
	if raw[0] == '"' || json.Unmarshal(raw, &n) != nil {
		return errors.New("invalid OpenRouter amount")
	}
	value, err := n.Float64()
	mantissa := n.String()
	if i := strings.IndexAny(mantissa, "eE"); i >= 0 {
		mantissa = mantissa[:i]
	}
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) || (value == 0 && strings.ContainsAny(mantissa, "123456789")) {
		return errors.New("OpenRouter amount is outside the supported numeric range")
	}
	*m = money(n)
	return nil
}

type openRouterProvider struct {
	key       string
	transport http.RoundTripper
}

func init() {
	provider.Register(Name, func(_ *config.Config) (provider.Provider, error) {
		key, err := resolveKey(NewCredentialStore())
		if err != nil {
			return nil, err
		}
		return &openRouterProvider{key: key}, nil
	})
}

func (*openRouterProvider) Name() string { return Name }

func (p *openRouterProvider) Fetch(ctx context.Context) (string, error) {
	if p.key == "" || strings.ContainsAny(p.key, " \t\r\n") {
		return "", errors.New("invalid OpenRouter API key")
	}
	client := http.Client{
		Transport: p.transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, keyURL, nil)
	if err != nil {
		return "", errors.New("cannot create OpenRouter request")
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", provider.WithFailure(provider.FailureNetwork, errors.New("OpenRouter request failed"))
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", provider.WithFailure(provider.FailureAuth, errors.New("OpenRouter rejected the API key"))
	case http.StatusTooManyRequests:
		return "", provider.WithFailure(provider.FailureRateLimit, errors.New("OpenRouter rate limit reached (HTTP 429); retry later"))
	default:
		return "", fmt.Errorf("OpenRouter returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return "", provider.WithFailure(provider.FailureNetwork, errors.New("cannot read OpenRouter response"))
	}
	if len(body) > maxResponseBytes {
		return "", errors.New("OpenRouter response is too large")
	}
	return string(body), nil
}

func (*openRouterProvider) Parse(body string) (interface{}, error) {
	var response struct {
		Data *keyInfo `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &response); err != nil || response.Data == nil {
		return nil, errors.New("invalid OpenRouter key response")
	}
	d := response.Data
	if d.Management || d.Provisioning {
		return nil, errors.New("use a regular OpenRouter API key, not a management key")
	}
	if d.SpendUSD == nil && d.DailySpendUSD == nil && d.WeeklySpendUSD == nil && d.MonthlySpendUSD == nil && d.Limit == nil && d.RemainingUSD == nil {
		return nil, errors.New("OpenRouter key response has no spend or limit data")
	}
	var hasLimit *bool
	var limitUSD *money
	if d.Limit != nil {
		if json.Unmarshal(d.Limit, &limitUSD) != nil {
			return nil, errors.New("invalid OpenRouter key limit")
		}
		present := limitUSD != nil
		hasLimit = &present
	}
	var limitReset *string
	if d.LimitReset != nil {
		switch *d.LimitReset {
		case "daily", "weekly", "monthly":
			limitReset = d.LimitReset
		}
	}
	return Usage{
		Currency:        "USD",
		SpendUSD:        (*json.Number)(d.SpendUSD),
		DailySpendUSD:   (*json.Number)(d.DailySpendUSD),
		WeeklySpendUSD:  (*json.Number)(d.WeeklySpendUSD),
		MonthlySpendUSD: (*json.Number)(d.MonthlySpendUSD),
		HasLimit:        hasLimit,
		LimitUSD:        (*json.Number)(limitUSD),
		RemainingUSD:    (*json.Number)(d.RemainingUSD),
		LimitReset:      limitReset,
		IncludesBYOK:    d.IncludesBYOK,
	}, nil
}
