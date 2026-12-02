package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUsageKeepsReportedAmountsAndOmitsNullFields(t *testing.T) {
	usage, err := (&openRouterProvider{}).Parse(`{"data":{"usage":1.234567890123456789,"usage_daily":0,"usage_weekly":2,"usage_monthly":3,"limit":null,"limit_reset":"monthly","include_byok_in_limit":false,"byok_usage":200,"label":"ignored"}}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(usage)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"currency":"USD","spendUsd":1.234567890123456789,"dailySpendUsd":0,"weeklySpendUsd":2,"monthlySpendUsd":3,"hasLimit":false,"limitReset":"monthly","includesByok":false}`
	if string(got) != want {
		t.Fatalf("usage = %s; want %s", got, want)
	}
	usage, err = (&openRouterProvider{}).Parse(`{"data":{"limit":0,"limit_remaining":0,"limit_reset":null,"include_byok_in_limit":true}}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err = json.Marshal(usage)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"currency":"USD","hasLimit":true,"limitUsd":0,"remainingUsd":0,"includesByok":true}`; string(got) != want {
		t.Fatalf("usage = %s; want %s", got, want)
	}
}

func TestUsageOmitsUnknownLimitAndCadence(t *testing.T) {
	usage, err := (&openRouterProvider{}).Parse(`{"data":{"usage":0,"limit_reset":"unknown"}}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(usage)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"currency":"USD","spendUsd":0}`; string(got) != want {
		t.Fatalf("usage = %s; want %s", got, want)
	}
}

func TestUsageRejectsAmountsOutsideTheNumericRangeAndKeepsSignedRemaining(t *testing.T) {
	p := &openRouterProvider{}
	for _, data := range []string{`"usage":1e9999`, `"usage_daily":1e-9999`, `"usage_weekly":"12"`, `"limit":1e9999`, `"limit_remaining":-1e9999`} {
		if _, err := p.Parse(`{"data":{` + data + `}}`); err == nil {
			t.Errorf("accepted invalid amount: %s", data)
		}
	}
	result, err := p.Parse(`{"data":{"usage":0e-20,"limit_remaining":-1.25e-2}}`)
	if err != nil {
		t.Fatal(err)
	}
	usage := result.(Usage)
	if usage.SpendUSD.String() != "0e-20" || usage.RemainingUSD.String() != "-1.25e-2" {
		t.Fatal("reported amounts changed")
	}
}

func TestFetchUsesOnlyTheCurrentKeyEndpoint(t *testing.T) {
	calls := 0
	p := &openRouterProvider{key: "test-key", transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://openrouter.ai/api/v1/key" || req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatal("unexpected OpenRouter request")
		}
		resp := testResponse(http.StatusTemporaryRedirect, "test-key")
		resp.Header.Set("Location", "https://openrouter.ai/redirect?secret=test-key")
		return resp, nil
	})}
	if _, err := p.Fetch(context.Background()); err == nil || err.Error() != "OpenRouter returned HTTP 307" || calls != 1 {
		t.Fatalf("calls = %d, error = %v", calls, err)
	}
}

func TestFetchBoundsResponsesAndDoesNotExposeSecretsInErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		resp *http.Response
		err  error
		want string
	}{
		{"unauthorized", testResponse(http.StatusUnauthorized, "test-key"), nil, "rejected"},
		{"rate limited", testResponse(http.StatusTooManyRequests, "test-key"), nil, "429"},
		{"oversized", testResponse(http.StatusOK, strings.Repeat("x", maxResponseBytes+1)), nil, "too large"},
		{"transport failure", nil, errors.New("test-key"), "request failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &openRouterProvider{key: "test-key", transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return tc.resp, tc.err
			})}
			if _, err := p.Fetch(context.Background()); err == nil || strings.Contains(err.Error(), "test-key") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func testResponse(status int, content string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(content))}
}

type fakeStore map[string]string

func (s fakeStore) Put(id, value string) error { s[id] = value; return nil }
func (s fakeStore) Get(id string) (string, error) {
	if key, ok := s[id]; ok {
		return key, nil
	}
	return "", keyring.ErrNotFound
}

func TestLoginVerifiesTheEnteredKeyBeforeReplacingTheSavedKey(t *testing.T) {
	t.Setenv(EnvKey, "environment-key")
	store := fakeStore{credentialID: "previous-key"}
	for _, tc := range []struct {
		status int
		body   string
	}{
		{http.StatusUnauthorized, `{"error":"entered-key"}`},
		{http.StatusOK, `{"data":null}`},
		{http.StatusOK, `{"data":{}}`},
		{http.StatusOK, `{"data":{"limit_reset":"daily","include_byok_in_limit":false}}`},
		{http.StatusOK, `{"data":{"limit":"0"}}`},
		{http.StatusOK, `{"data":{"is_management_key":true}}`},
	} {
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Authorization") != "Bearer entered-key" {
				t.Fatal("login did not use the entered key")
			}
			return testResponse(tc.status, tc.body), nil
		})
		if err := saveKey(context.Background(), "entered-key", store, transport); err == nil || strings.Contains(err.Error(), "entered-key") || store[credentialID] != "previous-key" {
			t.Fatalf("invalid login replaced the key or returned an unsafe error: %v", err)
		}
	}
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return testResponse(http.StatusOK, `{"data":{"usage":0}}`), nil
	})
	if err := saveKey(context.Background(), "entered-key", store, transport); err != nil || store[credentialID] != "entered-key" {
		t.Fatalf("valid login did not replace the saved key: %v", err)
	}
	if key, err := resolveKey(store); err != nil || key != "environment-key" {
		t.Fatal("environment key did not override the saved key")
	}
	t.Setenv(EnvKey, "")
	if key, err := resolveKey(store); err != nil || key != "entered-key" {
		t.Fatal("saved key was not used when the environment override was cleared")
	}
}
