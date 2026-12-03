package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
)

const (
	Name             = "deepseek"
	balanceURL       = "https://api.deepseek.com/user/balance"
	maxResponseBytes = 64 << 10
)

type Usage struct {
	Available bool      `json:"available"`
	Balances  []Balance `json:"balances"`
}

type Balance struct {
	Currency string  `json:"currency"`
	Total    string  `json:"total"`
	Granted  *string `json:"granted,omitempty"`
	ToppedUp *string `json:"toppedUp,omitempty"`
}

type balanceInfo struct {
	Currency string `json:"currency"`
	Total    amount `json:"total_balance"`
	Granted  amount `json:"granted_balance"`
	ToppedUp amount `json:"topped_up_balance"`
}

var decimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

type amount string

func (a *amount) UnmarshalJSON(raw []byte) error {
	var value string
	if json.Unmarshal(raw, &value) != nil || !decimal.MatchString(value) {
		return errors.New("invalid amount in DeepSeek balance response")
	}
	*a = amount(value)
	return nil
}

func (a amount) optional() *string {
	if a == "" {
		return nil
	}
	value := string(a)
	return &value
}

type deepSeekProvider struct {
	key       string
	transport http.RoundTripper
}

func init() {
	provider.Register(Name, func(_ *config.Config) (provider.Provider, error) {
		key, err := resolveKey(NewCredentialStore())
		if err != nil {
			return nil, err
		}
		return &deepSeekProvider{key: key}, nil
	})
}

func (*deepSeekProvider) Name() string { return Name }

func (p *deepSeekProvider) Fetch(ctx context.Context) (string, error) {
	if p.key == "" {
		return "", errors.New("invalid DeepSeek API key")
	}
	for i := 0; i < len(p.key); i++ {
		if p.key[i] < '!' || p.key[i] > '~' {
			return "", errors.New("invalid DeepSeek API key")
		}
	}
	client := http.Client{
		Transport: p.transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, balanceURL, nil)
	if err != nil {
		return "", errors.New("cannot create DeepSeek request")
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", balanceRequestError(ctx, err, "DeepSeek request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", provider.WithFailure(provider.FailureAuth, errors.New("DeepSeek rejected the API key"))
	case http.StatusTooManyRequests:
		return "", provider.WithFailure(provider.FailureRateLimit, errors.New("DeepSeek rate limit reached (HTTP 429); retry later"))
	default:
		return "", fmt.Errorf("DeepSeek returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return "", balanceRequestError(ctx, err, "cannot read DeepSeek response")
	}
	if len(body) > maxResponseBytes {
		return "", errors.New("DeepSeek response is too large")
	}
	return string(body), nil
}

func balanceRequestError(ctx context.Context, err error, fallback string) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var networkError net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()) {
		return provider.WithFailure(provider.FailureNetwork, errors.New("DeepSeek balance request timed out; check your connection and retry"))
	}
	return provider.WithFailure(provider.FailureNetwork, errors.New(fallback))
}

func (*deepSeekProvider) Parse(body string) (interface{}, error) {
	var response struct {
		Available *bool         `json:"is_available"`
		Balances  []balanceInfo `json:"balance_infos"`
	}
	if err := json.Unmarshal([]byte(body), &response); err != nil || response.Available == nil || response.Balances == nil || (*response.Available && len(response.Balances) == 0) {
		return nil, errors.New("invalid DeepSeek balance response")
	}
	usage := Usage{Available: *response.Available, Balances: make([]Balance, 0, len(response.Balances))}
	for _, row := range response.Balances {
		if row.Currency != "USD" && row.Currency != "CNY" {
			return nil, errors.New("unsupported currency in DeepSeek balance response")
		}
		if row.Total == "" {
			return nil, errors.New("missing total in DeepSeek balance response")
		}
		usage.Balances = append(usage.Balances, Balance{
			Currency: row.Currency,
			Total:    string(row.Total),
			Granted:  row.Granted.optional(),
			ToppedUp: row.ToppedUp.optional(),
		})
	}
	return usage, nil
}
