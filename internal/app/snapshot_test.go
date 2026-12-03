package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
	"opentracker/internal/provider/antigravity"
	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/snapshot"
)

func TestSnapshotClassifiesAntigravitySetupErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code snapshot.Code
	}{
		{antigravity.ErrNotConfigured, snapshot.CodeNotConfigured},
		{antigravity.ErrUnsupported, snapshot.CodeUnsupported},
		{antigravity.ErrUnsupportedPlatform, snapshot.CodeUnsupported},
		{antigravity.ErrUnresolvable, snapshot.CodeUnavailable},
	} {
		if got := snapshotErrorCode(fmt.Errorf("fetch failed: %w", tc.err), snapshot.CodeInvalidResponse); got != tc.code {
			t.Errorf("classification of %v = %q, want %q", tc.err, got, tc.code)
		}
	}
}

type snapshotTestProvider struct {
	usage         any
	credential    string
	identityReads int
	fetchErr      error
	parseErr      error
}

func (*snapshotTestProvider) Name() string                            { return "codex" }
func (p *snapshotTestProvider) Fetch(context.Context) (string, error) { return "fresh", p.fetchErr }
func (*snapshotTestProvider) Parse(string) (any, error)               { return nil, snapshot.CodeUnsupported }
func (p *snapshotTestProvider) ParseObservation(raw string) (any, error) {
	if raw != "fresh" {
		return nil, snapshot.CodeInvalidResponse
	}
	return p.usage, p.parseErr
}
func (p *snapshotTestProvider) ObservationCredential() string {
	p.identityReads++
	return p.credential
}

func TestSnapshotKeepsDirectAndProxyObservationsSeparate(t *testing.T) {
	directAt := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	proxyAt := directAt.Add(time.Second)
	usage := map[string]any{"primary": map[string]any{"usedPercent": 12}, "accountEmail": "private@example.invalid"}
	p := &snapshotTestProvider{usage: usage, credential: "private-token"}
	collector := snapshotCollector{
		get:             func(string, *config.Config) (provider.Provider, error) { return p, nil },
		directStatus:    func(string, *config.Config) error { return nil },
		proxyConfigured: true,
		proxyFetch: map[string]snapshotProxyFetch{"codex": func(context.Context, *config.Config) ([]cliproxyapi.Account, []cliproxyapi.Failure, error) {
			return []cliproxyapi.Account{{AccountProvider: "codex", ID: "private-account", Usage: usage, ObservedAt: proxyAt}},
				[]cliproxyapi.Failure{{Provider: "codex", Err: fmt.Errorf("private-message: %w", snapshot.CodeRateLimit)}}, nil
		}},
		now: func() time.Time { return directAt },
	}
	report, err := collector.collect(context.Background(), "codex", nil)
	if err == nil || len(report.Errors) != 1 || report.Errors[0].Code != snapshot.CodeRateLimit || strings.Contains(err.Error(), "private") {
		t.Fatalf("expected a redacted partial failure, got %v and %#v", err, report.Errors)
	}
	if len(report.Observations) != 2 || !report.Observations[0].ObservedAt.Equal(directAt) || !report.Observations[1].ObservedAt.Equal(proxyAt) {
		t.Fatalf("expected separate observations with fetch times, got %#v", report.Observations)
	}
	if report.Observations[0].Transport != "direct" || report.Observations[1].Transport != "cliproxyapi" {
		t.Fatalf("expected the direct and proxy transports, got %#v", report.Observations)
	}
	raw, err := json.Marshal(report)
	if err != nil || strings.Contains(string(raw), "private") || strings.Count(string(raw), `"sourceId":null`) != 3 || p.identityReads != 0 {
		t.Fatalf("expected no credentials or account metadata, got %s (%v)", raw, err)
	}
	id := "v1-" + strings.Repeat("a", 64)
	collector.identify = func(name, credential string) string {
		if name != "codex" || credential != p.credential {
			t.Fatalf("identity did not come from the fetched provider")
		}
		return id
	}
	report, _ = collector.collect(context.Background(), "codex", nil)
	if p.identityReads != 1 || report.Observations[0].SourceID == nil || *report.Observations[0].SourceID != id || report.Observations[1].SourceID != nil {
		t.Fatal("expected only the direct observation to have an identity")
	}
}

func TestSnapshotErrorCarriesExactProviderIdentity(t *testing.T) {
	p := &snapshotTestProvider{credential: "private-token", usage: map[string]any{"primary": map[string]any{"usedPercent": 42}}}
	id := "v1-" + strings.Repeat("b", 64)
	c := snapshotCollector{
		get:          func(string, *config.Config) (provider.Provider, error) { return p, nil },
		directStatus: func(string, *config.Config) error { return nil },
		now:          time.Now,
		identify:     func(string, string) string { return id },
	}
	success, err := c.collect(context.Background(), "codex", nil)
	if err != nil || len(success.Observations) != 1 || success.Observations[0].SourceID == nil || *success.Observations[0].SourceID != id {
		t.Fatalf("expected identified observation, got %#v (%v)", success, err)
	}
	for _, test := range []struct {
		fetchErr error
		parseErr error
		want     snapshot.Code
	}{
		{fetchErr: provider.WithFailure(provider.FailureAuth, fmt.Errorf("private-message")), want: snapshot.CodeAuth},
		{fetchErr: provider.WithFailure(provider.FailureRateLimit, fmt.Errorf("private-message")), want: snapshot.CodeRateLimit},
		{fetchErr: provider.WithFailure(provider.FailureNetwork, fmt.Errorf("private-message")), want: snapshot.CodeNetwork},
		{fetchErr: context.DeadlineExceeded, want: snapshot.CodeNetwork},
		{parseErr: fmt.Errorf("private-message"), want: snapshot.CodeInvalidResponse},
	} {
		p.fetchErr, p.parseErr = test.fetchErr, test.parseErr
		report, err := c.collect(context.Background(), "codex", nil)
		if err == nil || strings.Contains(err.Error(), "private") || len(report.Errors) != 1 || report.Errors[0].Code != test.want || report.Errors[0].SourceID == nil || *report.Errors[0].SourceID != id {
			t.Fatalf("expected %s with the observation ID, got %#v (%v)", test.want, report.Errors, err)
		}
	}
	for _, test := range []struct {
		name     string
		identify func(string, string) string
	}{
		{name: "default"},
		{name: "invalid identity", identify: func(_, credential string) string { return credential }},
	} {
		c.identify = test.identify
		report, err := c.collect(context.Background(), "codex", nil)
		if err == nil || len(report.Errors) != 1 || report.Errors[0].SourceID != nil {
			t.Fatalf("%s: expected null source ID, got %#v (%v)", test.name, report.Errors, err)
		}
	}
	c.identify = func(string, string) string { return id }
	c.get = func(string, *config.Config) (provider.Provider, error) {
		return p, provider.WithFailure(provider.FailureKeyring, fmt.Errorf("private-message"))
	}
	report, err := c.collect(context.Background(), "codex", nil)
	if err == nil || len(report.Errors) != 1 || report.Errors[0].SourceID != nil || report.Errors[0].Code != snapshot.CodeKeyring {
		t.Fatalf("expected no identity for a failed provider lookup, got %#v (%v)", report.Errors, err)
	}
}

func TestSnapshotAllSkipsOnlyUnconfiguredProviders(t *testing.T) {
	p := &snapshotTestProvider{usage: map[string]any{"primary": map[string]any{"usedPercent": 42}}}
	collector := snapshotCollector{
		get: func(name string, _ *config.Config) (provider.Provider, error) {
			if name != "codex" {
				return nil, fmt.Errorf("private factory error")
			}
			return p, nil
		},
		directStatus: func(name string, _ *config.Config) error {
			if name == "claude" {
				return snapshot.CodeNotConfigured
			}
			return nil
		},
		now: time.Now,
	}
	report, err := collector.collect(context.Background(), "all", []string{"zai", "claude", "codex", "cliproxyapi", "copilot"})
	if err == nil || len(report.Errors) != 2 || len(report.Observations) != 1 || report.Observations[0].Provider != "codex" {
		t.Fatalf("unexpected partial report: %#v (%v)", report, err)
	}
	if report.Errors[0].Provider != "copilot" || report.Errors[1].Provider != "zai" || report.Errors[0].Code != snapshot.CodeUnavailable {
		t.Fatalf("unexpected sorted errors: %#v", report.Errors)
	}
	if _, err := collector.collect(context.Background(), "claude", nil); err == nil {
		t.Fatal("an individually requested unconfigured provider must fail")
	}
}
