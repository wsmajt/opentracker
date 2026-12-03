package cliproxyapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"opentracker/internal/config"
)

const subscriptionsURL = "https://chatgpt.com/backend-api/subscriptions"

type Subscription struct {
	AccountID       string `json:"accountId"`
	Plan            string `json:"plan,omitempty"`
	ActiveUntil     string `json:"activeUntil"`
	ExactDate       bool   `json:"exactDate,omitempty"`
	AccountVerified bool   `json:"accountVerified,omitempty"`
	WillRenew       *bool  `json:"willRenew,omitempty"`
	BillingPeriod   string `json:"billingPeriod,omitempty"`
	Source          string `json:"source"`
}

type subscriptionCredential struct {
	index string
	row   credential
}

type subscriptionIssue uint8

const (
	subscriptionUnavailable subscriptionIssue = 1 << iota
	subscriptionTimeout
	subscriptionRateLimit
	subscriptionAuth
	subscriptionMalformed
	subscriptionMismatch
)

func (issues subscriptionIssue) message() string {
	var messages []string
	for _, entry := range []struct {
		issue   subscriptionIssue
		message string
	}{
		{subscriptionTimeout, "The request timed out. Check that CLIProxyAPI is reachable and retry."},
		{subscriptionRateLimit, "The request was rate limited (HTTP 429). Retry later."},
		{subscriptionAuth, "Authorization failed. Check the CLIProxyAPI management key and Codex sign-in."},
		{subscriptionMalformed, "The subscription response was invalid. Check the CLIProxyAPI version and retry."},
		{subscriptionMismatch, "Account data is missing or does not match. Check the Codex credentials in CLIProxyAPI."},
		{subscriptionUnavailable, "Check the Codex credentials in CLIProxyAPI and retry."},
	} {
		if issues&entry.issue != 0 {
			messages = append(messages, entry.message)
		}
	}
	return strings.Join(messages, " ")
}

func subscriptionStatusIssue(status int) subscriptionIssue {
	switch status {
	case http.StatusTooManyRequests:
		return subscriptionRateLimit
	case http.StatusUnauthorized, http.StatusForbidden:
		return subscriptionAuth
	default:
		return subscriptionUnavailable
	}
}

func FetchCodexSubscriptions(ctx context.Context) ([]Subscription, string, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, "", fmt.Errorf("cannot load CLIProxyAPI configuration; check that the OpenTracker config file is readable and contains valid JSON")
	}
	key, configured, err := ResolveManagementKey(cfg, NewCredentialStore())
	if err != nil {
		return nil, "", err
	}
	if !configured {
		return nil, "", fmt.Errorf("run 'opentracker login cliproxyapi' or set %s", EnvKey)
	}
	return fetchCodexSubscriptions(ctx, key)
}

func fetchCodexSubscriptions(ctx context.Context, key string) ([]Subscription, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	data, err := managementRequest(ctx, key, http.MethodGet, "/v8/management/credentials", nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", fmt.Errorf("cannot list Codex credentials. %s", subscriptionContextIssue(ctx).message())
		}
		var status managementHTTPError
		if errors.As(err, &status) {
			return nil, "", fmt.Errorf("cannot list Codex credentials. %s", subscriptionStatusIssue(int(status)).message())
		}
		return nil, "", fmt.Errorf("cannot list Codex credentials: %w; check that CLIProxyAPI is reachable and retry", err)
	}
	rows, err := parseCredentials(data)
	if err != nil {
		return nil, "", fmt.Errorf("%w; check the CLIProxyAPI version and retry", err)
	}
	groups, issues := subscriptionGroups(rows)
	ids := make([]string, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]Subscription, 0, len(groups))
	for _, id := range ids {
		if row, issue := fetchSubscriptionGroup(ctx, key, id, groups[id]); row.ActiveUntil != "" {
			result = append(result, row)
		} else {
			issues |= issue
		}
	}
	if issues != 0 && ctx.Err() != nil {
		issues |= subscriptionContextIssue(ctx)
	}
	if len(result) == 0 && issues != 0 {
		return nil, "", fmt.Errorf("no Codex subscription data available. %s", issues.message())
	}
	return result, issues.message(), nil
}

func subscriptionContextIssue(ctx context.Context) subscriptionIssue {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return subscriptionTimeout
	}
	return subscriptionUnavailable
}

func subscriptionGroups(rows []credential) (map[string][]subscriptionCredential, subscriptionIssue) {
	indexes := make(map[string]int)
	for _, row := range rows {
		idx, camel := strings.TrimSpace(row.AuthIndex), strings.TrimSpace(row.AuthIndexCamel)
		if idx != "" {
			indexes[idx]++
		}
		if camel != "" && camel != idx {
			indexes[camel]++
		}
	}
	groups := make(map[string][]subscriptionCredential)
	var issues subscriptionIssue
	for _, row := range rows {
		if !credentialCouldBeCodex(row) {
			continue
		}
		id := accountID(row)
		if !safeCodexCredential(row) || id == "" || strings.ContainsFunc(id, func(r rune) bool {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
				return false
			default:
				return true
			}
		}) {
			issues |= subscriptionMismatch
			continue
		}
		idx, valid := safeCredentialIndex(row)
		if !valid || indexes[idx] != 1 {
			idx = ""
		}
		groups[id] = append(groups[id], subscriptionCredential{index: idx, row: row})
	}
	return groups, issues
}

func fetchSubscriptionGroup(ctx context.Context, key, id string, rows []subscriptionCredential) (Subscription, subscriptionIssue) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].index < rows[j].index })
	attempts := 0
	var issues subscriptionIssue
	for _, row := range rows {
		if attempts == 2 || ctx.Err() != nil {
			break
		}
		if row.index != "" {
			attempts++
			result, issue := fetchLiveSubscription(ctx, key, id, row.index)
			if result.ActiveUntil != "" {
				return result, 0
			}
			issues |= issue
			if issue == subscriptionRateLimit {
				break
			}
		}
	}
	var fallback Subscription
	for _, row := range rows {
		candidate, consistent := tokenSubscription(id, row.row)
		if !consistent || (candidate.ActiveUntil != "" && fallback.ActiveUntil != "" && candidate.ActiveUntil != fallback.ActiveUntil) {
			return Subscription{}, issues | subscriptionMismatch
		}
		fallback = mergeTokenSubscriptions(fallback, candidate)
	}
	if fallback.ActiveUntil == "" && issues == 0 {
		issues = subscriptionMismatch
		if ctx.Err() != nil {
			issues = subscriptionContextIssue(ctx)
		}
	}
	return fallback, issues
}

func fetchLiveSubscription(ctx context.Context, key, id, index string) (Subscription, subscriptionIssue) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	payload, err := managementRequest(ctx, key, http.MethodPost, "/v8/management/requests/api-call", apiCallRequest{
		AuthIndex: index,
		Method:    http.MethodGet,
		URL:       subscriptionsURL + "?" + url.Values{"account_id": {id}}.Encode(),
		Header:    map[string]string{"Authorization": "Bearer $TOKEN$", "Accept": "application/json", "Chatgpt-Account-Id": id},
	})
	if err != nil {
		var status managementHTTPError
		if errors.As(err, &status) {
			return Subscription{}, subscriptionStatusIssue(int(status))
		}
		return Subscription{}, subscriptionContextIssue(ctx)
	}
	var envelope apiCallResponse
	if json.Unmarshal(payload, &envelope) != nil || envelope.StatusCode < 100 || envelope.StatusCode > 599 {
		return Subscription{}, subscriptionMalformed
	}
	if envelope.StatusCode < 200 || envelope.StatusCode >= 300 {
		return Subscription{}, subscriptionStatusIssue(envelope.StatusCode)
	}
	body := []byte(envelope.Body)
	var text string
	if json.Unmarshal(body, &text) == nil {
		body = []byte(text)
	}
	var data map[string]any
	if json.Unmarshal(body, &data) != nil {
		return Subscription{}, subscriptionMalformed
	}
	accountVerified := false
	for _, field := range []string{"account_id", "accountId", "chatgpt_account_id", "chatgptAccountId"} {
		if value, exists := data[field]; exists {
			if value != id {
				return Subscription{}, subscriptionMismatch
			}
			accountVerified = true
		}
	}
	var renew *bool
	if value, ok := data["will_renew"].(bool); ok {
		renew = &value
	}
	date, exact := subscriptionDate(data["active_until"])
	if date == "" {
		return Subscription{}, subscriptionMalformed
	}
	return Subscription{
		AccountID: id, ActiveUntil: date, ExactDate: exact, AccountVerified: accountVerified, Source: "live",
		Plan: subscriptionPlan(data["plan_type"]), WillRenew: renew,
		BillingPeriod: subscriptionBillingPeriod(data["billing_period"]),
	}, 0
}

func tokenSubscription(id string, row credential) (Subscription, bool) {
	var result Subscription
	for _, token := range []any{row.IDToken, row.Metadata["id_token"], row.Attributes["id_token"]} {
		claims, ok := decodeCredentialClaims(token)
		if !ok {
			continue
		}
		nested, _ := claims["https://api.openai.com/auth"].(map[string]any)
		for _, projection := range []map[string]any{claims, nested} {
			if projection["chatgpt_account_id"] != id && projection["chatgptAccountId"] != id {
				continue
			}
			date, _ := subscriptionDate(projection["chatgpt_subscription_active_until"])
			if date == "" {
				continue
			}
			if result.ActiveUntil != "" && result.ActiveUntil != date {
				return Subscription{}, false
			}
			plan := subscriptionPlan(projection["plan_type"])
			if legacy := subscriptionPlan(projection["chatgpt_plan_type"]); plan == "" {
				plan = legacy
			} else if legacy != "" && plan != legacy {
				plan = ""
			}
			result = mergeTokenSubscriptions(result, Subscription{AccountID: id, ActiveUntil: date, Source: "token", Plan: plan})
		}
	}
	return result, true
}

func mergeTokenSubscriptions(first, second Subscription) Subscription {
	if first.ActiveUntil == "" {
		return second
	}
	if second.ActiveUntil != "" && first.Plan != second.Plan {
		first.Plan = ""
	}
	return first
}

func subscriptionDate(value any) (string, bool) {
	s, _ := value.(string)
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if date, err := time.Parse(layout, s); err == nil {
			date = date.UTC()
			if date.Year() >= 1 && date.Year() <= 9999 {
				return date.Format(time.RFC3339Nano), layout == time.RFC3339
			}
		}
	}
	return "", false
}

func subscriptionPlan(value any) string {
	s, _ := value.(string)
	switch s {
	case "free", "go", "plus", "pro", "team", "business", "enterprise", "edu":
		return s
	}
	return ""
}

func subscriptionBillingPeriod(value any) string {
	s, _ := value.(string)
	switch s {
	case "monthly", "annual", "yearly", "weekly":
		return s
	}
	return ""
}
