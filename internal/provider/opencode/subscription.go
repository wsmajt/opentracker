package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

type GoSubscription struct {
	ActiveUntil string
	WillRenew   *bool
}

func (o *OpenCodeProvider) FetchGoSubscription(ctx context.Context) (GoSubscription, error) {
	if o.plan != "go" {
		return GoSubscription{}, errors.New("subscription status is only available for OpenCode Go")
	}
	status, body, err := o.get(ctx, o.apiURL(), map[string]string{
		"Accept":   "application/json",
		"x-org-id": o.cfg.Workspace,
	})
	if err != nil {
		return GoSubscription{}, errors.New("cannot reach OpenCode Go. Check your connection and retry")
	}
	switch status {
	case http.StatusOK:
		return parseGoSubscription(body)
	case http.StatusUnauthorized, http.StatusForbidden:
		return GoSubscription{}, errors.New("OpenCode rejected the session. Run 'opentracker login opencode' and retry")
	default:
		return GoSubscription{}, fmt.Errorf("OpenCode Go returned HTTP %d. Retry later", status)
	}
}

func parseGoSubscription(body []byte) (GoSubscription, error) {
	var status struct {
		CancelAtPeriodEnd *bool `json:"cancelAtPeriodEnd"`
		Access            struct {
			EndsAt            time.Time `json:"endsAt"`
			CancelAtPeriodEnd *bool     `json:"cancelAtPeriodEnd"`
		} `json:"access"`
	}
	if err := json.Unmarshal(body, &status); err != nil || status.Access.EndsAt.IsZero() {
		return GoSubscription{}, errors.New("OpenCode Go did not report a valid access end. Check your subscription in the OpenCode console")
	}
	row := GoSubscription{ActiveUntil: status.Access.EndsAt.UTC().Format(time.RFC3339Nano)}
	outer, inner := status.CancelAtPeriodEnd, status.Access.CancelAtPeriodEnd
	switch {
	case outer != nil && inner != nil && *outer != *inner:
		// Conflicting cancellation flags do not confirm renewal status.
	case (outer != nil && *outer) || (inner != nil && *inner):
		willRenew := false
		row.WillRenew = &willRenew
	}
	return row, nil
}
