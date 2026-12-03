package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

const emptyBalance = `{"is_available":false,"balance_infos":[]}`

func TestParseBalances(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{emptyBalance, `{"available":false,"balances":[]}`},
		{`{"is_available":false,"balance_infos":[{"currency":"USD","total_balance":"0"}]}`, `{"available":false,"balances":[{"currency":"USD","total":"0"}]}`},
		{`{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"1234567890123456789.0010","granted_balance":"0.00"},{"currency":"CNY","total_balance":"-0.01","topped_up_balance":"0"}]}`, `{"available":true,"balances":[{"currency":"USD","total":"1234567890123456789.0010","granted":"0.00"},{"currency":"CNY","total":"-0.01","toppedUp":"0"}]}`},
	} {
		got, err := (&deepSeekProvider{}).Parse(tc.input)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(got)
		if err != nil || string(body) != tc.want {
			t.Fatalf("output = %s, error = %v; want %s", body, err, tc.want)
		}
	}
}

func TestParseRejectsInvalidBalances(t *testing.T) {
	for _, body := range []string{
		`{"balance_infos":[]}`, `{"is_available":false}`, `{"is_available":false,"balance_infos":null}`,
		`{"is_available":true,"balance_infos":[]}`, emptyBalance + `{}`,
		`{"is_available":true,"balance_infos":[{"currency":"EUR","total_balance":"0"}]}`,
		`{"is_available":true,"balance_infos":[{"currency":"USD"}]}`,
		`{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"0","granted_balance":null}]}`,
	} {
		if _, err := (&deepSeekProvider{}).Parse(body); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	for _, amount := range []string{`"NaN"`, `""`, `"1e3"`, `" 1.0 "`, `"1,000"`, `1.2`, `null`} {
		body := fmt.Sprintf(`{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":%s}]}`, amount)
		if _, err := (&deepSeekProvider{}).Parse(body); err == nil {
			t.Errorf("accepted amount %s", amount)
		}
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type readError struct{ err error }

func (r readError) Read([]byte) (int, error) { return 0, r.err }

type timeoutError struct{ error }

func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return false }

func TestFetchDistinguishesTimeoutsFromReadErrors(t *testing.T) {
	privateErr := errors.New("private diagnostic")
	for _, tc := range []struct {
		name, want string
		read       bool
		err        error
	}{
		{"transport timeout", "DeepSeek balance request timed out", false, timeoutError{privateErr}},
		{"read timeout", "DeepSeek balance request timed out", true, fmt.Errorf("private diagnostic: %w", context.DeadlineExceeded)},
		{"read failure", "cannot read DeepSeek response", true, privateErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &deepSeekProvider{key: "test-key", transport: transportFunc(func(*http.Request) (*http.Response, error) {
				if tc.read {
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(readError{tc.err})}, nil
				}
				return nil, tc.err
			})}
			body, err := p.Fetch(t.Context())
			if body != "" || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("fetch = %q, %v; want error containing %q", body, err, tc.want)
			}
		})
	}
}

func TestBalanceRequestErrorPreservesCallerContext(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	for _, ctx := range []context.Context{canceled, expired} {
		err := balanceRequestError(ctx, timeoutError{errors.New("private diagnostic")}, "request failed")
		if err != ctx.Err() {
			t.Fatalf("error = %v; want %v", err, ctx.Err())
		}
	}
}

func TestFetchGuardsRequestAndResponse(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{200, emptyBalance, ""},
		{200, strings.Repeat("x", maxResponseBytes+1), "too large"},
		{302, "private response", "HTTP 302"},
		{401, "private response", "rejected the API key"},
		{429, "private response", "HTTP 429"},
		{0, "", "request failed"},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.status, tc.want), func(t *testing.T) {
			calls := 0
			p := &deepSeekProvider{key: "private-token", transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != "https://api.deepseek.com/user/balance" || req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer private-token" || req.Header.Get("Accept") != "application/json" {
					t.Fatal("unexpected balance request")
				}
				if tc.status == 0 {
					return nil, errors.New("private-token")
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://redirect.example"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			got, err := p.Fetch(t.Context())
			if calls != 1 {
				t.Fatalf("got %d requests, want one", calls)
			}
			if tc.want == "" {
				if err != nil || got != tc.body {
					t.Fatalf("fetch = %q, %v", got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") || got != "" {
				t.Fatalf("fetch = %q, %v; want error containing %q", got, err, tc.want)
			}
		})
	}
}

func TestSaveKeyVerifiesBalanceBeforeReplacingCredentials(t *testing.T) {
	keyring.MockInit()
	store := NewCredentialStore()
	t.Setenv(EnvKey, "")
	if _, err := resolveKey(store); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing key error = %v", err)
	}
	for i, body := range []string{emptyBalance, `{"error":"private response"}`} {
		transport := transportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if err := saveKey(t.Context(), fmt.Sprintf("key-%d", i), store, transport); (err != nil) != (i == 1) {
			t.Fatalf("save %d: %v", i, err)
		}
		if key, err := resolveKey(store); err != nil || key != "key-0" {
			t.Fatalf("key not retained after save %d: %v", i, err)
		}
	}
	t.Setenv(EnvKey, " rotated-key ")
	if key, err := resolveKey(store); err != nil || key != "rotated-key" {
		t.Fatalf("environment did not override keyring: %v", err)
	}
}
