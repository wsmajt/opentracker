package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
)

const (
	usageURL        = "https://chatgpt.com/backend-api/wham/usage"
	resetCreditsURL = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits"
	acceptLanguage  = "en-US,en;q=0.9"
	maxResponseSize = 4 << 20
)

func init() {
	provider.Register("codex", func(c *config.Config) (provider.Provider, error) {
		return NewProvider(c)
	})
}

type CodexProvider struct {
	client               *http.Client
	usageEndpoint        string
	resetCreditsEndpoint string
}

type ObservationProvider struct {
	*CodexProvider
	observation atomic.Pointer[requestObservation]
}

type requestObservation struct {
	credential string
	observedAt time.Time
}

func NewProvider(appCfg *config.Config) (provider.Provider, error) {
	_ = appCfg
	return newCodexProvider(), nil
}

func NewObservationProvider(appCfg *config.Config) (*ObservationProvider, error) {
	_ = appCfg
	return &ObservationProvider{CodexProvider: newCodexProvider()}, nil
}

func newCodexProvider() *CodexProvider {
	return &CodexProvider{
		client:               &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		usageEndpoint:        usageURL,
		resetCreditsEndpoint: resetCreditsURL,
	}
}

func (o *ObservationProvider) Fetch(ctx context.Context) (string, error) {
	var observation requestObservation
	data, err := o.fetch(ctx, &observation)
	if err != nil {
		o.observation.Store(nil)
	} else {
		o.observation.Store(&observation)
	}
	return data, err
}

// ObservationCredential returns secret material for the last completed fetch, or an empty string after failure.
func (o *ObservationProvider) ObservationCredential() string {
	if observation := o.observation.Load(); observation != nil {
		return observation.credential
	}
	return ""
}

func (o *ObservationProvider) ObservationTime() time.Time {
	if observation := o.observation.Load(); observation != nil {
		return observation.observedAt
	}
	return time.Time{}
}

func (o *CodexProvider) Name() string {
	return "codex"
}

func (o *CodexProvider) Fetch(ctx context.Context) (string, error) {
	return o.fetch(ctx, nil)
}

func (o *CodexProvider) fetch(ctx context.Context, observation *requestObservation) (string, error) {
	auth, err := loadAuth()
	if err != nil {
		return "", fmt.Errorf("cannot read Codex auth: %w", err)
	}
	if auth.AccessToken == "" {
		return "", fmt.Errorf("codex auth not configured; run 'opentracker login codex', 'codex login', or set %s", envAccessToken)
	}

	usageEndpoint := o.usageEndpoint
	if usageEndpoint == "" {
		usageEndpoint = usageURL
	}
	body, err := o.get(ctx, usageEndpoint, auth)
	if err != nil {
		return "", err
	}
	if observation != nil {
		observation.observedAt = time.Now()
		observation.credential = fmt.Sprintf("%d:%s%s", len(auth.AccessToken), auth.AccessToken, auth.AccountID)
	}

	var api UsageResponse
	if err := json.Unmarshal(body, &api); err != nil {
		return "", fmt.Errorf("cannot decode Codex usage response: %w", err)
	}

	resetEndpoint := o.resetCreditsEndpoint
	if resetEndpoint == "" {
		resetEndpoint = resetCreditsURL
	}
	detailsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	var details *ResetCredits
	if detailsBody, detailsErr := o.get(detailsCtx, resetEndpoint, auth); detailsErr == nil {
		details = ParseResetCreditsDetails(detailsBody)
	}
	cancel()
	envelope, err := json.Marshal(fetchEnvelope{UsageResponse: api, AccountID: auth.AccountID, ResetCreditsDetails: details})
	if err != nil {
		return "", fmt.Errorf("cannot encode Codex usage envelope: %w", err)
	}
	return string(envelope), nil
}

func (o *CodexProvider) Parse(data string) (interface{}, error) {
	var envelope fetchEnvelope
	if err := json.Unmarshal([]byte(data), &envelope); err != nil {
		return nil, fmt.Errorf("cannot decode Codex usage envelope: %w", err)
	}
	snapshot := mapUsageResponse(envelope.UsageResponse, envelope.AccountEmail, time.Now())
	snapshot.AccountIDInternal = strings.TrimSpace(envelope.AccountID)
	if envelope.ResetCreditsDetails != nil {
		if snapshot.ResetCredits == nil {
			snapshot.ResetCredits = &ResetCredits{}
		}
		if envelope.ResetCreditsDetails.Available != nil {
			snapshot.ResetCredits.Available = envelope.ResetCreditsDetails.Available
		}
		snapshot.ResetCredits.Credits = envelope.ResetCreditsDetails.Credits
	}
	return snapshot, nil
}

func (o *CodexProvider) get(ctx context.Context, url string, auth authSource) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("cannot create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+auth.AccessToken)
	if auth.AccountID != "" {
		req.Header.Set("ChatGPT-Account-Id", auth.AccountID)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", acceptLanguage)
	req.Header.Set("User-Agent", "codex-cli")

	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read response: %w", err)
	}
	if len(body) > maxResponseSize {
		return nil, fmt.Errorf("response exceeds size limit")
	}

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return body, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("codex authentication expired or unauthorized (HTTP %d); run 'opentracker login codex' or 'codex login'", resp.StatusCode)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("codex rate limited the request (HTTP 429); retry later")
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("codex server error (HTTP %d)", resp.StatusCode)
	default:
		return nil, fmt.Errorf("codex request failed (HTTP %d)", resp.StatusCode)
	}
}

func HasConfiguredAuth() bool {
	if strings.TrimSpace(os.Getenv(envAccessToken)) != "" {
		return true
	}
	if _, err := loadCodexAuth(defaultCodexAuthFile()); err == nil {
		return true
	}
	return false
}
