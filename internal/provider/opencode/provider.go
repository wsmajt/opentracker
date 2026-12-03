package opencode

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/fetcher"
	"opentracker/internal/provider"
)

func init() {
	provider.Register("opencode-zen", func(c *config.Config) (provider.Provider, error) {
		return NewProvider(c, "zen")
	})
	provider.Register("opencode-go", func(c *config.Config) (provider.Provider, error) {
		return NewProvider(c, "go")
	})
}

// OpenCodeProvider implements provider.Provider for opencode.ai.
type OpenCodeProvider struct {
	cfg                   *OpenCodeConfig
	fetcher               *fetcher.Fetcher
	plan                  string
	observationCredential string
}

// NewProvider creates a new OpenCode provider for the given plan.
func NewProvider(appCfg *config.Config, plan string) (provider.Provider, error) {
	return newProvider(appCfg, plan, NewCredentialStore())
}

func newProvider(appCfg *config.Config, plan string, store CredentialStore) (provider.Provider, error) {
	return newProviderWithWorkspaceLister(appCfg, plan, store, ListWorkspaceIDsFromCookies)
}

func newProviderWithWorkspaceLister(appCfg *config.Config, plan string, store CredentialStore, listWorkspaces func([]*http.Cookie) ([]string, error)) (provider.Provider, error) {
	p, err := buildProvider(appCfg, plan, store, listWorkspaces, false)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// NewReadOnlyProvider loads saved credentials without migrating or deleting files.
func NewReadOnlyProvider(appCfg *config.Config, plan string) (*OpenCodeProvider, error) {
	return buildProvider(appCfg, plan, NewCredentialStore(), nil, true)
}

func buildProvider(appCfg *config.Config, plan string, store CredentialStore, listWorkspaces func([]*http.Cookie) ([]string, error), readOnly bool) (*OpenCodeProvider, error) {
	raw, ok := appCfg.Providers["opencode"]
	if !ok {
		return nil, fmt.Errorf("opencode not configured")
	}

	cfg, err := ParseConfig(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid opencode config: %w", err)
	}

	var cookies []*http.Cookie
	if cfg.CredentialID != "" {
		if cfg.Workspace == "" {
			return nil, fmt.Errorf("opencode workspace not set; run 'opentracker login opencode'")
		}
		cookies, err = LoadCredential(store, cfg.CredentialID, cfg.Workspace)
		if err != nil {
			return nil, err
		}
		if !readOnly {
			cleanupResidualLegacyCookieFile()
		}
	} else {
		if readOnly {
			return nil, fmt.Errorf("opencode credentials require setup or migration; run 'opentracker login opencode'")
		}
		cookies, err = migrateLegacyCookies(appCfg, cfg, store, listWorkspaces)
		if err != nil {
			return nil, err
		}
	}
	p := &OpenCodeProvider{
		cfg:  cfg,
		plan: plan,
	}
	if readOnly {
		p.fetcher = fetcher.FromCookiesNoRedirect(cookies)
		input := fmt.Sprintf("opentracker/opencode/observation-credential/v1\n%q\n%q", cfg.CredentialID, cfg.Workspace)
		p.observationCredential = fmt.Sprintf("%x", sha256.Sum256([]byte(input)))
	} else {
		p.fetcher = fetcher.FromCookies(cookies)
	}
	return p, nil
}

// ObservationCredential identifies the saved credential and workspace used for a read-only observation.
func (o *OpenCodeProvider) ObservationCredential() string {
	return o.observationCredential
}

// Name returns the provider name.
func (o *OpenCodeProvider) Name() string {
	return "opencode-" + o.plan
}

// Fetch downloads the usage payload from the OpenCode console API.
// The console is a client-side SPA since the site redesign, so the data is
// read from the same JSON API the console itself uses (session cookies plus
// the x-org-id workspace header).
func (o *OpenCodeProvider) Fetch(ctx context.Context) (string, error) {
	return o.fetch(ctx, o.apiURL())
}

func (o *OpenCodeProvider) fetch(ctx context.Context, url string) (string, error) {
	headers := map[string]string{
		"User-Agent": "Mozilla/5.0 (X11; Linux x86_64; rv:150.0) Gecko/20100101 Firefox/150.0",
		"Accept":     "application/json",
		"x-org-id":   o.cfg.Workspace,
	}

	const maxAttempts = 3
	backoff := 500 * time.Millisecond

	statusCode := 0
	var body []byte
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		code, data, err := o.get(ctx, url, headers)
		if err != nil {
			return "", fmt.Errorf("fetch failed: %w", err)
		}
		statusCode, body = code, data

		if statusCode == http.StatusOK || !isRetryableStatus(statusCode) || attempt == maxAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(backoff):
		}
		backoff *= 3
	}

	if statusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", statusCode)
	}

	payload := string(body)
	if !isValidResponse(payload) {
		return "", fmt.Errorf("session expired or no usage data found; run 'opentracker login %s'", o.Name())
	}

	return payload, nil
}

func (o *OpenCodeProvider) get(ctx context.Context, url string, headers map[string]string) (int, []byte, error) {
	resp, err := o.fetcher.Get(ctx, url, headers)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot read body: %w", err)
	}
	return resp.StatusCode, body, nil
}

// apiURL returns the console API endpoint with usage data for the plan.
func (o *OpenCodeProvider) apiURL() string {
	if o.plan == "zen" {
		return "https://opencode.ai/console/api/billing/status"
	}
	return "https://opencode.ai/console/api/go/status"
}

func isRetryableStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func isValidResponse(payload string) bool {
	if len(payload) == 0 {
		return false
	}
	if containsAny(payload, []string{
		`"meters"`,
		`usedMicroCents`,
		`balanceMicroCents`,
		`billingMode`,
		`rollingUsage`,
		`weeklyUsage`,
		`usagePercent`,
	}) {
		return true
	}
	// Legacy server-rendered page markers.
	if containsAny(payload, []string{
		`data-slot="usage-item"`,
	}) {
		return true
	}
	return containsAny(payload, []string{"id:", "wrk_"})
}

func containsAny(s string, substrs []string) bool {
	for _, sub := range substrs {
		if contains(s, sub) {
			return true
		}
	}
	return false
}

func contains(s, substr string) bool {
	return len(s) > 0 && len(substr) > 0 && (s == substr || len(s) > len(substr) && (s[:len(substr)] == substr || s[len(s)-len(substr):] == substr || findSubstr(s, substr)))
}

func findSubstr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// Parse extracts usage data from the fetched payload. The console API returns
// JSON; legacy server-rendered HTML pages are still handled as a fallback.
func (o *OpenCodeProvider) Parse(payload string) (interface{}, error) {
	if strings.HasPrefix(strings.TrimSpace(payload), "{") {
		if o.plan == "zen" {
			return ParseZenBillingJSON(payload)
		}
		return ParseGoStatusJSON(payload)
	}
	return ParseHTML(payload)
}

// ParseObservation returns console data without filling in missing Go meters.
func (o *OpenCodeProvider) ParseObservation(payload string) (interface{}, error) {
	if o.plan == "zen" {
		return ParseZenBillingJSON(payload)
	}
	return parseGoObservation(payload)
}
