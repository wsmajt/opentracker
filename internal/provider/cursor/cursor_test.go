package cursor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"opentracker/internal/provider"
)

func TestUsageSummary(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"CodexBar Linux agent fixture", `{"billingCycleStart":"2026-09-01T00:00:00Z","billingCycleEnd":"2026-10-01T00:00:00Z","membershipType":"pro","individualUsage":{"plan":{"enabled":true,"used":1500,"limit":5000,"remaining":3500,"totalPercentUsed":30,"autoPercentUsed":10,"apiPercentUsed":20}}}`, `{"experimental":true,"plan":"pro","windows":[{"id":"monthly","usedPercent":30,"resetsAt":"2026-10-01T00:00:00Z"}]}`},
		{"explicit zero takes precedence", `{"individualUsage":{"plan":{"totalPercentUsed":0,"used":15,"limit":30}}}`, `{"experimental":true,"windows":[{"id":"plan","usedPercent":0}]}`},
		{"fractional percent is not a ratio", `{"individualUsage":{"plan":{"totalPercentUsed":0.36}}}`, `{"experimental":true,"windows":[{"id":"plan","usedPercent":0.36}]}`},
		{"same pool ratio retains overage", `{"individualUsage":{"plan":{"used":3,"limit":2}}}`, `{"experimental":true,"windows":[{"id":"plan","usedPercent":150}]}`},
		{"overall allowance is not a plan window", `{"individualUsage":{"overall":{"used":0,"limit":20}}}`, ""},
		{"overall spend is not plan spend", `{"individualUsage":{"overall":{"used":42}}}`, ""},
		{"disabled plan does not report a percentage", `{"individualUsage":{"plan":{"enabled":false,"totalPercentUsed":40,"used":2,"limit":5}}}`, ""},
		{"disabled plan does not report spend", `{"individualUsage":{"plan":{"enabled":false,"used":42}}}`, ""},
		{"missing usage and unrelated pools", `{"membershipType":"pro","individualUsage":{"plan":{"limit":40,"autoPercentUsed":9,"apiPercentUsed":11},"onDemand":{"used":9}},"teamUsage":{"pooled":{"used":5,"limit":10}},"isUnified":true}`, ""},
		{"reset alone does not establish a monthly cycle", `{"billingCycleEnd":"2026-10-01T00:00:00Z","individualUsage":{"plan":{"totalPercentUsed":30}}}`, `{"experimental":true,"windows":[{"id":"plan","usedPercent":30,"resetsAt":"2026-10-01T00:00:00Z"}]}`},
		{"different cadence does not establish a monthly cycle", `{"billingCycleStart":"2026-09-24T00:00:00Z","billingCycleEnd":"2026-10-01T00:00:00Z","individualUsage":{"plan":{"totalPercentUsed":30}}}`, `{"experimental":true,"windows":[{"id":"plan","usedPercent":30,"resetsAt":"2026-10-01T00:00:00Z"}]}`},
		{"exact spend without limit", `{"individualUsage":{"plan":{"used":9007199254740993,"limit":0}}}`, `{"experimental":true,"windows":[],"spendUsd":"90071992547409.93"}`},
		{"zero spend without limit", `{"individualUsage":{"plan":{"used":0}}}`, `{"experimental":true,"windows":[],"spendUsd":"0.00"}`},
		{"no supported data", `{"membershipType":"private-test-value","individualUsage":{"plan":{"limit":40}}}`, ""},
		{"malformed data", `{"membershipType":["private-test-value"]}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := (cursorProvider{}).Parse(tc.body)
			if tc.want == "" {
				if err == nil || strings.Contains(err.Error(), "private-test-value") || result != nil {
					t.Fatalf("result=%v, error=%v", result, err)
				}
				return
			}
			data, marshalErr := json.Marshal(result)
			if err != nil || marshalErr != nil || string(data) != tc.want {
				t.Fatalf("result=%s, error=%v, marshal error=%v; want %s", data, err, marshalErr, tc.want)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

type timeoutReadError struct{}

func (timeoutReadError) Error() string              { return "private-test-value" }
func (timeoutReadError) Timeout() bool              { return true }
func (timeoutReadError) Temporary() bool            { return false }
func (e timeoutReadError) Read([]byte) (int, error) { return 0, e }

func TestUsageTimeoutsAreRedacted(t *testing.T) {
	for _, tc := range []struct {
		name      string
		transport roundTripFunc
	}{
		{"request deadline", func(*http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("private-test-value: %w", context.DeadlineExceeded)
		}},
		{"response read timeout", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(timeoutReadError{})}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := fetchUsage(t.Context(), func() (string, error) { return "fixture", nil }, tc.transport)
			var classified *provider.Failure
			if body != "" || !errors.As(err, &classified) || classified.Kind != provider.FailureNetwork || err.Error() != "usage request to Cursor timed out" {
				t.Fatalf("body=%q, error=%v", body, err)
			}
		})
	}
}

func TestFetchUsesOnlyUsageSummaryAndRedactsFailures(t *testing.T) {
	const cookie = "WorkosCursorSessionToken=test-user%3A%3Aprivate-test-value"
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
		kind   provider.FailureKind
	}{
		{"success", 200, "{}", "", 0},
		{"redirect", 302, "private-test-value", "redirect", 0},
		{"rejected", 401, "private-test-value", "rejected", provider.FailureAuth},
		{"rate limited", 429, "private-test-value", "rate limited", provider.FailureRateLimit},
		{"server error", 500, "private-test-value", "HTTP 500", 0},
		{"oversized", 200, strings.Repeat("x", maxUsageBytes+1), "size limit", 0},
		{"transport error", 0, "", "request failed", provider.FailureNetwork},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			body, err := fetchUsage(t.Context(), func() (string, error) { return cookie, nil }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != "https://cursor.com/api/usage-summary" || req.Method != http.MethodGet || req.Header.Get("Cookie") != cookie || req.Header.Get("Authorization") != "" || req.Header.Get("Accept") != "application/json" {
					t.Fatal("unexpected usage request")
				}
				if tc.status == 0 {
					return nil, errors.New("private-test-value")
				}
				header := make(http.Header)
				header.Set("Location", "https://other.invalid/private-test-value")
				return &http.Response{StatusCode: tc.status, Header: header, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			}))
			if calls != 1 {
				t.Fatalf("sent %d requests", calls)
			}
			if tc.want == "" {
				if body != tc.body || err != nil {
					t.Fatalf("body=%q, error=%v", body, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-test-value") || body != "" {
				t.Fatalf("body=%q, error=%v", body, err)
			}
			var classified *provider.Failure
			if errors.As(err, &classified) != (tc.kind != 0) || classified != nil && classified.Kind != tc.kind {
				t.Fatalf("error=%v, classification=%#v, want %d", err, classified, tc.kind)
			}
		})
	}
}
