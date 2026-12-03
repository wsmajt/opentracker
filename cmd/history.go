package cmd

import (
	"encoding/json"
	"time"

	"github.com/spf13/cobra"
	"opentracker/internal/history"
)

var historyCmd = &cobra.Command{
	Use:   "history",
	Short: "Show locally recorded usage history",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		store, err := history.DefaultStore()
		if err != nil {
			return err
		}
		report, err := store.Read(time.Now())
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		return encoder.Encode(report)
	},
}

func init() { rootCmd.AddCommand(historyCmd) }
