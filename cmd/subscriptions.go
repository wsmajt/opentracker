package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"opentracker/internal/config"
	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/provider/opencode"
)

var subscriptionsCmd = &cobra.Command{
	Use:   "subscriptions",
	Short: "Show subscription dates",
}

var subscriptionsCodexCmd = &cobra.Command{
	Use:   "codex",
	Short: "Show Codex subscription dates from CLIProxyAPI",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		rows, warning, err := cliproxyapi.FetchCodexSubscriptions(cmd.Context())
		if err != nil {
			return err
		}
		if warning != "" {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Warning: some Codex subscription data is unavailable.", warning)
		}
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		return encoder.Encode(rows)
	},
}

type subscriptionRow struct {
	Provider    string `json:"provider"`
	Plan        string `json:"plan,omitempty"`
	ActiveUntil string `json:"activeUntil"`
	WillRenew   *bool  `json:"willRenew,omitempty"`
	Source      string `json:"source"`
}

var subscriptionsAllCmd = &cobra.Command{
	Use:   "all",
	Short: "Show subscription dates from configured providers",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.Load()
		if err != nil {
			return errors.New("cannot load OpenTracker configuration. Check that the config file is readable and contains valid JSON")
		}
		var fetchCodex func(context.Context) ([]cliproxyapi.Subscription, string, error)
		if cliproxyapi.ConfiguredWithConfig(cfg) {
			fetchCodex = cliproxyapi.FetchCodexSubscriptions
		}
		var fetchGo func(context.Context) (opencode.GoSubscription, error)
		if _, ok := cfg.Providers["opencode"]; ok {
			fetchGo = func(ctx context.Context) (opencode.GoSubscription, error) {
				p, err := opencode.NewReadOnlyProvider(cfg, "go")
				if err != nil {
					return opencode.GoSubscription{}, errors.New("cannot load OpenCode credentials. Unlock your keyring or run 'opentracker login opencode'")
				}
				return p.FetchGoSubscription(ctx)
			}
		}
		return runSubscriptionsAll(cmd, fetchCodex, fetchGo)
	},
}

func runSubscriptionsAll(cmd *cobra.Command, fetchCodex func(context.Context) ([]cliproxyapi.Subscription, string, error), fetchGo func(context.Context) (opencode.GoSubscription, error)) error {
	if fetchCodex == nil && fetchGo == nil {
		return errors.New("no subscription providers configured. Run 'opentracker login cliproxyapi' or 'opentracker login opencode'")
	}
	rows := make([]subscriptionRow, 0)
	var issues []error
	if fetchCodex != nil {
		codex, warning, err := fetchCodex(cmd.Context())
		for _, row := range codex {
			rows = append(rows, subscriptionRow{"codex", row.Plan, row.ActiveUntil, row.WillRenew, row.Source})
		}
		if err != nil {
			issues = append(issues, errors.New("cannot read Codex subscriptions; check your CLIProxyAPI setup and Codex sign-in, then retry"))
		} else if warning != "" {
			issues = append(issues, fmt.Errorf("some Codex subscription data is unavailable. %s", warning))
		}
	}
	if fetchGo != nil {
		row, err := fetchGo(cmd.Context())
		if err != nil {
			issues = append(issues, err)
		} else {
			rows = append(rows, subscriptionRow{"opencode-go", "go", row.ActiveUntil, row.WillRenew, "live"})
		}
	}
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return errors.Join(errors.Join(issues...), encoder.Encode(rows))
}

func init() {
	subscriptionsCmd.AddCommand(subscriptionsCodexCmd, subscriptionsAllCmd)
	rootCmd.AddCommand(subscriptionsCmd)
}
