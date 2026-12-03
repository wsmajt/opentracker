package copilot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"opentracker/internal/provider"
)

const fakeToken = "github_pat_fixture"

func TestRegistryUsesSentinelOnlyForMissingToken(t *testing.T) {
	t.Setenv(TokenEnv, "")
	if _, err := provider.Get(Name, nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing token returned %v", err)
	}
	t.Setenv(TokenEnv, fakeToken+"\n")
	if _, err := provider.Get(Name, nil); err == nil || errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), fakeToken) {
		t.Fatal("malformed token must return a distinct, redacted error")
	}
	t.Setenv(TokenEnv, fakeToken)
	if got, err := provider.Get(Name, nil); err != nil || got.Name() != Name {
		t.Fatalf("configured token returned %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func fixture(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("testdata/month.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func fixtureProvider(transport roundTripFunc) *copilotProvider {
	return &copilotProvider{token: fakeToken, transport: transport, now: func() time.Time {
		return time.Date(2026, 11, 30, 23, 30, 0, 0, time.FixedZone("west", -3600))
	}}
}

func TestFetchUsesAuthenticatedLoginAndUTCMonth(t *testing.T) {
	var calls int
	body := fixture(t)
	p := fixtureProvider(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.URL.Scheme != "https" || req.URL.Host != "api.github.com" ||
			req.Header.Get("Authorization") != "Bearer "+fakeToken || req.Header.Get("Accept") != "application/vnd.github+json" ||
			req.Header.Get("X-GitHub-Api-Version") != "2026-03-10" {
			t.Fatal("unexpected GitHub request")
		}
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 10*time.Second {
			t.Fatal("missing request deadline")
		}
		switch calls {
		case 1:
			if req.URL.RequestURI() != "/user" {
				t.Fatal(req.URL.RequestURI())
			}
			return response(http.StatusOK, `{"login":"example-user"}`), nil
		case 2:
			if req.URL.RequestURI() != "/users/example-user/settings/billing/ai_credit/usage?year=2026&month=12" {
				t.Fatal(req.URL.RequestURI())
			}
			return response(http.StatusOK, body), nil
		default:
			t.Fatal("unexpected extra request")
			return nil, nil
		}
	})
	if got, err := p.Fetch(context.Background()); err != nil || got != body || calls != 2 {
		t.Fatalf("Fetch made %d calls and returned %v", calls, err)
	}
}

func TestParseKeepsCopilotQuantitiesAndUnitsSeparate(t *testing.T) {
	p := &copilotProvider{}
	got, err := p.Parse(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"timePeriod":{"year":2026,"month":12},"usageItems":[{"product":"Copilot","sku":"fixture-a","model":"fixture-model","unitType":"fixture-unit-a","grossQuantity":12.125,"discountQuantity":2.125,"netQuantity":10},{"product":"copilot","sku":"fixture-b","model":"fixture-model","unitType":"fixture-unit-b","grossQuantity":5,"discountQuantity":0,"netQuantity":5}]}`
	if string(encoded) != want {
		t.Fatalf("got %s, want %s", encoded, want)
	}
}

func TestParseDistinguishesEmptyReportFromInvalidReport(t *testing.T) {
	const start = `{"timePeriod":{"year":2026,"month":12},"user":"example-user",`
	p := &copilotProvider{}
	got, err := p.Parse(start + `"usageItems":[]}`)
	if err != nil || got.(Usage).UsageItems == nil || len(got.(Usage).UsageItems) != 0 {
		t.Fatalf("got %#v, %v", got, err)
	}
	for _, body := range []string{
		start + `"usageItems":null}`,
		start + `"usageItems":[null]}`,
		start + `"usageItems":[{"product":"Copilot","sku":"sku","model":"model","unitType":"u","grossQuantity":"1","discountQuantity":0,"netQuantity":1}]}`,
		start + `"usageItems":[{"product":"Copilot","sku":"sku","model":"model","unitType":"u","grossQuantity":1,"netQuantity":1}]}`,
		strings.Replace(fixture(t), `"month": 12`, `"month": 12, "day": 1`, 1),
		strings.Replace(fixture(t), `"month": 12`, `"month": 12, "day": null`, 1),
	} {
		if _, err := p.Parse(body); !errors.Is(err, errReport) {
			t.Errorf("unexpected result %v for %s", err, body)
		}
	}
}

func TestFetchRejectsUnsafeLoginOrMismatchedReport(t *testing.T) {
	body := fixture(t)
	for _, tc := range []struct {
		name, account, report string
		wantCalls             int
	}{
		{"unsafe login", `{"login":"x%2F.."}`, body, 1},
		{"wrong account", `{"login":"someone-else"}`, body, 2},
		{"wrong month", `{"login":"example-user"}`, strings.Replace(body, `"month": 12`, `"month": 11`, 1), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			p := fixtureProvider(func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return response(http.StatusOK, tc.account), nil
				}
				return response(http.StatusOK, tc.report), nil
			})
			if _, err := p.Fetch(context.Background()); err == nil || calls != tc.wantCalls {
				t.Fatalf("Fetch made %d calls and returned %v", calls, err)
			}
		})
	}
}

func TestFetchRejectsAnIncompletePaginatedReport(t *testing.T) {
	const emptyReport = `{"timePeriod":{"year":2026,"month":12},"user":"example-user","usageItems":[]}`
	var calls int
	p := fixtureProvider(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path == "/user" {
			return response(http.StatusOK, `{"login":"example-user"}`), nil
		}
		r := response(http.StatusOK, emptyReport)
		r.Header.Set("Link", `<https://api.github.com/next>; rel="next"`)
		return r, nil
	})
	if got, err := p.Fetch(context.Background()); got != "" || err == nil || !strings.Contains(err.Error(), "incomplete") || calls != 2 {
		t.Fatalf("expected an incomplete report error after two requests, got %q, %v and %d requests", got, err, calls)
	}
}

func TestFetchBoundsResponsesAndRedactsErrors(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		transport  roundTripFunc
	}{
		{"redirect", "HTTP 302", func(*http.Request) (*http.Response, error) {
			r := response(http.StatusFound, fakeToken)
			r.Header.Set("Location", "https://example.invalid/"+fakeToken)
			return r, nil
		}},
		{"oversized", "too large", func(*http.Request) (*http.Response, error) {
			return response(http.StatusOK, strings.Repeat(" ", maxResponseBytes+1)), nil
		}},
		{"forbidden", "HTTP 403", func(*http.Request) (*http.Response, error) {
			return response(http.StatusForbidden, fakeToken), nil
		}},
		{"transport", "request failed", func(*http.Request) (*http.Response, error) { return nil, errors.New(fakeToken) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			p := fixtureProvider(func(req *http.Request) (*http.Response, error) {
				calls++
				return tc.transport(req)
			})
			if got, err := p.Fetch(context.Background()); got != "" || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), fakeToken) || calls != 1 {
				t.Fatalf("unexpected Fetch result for %s", tc.name)
			}
		})
	}
}
