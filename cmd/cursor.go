package cmd

import (
	"fmt"
	"os/exec"

	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(newCursorCmd())
}

func newCursorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cursor",
		Short: "Experimental Cursor CLI diagnostics",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Check whether cursor-agent is available on PATH",
		Long: "Check whether cursor-agent is available on PATH without running it. " +
			"This experimental check does not report sign-in status or usage quota.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			message := "cursor-agent is not available on PATH."
			if _, err := exec.LookPath("cursor-agent"); err == nil {
				message = "cursor-agent is available on PATH."
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), message, "Sign-in status was not checked. Cursor usage quota is unavailable.")
			return err
		},
	})
	return cmd
}
