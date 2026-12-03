package cursor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
)

const (
	Name          = "cursor"
	usageURL      = "https://cursor.com/api/usage-summary"
	maxUsageBytes = 1 << 20
)

var ErrNotConfigured = errors.New("cursor-agent auth file is missing; sign in with 'cursor-agent login'")

type cursorProvider struct{}

func init() {
	if runtime.GOOS == "linux" {
		provider.Register(Name, func(*config.Config) (provider.Provider, error) { return cursorProvider{}, nil })
	}
}

func (cursorProvider) Name() string { return Name }

func (cursorProvider) Fetch(ctx context.Context) (string, error) {
	return fetchUsage(ctx, loadSession, nil)
}

func fetchUsage(ctx context.Context, session func() (string, error), transport http.RoundTripper) (string, error) {
	cookie, err := session()
	if err != nil {
		return "", err
	}
	if transport == nil {
		transport = &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	}
	client := &http.Client{
		Transport:     transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, usageURL, nil)
	if err != nil {
		return "", errors.New("cannot build Cursor usage request")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", cookie)
	resp, err := client.Do(req)
	if err != nil {
		return "", usageNetworkError(err, "usage request failed for Cursor")
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", provider.WithFailure(provider.FailureAuth, errors.New("session rejected by Cursor; sign in with 'cursor-agent login'"))
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", provider.WithFailure(provider.FailureRateLimit, errors.New("usage request was rate limited by Cursor"))
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return "", errors.New("usage request to Cursor returned a redirect")
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("usage request to Cursor returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUsageBytes+1))
	if err != nil {
		return "", usageNetworkError(err, "cannot read Cursor usage response")
	}
	if len(body) > maxUsageBytes {
		return "", errors.New("cannot read Cursor usage response within size limit")
	}
	return string(body), nil
}

func usageNetworkError(err error, message string) error {
	var networkErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkErr) && networkErr.Timeout()) {
		message = "usage request to Cursor timed out"
	}
	return provider.WithFailure(provider.FailureNetwork, errors.New(message))
}
