package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
	"opentracker/internal/provider/cliproxyapi"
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

func init() {
	subscriptionsCmd.AddCommand(subscriptionsCodexCmd)
	rootCmd.AddCommand(subscriptionsCmd)
}
