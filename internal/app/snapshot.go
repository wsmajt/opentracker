package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"opentracker/internal/config"
	"opentracker/internal/provider"
	"opentracker/internal/provider/antigravity"
	"opentracker/internal/provider/claude"
	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/provider/codex"
	"opentracker/internal/provider/copilot"
	"opentracker/internal/provider/cursor"
	"opentracker/internal/provider/deepseek"
	"opentracker/internal/provider/kimi"
	"opentracker/internal/provider/opencode"
	"opentracker/internal/provider/openrouter"
	"opentracker/internal/provider/zai"
	"opentracker/internal/snapshot"
)

type snapshotProxyFetch func(context.Context, *config.Config) ([]cliproxyapi.Account, []cliproxyapi.Failure, error)

type snapshotCollector struct {
	cfg             *config.Config
	get             func(string, *config.Config) (provider.Provider, error)
	directStatus    func(string, *config.Config) error
	proxyConfigured bool
	proxyFetch      map[string]snapshotProxyFetch
	now             func() time.Time
	identify        func(string, string) string
}

func CollectSnapshot(ctx context.Context, name string) (snapshot.Report, error) {
	return CollectSnapshotWithIdentity(ctx, name, nil)
}

// CollectSnapshotWithIdentity accepts a function that converts a credential to an opaque source ID.
func CollectSnapshotWithIdentity(ctx context.Context, name string, identify func(providerName, credential string) string) (snapshot.Report, error) {
	names := provider.List()
	if name != "all" && !slices.Contains(names, name) {
		return snapshot.NewReport(), errors.New("unknown provider")
	}
	cfg, err := config.Load()
	if err != nil {
		return snapshot.NewReport(), errors.New("cannot load configuration")
	}
	collector := snapshotCollector{
		cfg:             cfg,
		get:             snapshotProvider,
		directStatus:    snapshotDirectStatus,
		proxyConfigured: cliproxyapi.ConfiguredWithConfig(cfg),
		proxyFetch: map[string]snapshotProxyFetch{
			"all":         cliproxyapi.FetchWithConfig,
			"cliproxyapi": cliproxyapi.FetchWithConfig,
			"codex":       cliproxyapi.FetchCodexWithConfig,
			"claude":      cliproxyapi.FetchClaudeWithConfig,
		},
		now:      time.Now,
		identify: identify,
	}
	return collector.collect(ctx, name, names)
}

func (c snapshotCollector) collect(ctx context.Context, name string, registered []string) (snapshot.Report, error) {
	report := snapshot.NewReport()
	names := []string{name}
	if name == "all" {
		names = slices.Clone(registered)
		slices.Sort(names)
	}
	proxyFetch := c.proxyFetch[name]
	withProxy := c.proxyConfigured && proxyFetch != nil
	for _, direct := range names {
		if name == "all" && direct == antigravity.Name {
			continue
		}
		if direct == "cliproxyapi" {
			if name != "all" && !withProxy {
				addSnapshotError(&report, direct, snapshot.CodeNotConfigured)
			}
			continue
		}
		code, sourceID := c.collectDirect(ctx, &report, direct)
		if code == snapshot.CodeNotConfigured && (name == "all" || withProxy) {
			continue
		}
		if code != "" {
			report.Errors = append(report.Errors, snapshot.Error{Provider: direct, Code: code, SourceID: sourceID})
		}
	}
	if withProxy {
		accounts, failures, err := proxyFetch(ctx, c.cfg)
		at := c.now().UTC()
		for _, account := range accounts {
			if !snapshotProxyProvider(account.AccountProvider) {
				addSnapshotError(&report, "cliproxyapi", snapshot.CodeUnsupported)
				continue
			}
			observedAt := account.ObservedAt
			if observedAt.IsZero() {
				observedAt = snapshotProxyTime(account.Usage, at)
			}
			appendSnapshotObservation(&report, account.AccountProvider, "cliproxyapi", account.Usage, observedAt.UTC(), nil)
		}
		for _, failure := range failures {
			group := failure.Provider
			if !snapshotProxyProvider(group) {
				group = "cliproxyapi"
			}
			addSnapshotError(&report, group, snapshotErrorCode(failure.Err, snapshot.CodeUnavailable))
		}
		if err != nil {
			addSnapshotError(&report, "cliproxyapi", snapshotErrorCode(err, snapshot.CodeUnavailable))
		}
		if name != "all" && len(report.Observations) == 0 && len(report.Errors) == 0 {
			addSnapshotError(&report, name, snapshot.CodeUnavailable)
		}
	}
	slices.SortStableFunc(report.Observations, func(a, b snapshot.Observation) int {
		return strings.Compare(a.Provider, b.Provider)
	})
	slices.SortStableFunc(report.Errors, func(a, b snapshot.Error) int {
		if cmp := strings.Compare(a.Provider, b.Provider); cmp != 0 {
			return cmp
		}
		return strings.Compare(string(a.Code), string(b.Code))
	})
	if len(report.Errors) > 0 {
		return report, errors.New("one or more usage observations failed")
	}
	return report, nil
}

func snapshotProxyProvider(name string) bool { return name == "codex" || name == "claude" }

func snapshotProxyTime(usage any, collectedAt time.Time) time.Time {
	var updatedAt string
	switch u := usage.(type) {
	case codex.UsageSnapshot:
		updatedAt = u.UpdatedAt
	case claude.UsageSnapshot:
		updatedAt = u.UpdatedAt
	}
	if at, err := time.Parse(time.RFC3339Nano, updatedAt); err == nil && !at.IsZero() {
		return at.UTC()
	}
	// Older proxy results without an update time carry the batch collection time.
	return collectedAt
}

func (c snapshotCollector) collectDirect(ctx context.Context, report *snapshot.Report, name string) (snapshot.Code, *string) {
	if err := c.directStatus(name, c.cfg); err != nil {
		return snapshotErrorCode(err, snapshot.CodeUnavailable), nil
	}
	p, err := c.get(name, c.cfg)
	if err != nil {
		return snapshotErrorCode(err, snapshot.CodeUnavailable), nil
	}
	sourceID := c.directSourceID(name, p)
	data, err := p.Fetch(ctx)
	if err != nil {
		code := snapshotErrorCode(err, snapshot.CodeUnavailable)
		if code == snapshot.CodeNotConfigured {
			sourceID = nil
		}
		return code, sourceID
	}
	at := c.now().UTC()
	if measured, ok := p.(interface{ ObservationTime() time.Time }); ok {
		if receipt := measured.ObservationTime(); !receipt.IsZero() {
			at = receipt.UTC()
		}
	}
	if sourceID == nil {
		sourceID = c.directSourceID(name, p)
	}
	parse := p.Parse
	if parser, ok := p.(interface{ ParseObservation(string) (any, error) }); ok {
		parse = parser.ParseObservation
	}
	usage, err := parse(data)
	if err != nil {
		return snapshotErrorCode(err, snapshot.CodeInvalidResponse), sourceID
	}
	appendSnapshotObservation(report, name, "direct", usage, at, sourceID)
	return "", nil
}

func (c snapshotCollector) directSourceID(name string, p provider.Provider) *string {
	if c.identify == nil {
		return nil
	}
	exact, ok := p.(interface{ ObservationCredential() string })
	if !ok {
		return nil
	}
	credential := exact.ObservationCredential()
	if strings.TrimSpace(credential) == "" {
		return nil
	}
	id := c.identify(name, credential)
	if len(id) != 67 || !strings.HasPrefix(id, "v1-") || strings.ContainsFunc(id[3:], func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f')
	}) {
		return nil
	}
	return &id
}

func appendSnapshotObservation(report *snapshot.Report, name, transport string, usage any, at time.Time, sourceID *string) {
	var observation snapshot.Observation
	var err error
	if measured, ok := usage.(opencode.GoUsage); name == "opencode-go" && ok {
		observation, err = snapshot.NormalizeOpenCodeMeasured(measured, at)
	} else {
		observation, err = snapshot.Normalize(name, usage, at)
	}
	if err != nil {
		report.Errors = append(report.Errors, snapshot.Error{Provider: name, Code: snapshotErrorCode(err, snapshot.CodeInvalidResponse), SourceID: sourceID})
		return
	}
	observation.Provider = name
	observation.Transport = transport
	observation.SourceID = sourceID
	report.Observations = append(report.Observations, observation)
}

func addSnapshotError(report *snapshot.Report, name string, code snapshot.Code) {
	report.Errors = append(report.Errors, snapshot.Error{Provider: name, Code: code})
}

func snapshotProvider(name string, cfg *config.Config) (provider.Provider, error) {
	switch name {
	case "opencode-go", "opencode-zen":
		return opencode.NewReadOnlyProvider(cfg, strings.TrimPrefix(name, "opencode-"))
	case "codex":
		return codex.NewObservationProvider(cfg)
	default:
		return provider.Get(name, cfg)
	}
}

func snapshotDirectStatus(name string, cfg *config.Config) error {
	switch name {
	case "opencode-go", "opencode-zen":
		raw, ok := cfg.Providers["opencode"]
		if !ok {
			return snapshot.CodeNotConfigured
		}
		selected, err := opencode.ParseConfig(raw)
		if err != nil {
			return snapshot.CodeInvalidResponse
		}
		if selected.CredentialID == "" || selected.Workspace == "" {
			return snapshot.CodeAuth
		}
	case "codex":
		if !codex.HasConfiguredAuth() {
			dir := strings.TrimSpace(os.Getenv("CODEX_HOME"))
			if dir == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return snapshot.CodeUnavailable
				}
				dir = filepath.Join(home, ".codex")
			}
			if _, err := os.Lstat(filepath.Join(dir, "auth.json")); !errors.Is(err, os.ErrNotExist) {
				return snapshot.CodeAuth
			}
			return snapshot.CodeNotConfigured
		}
	case "claude":
		configured, err := claude.AuthStatus()
		if err != nil {
			return snapshot.CodeAuth
		}
		if !configured {
			return snapshot.CodeNotConfigured
		}
	}
	return nil
}

func snapshotErrorCode(err error, fallback snapshot.Code) snapshot.Code {
	var failure *provider.Failure
	if errors.As(err, &failure) {
		switch failure.Kind {
		case provider.FailureAuth:
			return snapshot.CodeAuth
		case provider.FailureRateLimit:
			return snapshot.CodeRateLimit
		case provider.FailureKeyring:
			return snapshot.CodeKeyring
		case provider.FailureNetwork:
			return snapshot.CodeNetwork
		}
	}
	var code snapshot.Code
	if errors.As(err, &code) {
		switch code {
		case snapshot.CodeUnavailable, snapshot.CodeNotConfigured, snapshot.CodeKeyring, snapshot.CodeAuth,
			snapshot.CodeRateLimit, snapshot.CodeNetwork, snapshot.CodeInvalidResponse, snapshot.CodeUnsupported:
			return code
		}
	}
	if errors.Is(err, antigravity.ErrUnsupported) || errors.Is(err, antigravity.ErrUnsupportedPlatform) {
		return snapshot.CodeUnsupported
	}
	if errors.Is(err, antigravity.ErrUnresolvable) {
		return snapshot.CodeUnavailable
	}
	if errors.Is(err, antigravity.ErrNotConfigured) || errors.Is(err, copilot.ErrNotConfigured) || errors.Is(err, cursor.ErrNotConfigured) || errors.Is(err, deepseek.ErrNotConfigured) ||
		errors.Is(err, kimi.ErrNotConfigured) || errors.Is(err, openrouter.ErrNotConfigured) || errors.Is(err, zai.ErrNotConfigured) {
		return snapshot.CodeNotConfigured
	}
	var status interface{ HTTPStatusCode() int }
	var httpStatus int
	if errors.As(err, &status) {
		httpStatus = status.HTTPStatusCode()
	} else {
		httpStatus, _ = cliproxyapi.ManagementHTTPStatus(err)
	}
	switch httpStatus {
	case http.StatusUnauthorized, http.StatusForbidden:
		return snapshot.CodeAuth
	case http.StatusTooManyRequests:
		return snapshot.CodeRateLimit
	}
	var network net.Error
	if errors.As(err, &network) || errors.Is(err, context.Canceled) {
		return snapshot.CodeNetwork
	}
	return fallback
}
