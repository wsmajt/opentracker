package kimi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"opentracker/internal/provider"
)

// CodexBar's KimiContradictoryUsageTests reproduces the quota response from issue #4306.
const quotaFixture = `{
  "limits": [{ "window": { "duration": 300, "timeUnit": "TIME_UNIT_MINUTE" },
  "detail": { "limit": "100", "used": "100", "resetTime": "2026-10-06T13:23:46.915474Z" } }],
  "usages": {
    "limit_5h": { "used_ratio": 0, "reset_time": "2026-10-06T13:23:46Z" },
    "limit_month_total": { "used_ratio": 0.5531, "reset_time": "2026-10-22T14:26:29Z" },
    "limit_month_code": { "used_ratio": 0, "reset_time": "2026-10-22T14:26:29Z" }
  }
}`

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func registeredProvider(t *testing.T, transport transportFunc) *kimiProvider {
	t.Helper()
	p, err := provider.Get(Name, nil)
	if err != nil {
		t.Fatal(err)
	}
	k := p.(*kimiProvider)
	k.client.Transport = transport
	return k
}

func TestFetchAndParseQuotaFixture(t *testing.T) {
	t.Setenv(EnvAccessToken, "")
	t.Setenv(EnvRegion, "")
	t.Setenv(EnvKey, "fixture-key")
	p := registeredProvider(t, func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.String() != "https://api.kimi.com/coding/v1/usages" ||
			req.Header.Get("Authorization") != "Bearer fixture-key" || req.Header.Get("Cookie") != "" {
			t.Fatal("unexpected Kimi Code usage request")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaFixture))}, nil
	})
	body, err := p.Fetch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := p.Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	usage := parsed.(Usage)
	if !usage.Experimental || len(usage.Windows) != 3 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	for i, want := range []struct {
		id    string
		used  float64
		reset string
	}{
		{"5h", 100, "2026-10-06T13:23:46.915474Z"},
		{"month_total", 55.31, "2026-10-22T14:26:29Z"},
		{"month_code", 0, "2026-10-22T14:26:29Z"},
	} {
		got := usage.Windows[i]
		if got.ID != want.id || math.Abs(got.UsedPercent-want.used) > 1e-9 || got.ResetAt == nil || got.ResetAt.Format(time.RFC3339Nano) != want.reset {
			t.Errorf("window %d = %+v, want %+v", i, got, want)
		}
	}
}

func TestParseLegacyWeeklyZeroWithoutReset(t *testing.T) {
	parsed, err := (&kimiProvider{}).Parse(`{"usage":{"limit":"100","remaining":"100","resetTime":"invalid"}}`)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), `{"experimental":true,"windows":[{"id":"7d","used_percent":0}]}`; got != want {
		t.Errorf("output = %s, want %s", got, want)
	}
}

func TestParseRejectsUnusableQuotas(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"usage":{"limit":"100"}}`,
		`{"usage":{"limit":"100","used":"50","remaining":"100"}}`,
		`{"usages":{"limit_7d":{"used_ratio":-1}}}`,
		`{"usages":{"limit_7d":{"used_percent":0}}}`,
		`{"usages":{"unknown":{"used_ratio":0}}}`,
		`{"usage":{"limit":"100","used":"50"},"usages":{"limit_7d":{"used_ratio":0}}}`,
		quotaFixture + `{}`,
	} {
		if _, err := (&kimiProvider{}).Parse(body); !errors.Is(err, errUsage) {
			t.Errorf("Parse(%s) = %v, want unsupported usage", body, err)
		}
	}
}

func TestFetchDistinguishesMissingAndInvalidKeys(t *testing.T) {
	t.Setenv(EnvAccessToken, "")
	t.Setenv(EnvRegion, "")
	transport := func(_ *http.Request) (*http.Response, error) {
		t.Fatal("request sent without a usable key")
		return nil, nil
	}
	t.Setenv(EnvKey, " ")
	p := registeredProvider(t, transport)
	if _, err := p.Fetch(t.Context()); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("error = %v, want not configured", err)
	}
	t.Setenv(EnvKey, "secret\nkey")
	p = registeredProvider(t, transport)
	if _, err := p.Fetch(t.Context()); err == nil || errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "secret") {
		t.Errorf("invalid key error = %v", err)
	}
}

func TestFetchAndObservationUseKeyCapturedAtConstruction(t *testing.T) {
	t.Setenv(EnvAccessToken, "")
	t.Setenv(EnvRegion, "")
	var bearer string
	transport := func(req *http.Request) (*http.Response, error) {
		bearer = req.Header.Get("Authorization")
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaFixture))}, nil
	}
	t.Setenv(EnvKey, " first-key ")
	first := registeredProvider(t, transport)
	t.Setenv(EnvKey, "second-key")
	second := registeredProvider(t, transport)
	for i, tc := range []struct {
		p   *kimiProvider
		key string
	}{{first, "first-key"}, {second, "second-key"}} {
		if _, err := tc.p.Fetch(t.Context()); err != nil {
			t.Fatal(err)
		}
		if tc.p.ObservationCredential() != mainlandRegion+"\x00"+tc.key || bearer != "Bearer "+tc.key {
			t.Errorf("provider %d did not use the key captured at construction", i)
		}
	}
}

func TestAccessTokenPrecedenceAndRegionScope(t *testing.T) {
	t.Setenv(EnvKey, "ignored-key")
	t.Setenv(EnvAccessToken, " fixture-token ")
	var endpoint string
	transport := func(req *http.Request) (*http.Response, error) {
		endpoint = req.URL.String()
		if req.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("request did not use the configured access token")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaFixture))}, nil
	}
	t.Setenv(EnvRegion, "mainland-cn")
	mainland := registeredProvider(t, transport)
	t.Setenv(EnvRegion, "global")
	global := registeredProvider(t, transport)
	for _, tc := range []struct {
		p   *kimiProvider
		url string
	}{
		{mainland, "https://api.kimi.com/coding/v1/usages"},
		{global, "https://api.kimi.ai/coding/v1/usages"},
	} {
		if _, err := tc.p.Fetch(t.Context()); err != nil {
			t.Fatal(err)
		}
		if endpoint != tc.url {
			t.Errorf("endpoint = %q, want %q", endpoint, tc.url)
		}
	}
	if mainland.ObservationCredential() == global.ObservationCredential() {
		t.Error("providers in different regions share the same observation credential")
	}
}

func TestFetchRejectsInvalidRegionAndInvalidPreferredToken(t *testing.T) {
	t.Setenv(EnvKey, "fixture-key")
	t.Setenv(EnvAccessToken, "fixture-token")
	transport := func(_ *http.Request) (*http.Response, error) {
		t.Fatal("request sent with invalid configuration")
		return nil, nil
	}
	t.Setenv(EnvRegion, "https://example.test")
	if _, err := registeredProvider(t, transport).Fetch(t.Context()); err == nil || !strings.Contains(err.Error(), EnvRegion) || strings.Contains(err.Error(), "example.test") {
		t.Errorf("invalid region error = %v", err)
	}
	t.Setenv(EnvRegion, "global")
	t.Setenv(EnvAccessToken, "invalid\ntoken")
	if _, err := registeredProvider(t, transport).Fetch(t.Context()); err == nil || !strings.Contains(err.Error(), EnvAccessToken) || strings.Contains(err.Error(), "invalid\ntoken") {
		t.Errorf("invalid access token error = %v", err)
	}
}

func TestFetchRejectsStatusAndOversizeBody(t *testing.T) {
	t.Setenv(EnvAccessToken, "")
	t.Setenv(EnvRegion, "")
	t.Setenv(EnvKey, "fixture-secret")
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"unauthorized", http.StatusUnauthorized, "fixture-secret", "HTTP 401"},
		{"forbidden", http.StatusForbidden, "fixture-secret", "HTTP 403"},
		{"rate limited", http.StatusTooManyRequests, "fixture-secret", "HTTP 429"},
		{"oversized", http.StatusOK, strings.Repeat("x", maxBody+1), "exceeds the size limit"},
		{"exact limit", http.StatusOK, strings.Repeat("x", maxBody), ""},
		{"redirect", http.StatusFound, "fixture-secret", "HTTP 302"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			p := registeredProvider(t, func(_ *http.Request) (*http.Response, error) {
				requests++
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://example.test/"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			body, err := p.Fetch(t.Context())
			if tc.want == "" {
				if err != nil || len(body) != maxBody {
					t.Fatalf("response length = %d, error = %v", len(body), err)
				}
			} else if err == nil || errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "fixture-secret") || body != "" {
				t.Errorf("unexpected fetch result, error = %v", err)
			}
			if requests != 1 {
				t.Errorf("sent %d requests, want 1", requests)
			}
		})
	}
}

func TestFetchTimesOut(t *testing.T) {
	t.Setenv(EnvAccessToken, "")
	t.Setenv(EnvRegion, "")
	t.Setenv(EnvKey, "fixture-key")
	p := registeredProvider(t, func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	p.client.Timeout = 10 * time.Millisecond
	if _, err := p.Fetch(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want deadline exceeded", err)
	}
}
