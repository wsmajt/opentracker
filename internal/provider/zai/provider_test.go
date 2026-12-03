package zai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type quotaTimeoutError struct{ error }

func (quotaTimeoutError) Timeout() bool   { return true }
func (quotaTimeoutError) Temporary() bool { return true }

type quotaReadError struct{ err error }

func (r quotaReadError) Read(p []byte) (int, error) { return copy(p, "private body"), r.err }

func TestFetchSanitizesTimeoutAndOtherNetworkErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		read bool
		err  error
		want string
	}{
		{"transport timeout", false, quotaTimeoutError{errors.New("private key")}, "timed out; check your connection and retry"},
		{"read deadline", true, fmt.Errorf("private key: %w", context.DeadlineExceeded), "timed out; check your connection and retry"},
		{"transport failure", false, errors.New("private key"), "z.ai quota request failed"},
		{"read failure", true, errors.New("private key"), "cannot read z.ai quota response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &quotaProvider{key: "secret-key", transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				if tc.read {
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(quotaReadError{tc.err})}, nil
				}
				return nil, tc.err
			})}
			body, err := p.Fetch(t.Context())
			if body != "" || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), p.key) {
				t.Fatalf("body = %q, error = %v", body, err)
			}
		})
	}
}

func TestParsePersonalGlobalLimits(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	reset := now.Add(5*time.Hour + time.Minute)
	body := fmt.Sprintf(`{"code":200,"success":true,"data":{"level":"lite","limits":[
		{"type":"CREDIT_LIMIT","unit":3,"number":5,"usage":2000,"currentValue":100,"remaining":1900,"percentage":5,"nextResetTime":%d},
		{"type":"CREDIT_LIMIT","unit":6,"number":1,"usage":10000,"currentValue":1000,"remaining":9000,"percentage":10,"nextResetTime":%d},
		{"type":"TOKENS_LIMIT","unit":3,"number":5,"percentage":77},
		{"type":"MCP_LIMIT","unit":"unused","percentage":"unused"}]}}`, reset.UnixMilli(), now.UnixMilli())
	usage, err := parseUsage(body, now)
	if err != nil || usage.Plan != "lite" || usage.FiveHour == nil || usage.Weekly == nil {
		t.Fatalf("usage = %+v, error = %v", usage, err)
	}
	if got := usage.FiveHour; got.UsedPercent != 5 || got.WindowMinutes != 300 || got.ResetsAt == nil || !got.ResetsAt.Equal(reset) {
		t.Fatalf("five-hour window = %+v", got)
	}
	if got := usage.Weekly; got.UsedPercent != 10 || got.WindowMinutes != 10080 || got.ResetsAt != nil {
		t.Fatalf("weekly window = %+v", got)
	}
}

func TestParseDoesNotInferMissingLimitsOrResetTimes(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	for _, reset := range []string{"0", "null", `"unknown"`, fmt.Sprint(now.Add(5*time.Hour + time.Minute + time.Millisecond).UnixMilli())} {
		body := fmt.Sprintf(`{"code":200,"success":true,"data":{"limits":[
			{"type":"TOKENS_LIMIT","unit":3,"number":5,"percentage":0,"nextResetTime":%s},
			{"type":"CREDIT_LIMIT","unit":6,"number":1,"usage":100,"currentValue":50},
			{"type":"CREDIT_LIMIT","unit":6,"number":0,"percentage":12},
			{"type":"MCP_LIMIT","unit":6,"number":1,"percentage":99}]}}`, reset)
		usage, err := parseUsage(body, now)
		if err != nil || usage.Plan != "" || usage.FiveHour == nil || usage.FiveHour.UsedPercent != 0 || usage.FiveHour.ResetsAt != nil || usage.Weekly != nil {
			t.Fatalf("reset %s: usage = %+v, error = %v", reset, usage, err)
		}
	}
}

func TestParseRejectsInvalidEnvelopesOrMissingUsage(t *testing.T) {
	for _, body := range []string{
		`{"code":1001,"success":false,"msg":"private details"}`,
		`{"code":1001,"success":true}`,
		`{"code":200,"success":false}`,
		`{"code":200,"data":{}}`,
		`{"data":{"limits":[{"type":"CREDIT_LIMIT","unit":3,"number":5,"percentage":5}]}}`,
		`{"code":200,"success":true,"data":{"limits":[{"type":"CREDIT_LIMIT","unit":3,"number":5,"percentage":null}]}}`,
		`not JSON`,
	} {
		if _, err := parseUsage(body, time.Now()); err == nil || strings.Contains(err.Error(), "private details") {
			t.Fatalf("body %q: error = %v", body, err)
		}
	}
}

func TestParseOnlyReportsRecognizedPlanLabels(t *testing.T) {
	for _, tc := range []struct{ level, want string }{
		{" LiTe ", "lite"},
		{"PRO", "pro"},
		{"Max", "max"},
		{"<b>Pro</b>", ""},
		{"unexpected-token-like-value", ""},
	} {
		body := fmt.Sprintf(`{"code":200,"success":true,"data":{"level":%q,"limits":[{"type":"CREDIT_LIMIT","unit":3,"number":5,"percentage":5}]}}`, tc.level)
		usage, err := parseUsage(body, time.Now())
		if err != nil || usage.Plan != tc.want || usage.FiveHour == nil {
			t.Fatalf("level %q: usage = %+v, error = %v", tc.level, usage, err)
		}
	}
}

func TestSaveKeyVerifiesQuotaAndLeavesPreviousKeyOnFailure(t *testing.T) {
	keyring.MockInit()
	store := NewCredentialStore()
	if err := store.Put(credentialID, "previous-key"); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvKey, " env-key ")
	if key, err := resolveKey(store); key != "env-key" || err != nil {
		t.Fatalf("environment key did not take precedence: %v", err)
	}
	t.Setenv(EnvKey, "")
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{302, "private details", "previous-key"},
		{200, `{"code":1001,"success":false,"msg":"private details"}`, "previous-key"},
		{200, `{"code":200,"success":true,"data":{"limits":[{"type":"CREDIT_LIMIT","unit":3,"number":5,"percentage":5}]}}`, "new-key"},
	} {
		calls := 0
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != http.MethodGet || req.URL.String() != quotaURL || req.Header.Get("Authorization") != "Bearer new-key" {
				t.Fatal("z.ai request has the wrong endpoint, method or credentials")
			}
			return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://example.test/"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})
		err := saveKey(t.Context(), " new-key ", store, transport)
		if calls != 1 || (err == nil) != (tc.want == "new-key") || (err != nil && strings.Contains(err.Error(), "private details")) {
			t.Fatalf("status %d: calls = %d, error = %v", tc.status, calls, err)
		}
		if key, err := resolveKey(store); key != tc.want || err != nil {
			t.Fatalf("status %d: keyring value was not the expected key: %v", tc.status, err)
		}
	}
}

func TestResolveKeyDistinguishesMissingKeyAndKeyringFailure(t *testing.T) {
	t.Setenv(EnvKey, "")
	keyring.MockInit()
	if _, err := resolveKey(NewCredentialStore()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing key error = %v", err)
	}
	keyring.MockInitWithError(errors.New("private details"))
	t.Cleanup(keyring.MockInit)
	if _, err := resolveKey(NewCredentialStore()); err == nil || errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "private details") {
		t.Fatalf("keyring error = %v", err)
	}
}
