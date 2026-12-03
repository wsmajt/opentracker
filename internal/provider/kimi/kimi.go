package kimi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
)

const (
	Name           = "kimi"
	EnvKey         = "OPENTRACKER_KIMI_API_KEY"
	EnvAccessToken = "OPENTRACKER_KIMI_ACCESS_TOKEN"
	EnvRegion      = "OPENTRACKER_KIMI_REGION"
	mainlandRegion = "mainland-cn"
	globalRegion   = "global"
	maxBody        = 1 << 20
)

var ErrNotConfigured = fmt.Errorf("set %s to a Kimi Code access token or %s to a Kimi Code API key", EnvAccessToken, EnvKey)

type kimiProvider struct {
	client *http.Client
	key    string
	keyEnv string
	region string
}

func init() {
	provider.Register(Name, func(_ *config.Config) (provider.Provider, error) {
		keyEnv := EnvAccessToken
		key := strings.TrimSpace(os.Getenv(keyEnv))
		if key == "" {
			keyEnv = EnvKey
			key = strings.TrimSpace(os.Getenv(keyEnv))
		}
		region := strings.TrimSpace(os.Getenv(EnvRegion))
		if region == "" {
			region = mainlandRegion
		}
		return &kimiProvider{key: key, keyEnv: keyEnv, region: region, client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		}}, nil
	})
}

func (*kimiProvider) Name() string { return Name }

func (p *kimiProvider) ObservationCredential() string {
	if p.key == "" || p.endpoint() == "" {
		return ""
	}
	return p.region + "\x00" + p.key
}

func (p *kimiProvider) endpoint() string {
	switch p.region {
	case mainlandRegion:
		return "https://api.kimi.com/coding/v1/usages"
	case globalRegion:
		return "https://api.kimi.ai/coding/v1/usages"
	default:
		return ""
	}
}

func (p *kimiProvider) Fetch(ctx context.Context) (string, error) {
	key := p.key
	if key == "" {
		return "", ErrNotConfigured
	}
	endpoint := p.endpoint()
	if endpoint == "" {
		return "", fmt.Errorf("%s must be mainland-cn or global", EnvRegion)
	}
	for _, c := range key {
		if c <= ' ' || c >= 127 {
			return "", fmt.Errorf("%s contains invalid characters", p.keyEnv)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", errors.New("could not create Kimi Code usage request")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", requestError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", provider.WithFailure(provider.FailureAuth, fmt.Errorf("usage request to Kimi Code was rejected (HTTP %d); check %s and %s", resp.StatusCode, p.keyEnv, EnvRegion))
	case http.StatusTooManyRequests:
		return "", provider.WithFailure(provider.FailureRateLimit, errors.New("usage request to Kimi Code hit a rate limit (HTTP 429); retry later"))
	default:
		return "", fmt.Errorf("usage request to Kimi Code failed (HTTP %d)", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return "", requestError(err)
	}
	if len(body) > maxBody {
		return "", errors.New("usage response from Kimi Code exceeds the size limit")
	}
	return string(body), nil
}

func requestError(err error) error {
	var timeout interface{ Timeout() bool }
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("usage request to Kimi Code canceled: %w", context.Canceled)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return fmt.Errorf("usage request to Kimi Code timed out: %w", context.DeadlineExceeded)
	default:
		return provider.WithFailure(provider.FailureNetwork, errors.New("could not fetch Kimi Code usage"))
	}
}
