package copilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
)

const (
	Name             = "copilot"
	TokenEnv         = "OPENTRACKER_COPILOT_TOKEN"
	apiOrigin        = "https://api.github.com"
	maxResponseBytes = 2 << 20
)

type Usage struct {
	TimePeriod Period      `json:"timePeriod"`
	UsageItems []UsageItem `json:"usageItems"`
}

type Period struct {
	Year  int `json:"year"`
	Month int `json:"month"`
}

type UsageItem struct {
	Product          string      `json:"product"`
	SKU              string      `json:"sku"`
	Model            string      `json:"model"`
	UnitType         string      `json:"unitType"`
	GrossQuantity    json.Number `json:"grossQuantity"`
	DiscountQuantity json.Number `json:"discountQuantity"`
	NetQuantity      json.Number `json:"netQuantity"`
}

type copilotProvider struct {
	token     string
	transport http.RoundTripper
	now       func() time.Time
}

var (
	ErrNotConfigured = errors.New("set " + TokenEnv + " to a classic GitHub personal access token")

	loginPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	errReport    = errors.New("invalid GitHub Copilot AI credit report")
)

func init() {
	provider.Register(Name, func(_ *config.Config) (provider.Provider, error) {
		token := os.Getenv(TokenEnv)
		if token == "" {
			return nil, ErrNotConfigured
		}
		if !tokenPattern.MatchString(token) {
			return nil, errors.New("invalid GitHub personal access token in " + TokenEnv)
		}
		return &copilotProvider{token: token, now: time.Now}, nil
	})
}

func (*copilotProvider) Name() string { return Name }

func (p *copilotProvider) Fetch(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := http.Client{
		Transport: p.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	accountBody, err := p.get(ctx, &client, "/user")
	if err != nil {
		return "", err
	}
	var account struct {
		Login string `json:"login"`
	}
	if json.Unmarshal(accountBody, &account) != nil || !loginPattern.MatchString(account.Login) || strings.Contains(account.Login, "--") {
		return "", errors.New("GitHub returned an invalid account login")
	}
	month := p.now().UTC()
	period := Period{Year: month.Year(), Month: int(month.Month())}
	path := "/users/" + account.Login + "/settings/billing/ai_credit/usage?year=" + strconv.Itoa(period.Year) + "&month=" + strconv.Itoa(period.Month)
	body, err := p.get(ctx, &client, path)
	if err != nil {
		return "", err
	}
	usage, user, err := parseReport(body)
	if err != nil {
		return "", err
	}
	if usage.TimePeriod != period || !strings.EqualFold(user, account.Login) {
		return "", errors.New("GitHub Copilot AI credit report does not match the requested account and month")
	}
	return string(body), nil
}

func (p *copilotProvider) get(ctx context.Context, client *http.Client, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiOrigin+path, nil)
	if err != nil {
		return nil, errors.New("cannot create GitHub request")
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	resp, err := client.Do(req)
	if err != nil {
		return nil, requestError(ctx, "GitHub request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, provider.WithFailure(provider.FailureAuth, errors.New("GitHub rejected the personal access token (HTTP 401)"))
	case http.StatusForbidden:
		kind := provider.FailureAuth
		if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" {
			kind = provider.FailureRateLimit
		}
		return nil, provider.WithFailure(kind, errors.New("GitHub denied access or rate limited the request (HTTP 403)"))
	case http.StatusNotFound:
		return nil, errors.New("GitHub could not find the resource or the token cannot access it (HTTP 404)")
	case http.StatusTooManyRequests:
		return nil, provider.WithFailure(provider.FailureRateLimit, errors.New("GitHub rate limit reached (HTTP 429); retry later"))
	default:
		return nil, fmt.Errorf("GitHub returned HTTP %d", resp.StatusCode)
	}
	if resp.Header.Get("Link") != "" {
		return nil, errors.New("GitHub response includes pagination links and may be incomplete")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, requestError(ctx, "cannot read GitHub response")
	}
	if len(body) > maxResponseBytes {
		return nil, errors.New("GitHub response is too large")
	}
	return body, nil
}

func requestError(ctx context.Context, fallback string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return provider.WithFailure(provider.FailureNetwork, errors.New(fallback))
}

func (*copilotProvider) Parse(body string) (interface{}, error) {
	usage, _, err := parseReport([]byte(body))
	if err != nil {
		return nil, err
	}
	return usage, nil
}

func parseReport(body []byte) (Usage, string, error) {
	var report struct {
		TimePeriod struct {
			Period
			Day json.RawMessage `json:"day"`
		} `json:"timePeriod"`
		User       string            `json:"user"`
		UsageItems []json.RawMessage `json:"usageItems"`
	}
	if json.Unmarshal(body, &report) != nil || report.TimePeriod.Year < 1000 || report.TimePeriod.Year > 9999 ||
		report.TimePeriod.Month < 1 || report.TimePeriod.Month > 12 || report.TimePeriod.Day != nil ||
		!loginPattern.MatchString(report.User) || report.UsageItems == nil {
		return Usage{}, "", errReport
	}
	usage := Usage{TimePeriod: report.TimePeriod.Period, UsageItems: make([]UsageItem, 0, len(report.UsageItems))}
	for _, raw := range report.UsageItems {
		var row struct {
			Product          string          `json:"product"`
			SKU              *string         `json:"sku"`
			Model            *string         `json:"model"`
			UnitType         string          `json:"unitType"`
			GrossQuantity    json.RawMessage `json:"grossQuantity"`
			DiscountQuantity json.RawMessage `json:"discountQuantity"`
			NetQuantity      json.RawMessage `json:"netQuantity"`
		}
		if json.Unmarshal(raw, &row) != nil || strings.TrimSpace(row.Product) == "" {
			return Usage{}, "", errReport
		}
		if !strings.EqualFold(row.Product, "copilot") {
			continue
		}
		if row.SKU == nil || row.Model == nil || strings.TrimSpace(row.UnitType) == "" ||
			!isJSONNumber(row.GrossQuantity) || !isJSONNumber(row.DiscountQuantity) || !isJSONNumber(row.NetQuantity) {
			return Usage{}, "", errReport
		}
		usage.UsageItems = append(usage.UsageItems, UsageItem{
			Product: row.Product, SKU: *row.SKU, Model: *row.Model, UnitType: row.UnitType,
			GrossQuantity:    json.Number(row.GrossQuantity),
			DiscountQuantity: json.Number(row.DiscountQuantity),
			NetQuantity:      json.Number(row.NetQuantity),
		})
	}
	return usage, report.User, nil
}

func isJSONNumber(raw json.RawMessage) bool {
	// Unmarshal already checked JSON syntax. Only numbers start with these bytes.
	return len(raw) != 0 && (raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9')
}
