package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"opentracker/internal/app"
	"opentracker/internal/history"
	"opentracker/internal/observationid"
	"opentracker/internal/provider/antigravity"
	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/snapshot"
)

var (
	force                bool
	fetchFormat          string
	recordHistory        bool
	includeSource        bool
	includeSubscriptions bool
)

var fetchCmd = &cobra.Command{
	Use:   "fetch [provider]",
	Short: "Fetch usage data from a provider",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if fetchFormat != "legacy" && fetchFormat != "normalized" {
			return fmt.Errorf("format must be legacy or normalized")
		}
		if (recordHistory || includeSource) && fetchFormat != "normalized" {
			return fmt.Errorf("--record-history and --include-source require --format normalized")
		}
		if includeSubscriptions && fetchFormat != "normalized" {
			return fmt.Errorf("--include-subscriptions requires --format normalized")
		}
		if len(args) == 0 {
			if fetchFormat == "normalized" {
				return fmt.Errorf("normalized fetch requires a provider or all")
			}
			printProviderList("fetch")
			return nil
		}
		provider := args[0]
		fetchCtx := cmd.Context()
		if provider == antigravity.Name {
			if recordHistory {
				return errors.New("cannot record Antigravity history: agy usage does not identify the account")
			}
			var stop context.CancelFunc
			fetchCtx, stop = signal.NotifyContext(fetchCtx, os.Interrupt, syscall.SIGTERM)
			defer stop()
		}
		if fetchFormat == "normalized" {
			if includeSubscriptions && provider != "codex" && provider != "cliproxyapi" && provider != "all" {
				return fmt.Errorf("use --include-subscriptions with codex, cliproxyapi, or all")
			}
			ctx, cancel := context.WithTimeout(fetchCtx, 30*time.Second)
			defer cancel()
			cmd.SilenceUsage = true
			report, err := collectFetchReport(ctx, provider, includeSource, recordHistory)
			if includeSubscriptions {
				err = errors.Join(err, addFetchSubscriptions(ctx, &report, cliproxyapi.FetchCodexSubscriptions))
			}
			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetEscapeHTML(false)
			encoder.SetIndent("", "  ")
			if encodeErr := encoder.Encode(report); encodeErr != nil {
				return fmt.Errorf("cannot write usage report")
			}
			return err
		}

		application, err := app.New()
		if err != nil {
			return fmt.Errorf("cannot initialize app: %w", err)
		}

		if provider != antigravity.Name {
			fetchCtx = context.Background()
		}
		ctx, cancel := context.WithTimeout(fetchCtx, 30*time.Second)
		defer cancel()

		return application.Fetch(ctx, provider, force)
	},
}

func addFetchSubscriptions(ctx context.Context, report *snapshot.Report, fetch func(context.Context) ([]cliproxyapi.Subscription, string, error)) error {
	rows, warning, err := fetch(ctx)
	for _, row := range rows {
		report.Subscriptions = append(report.Subscriptions, snapshot.Subscription{
			Provider: "codex", Plan: row.Plan, ActiveUntil: row.ActiveUntil,
			ExactDate: row.ExactDate,
			WillRenew: row.WillRenew, Source: row.Source, BillingPeriod: row.BillingPeriod,
		})
	}
	if err != nil || warning != "" {
		report.Errors = append(report.Errors, snapshot.Error{Provider: "codex", Code: snapshot.CodeUnavailable})
		return errors.New("some Codex subscription data is unavailable; check the CLIProxyAPI configuration and Codex credentials")
	}
	return nil
}

func collectFetchReport(ctx context.Context, provider string, source, record bool) (snapshot.Report, error) {
	if !record && !source {
		return app.CollectSnapshot(ctx, provider)
	}
	ids, identityErr := observationid.Default()
	if identityErr != nil {
		report, fetchErr := app.CollectSnapshot(ctx, provider)
		return report, errors.Join(fetchErr, errors.New("cannot open private local observation identity"))
	}
	report, err := app.CollectSnapshotWithIdentity(ctx, provider, ids.ID)
	if !record {
		return report, err
	}
	store, storeErr := history.DefaultStore()
	if storeErr != nil {
		return report, errors.Join(err, errors.New("cannot open private local observation history"))
	}
	if saveErr := store.Record(report, time.Now()); saveErr != nil {
		err = errors.Join(err, errors.New("cannot write local observation history"))
	}
	return report, err
}

func init() {
	fetchCmd.Flags().BoolVar(&force, "force", false, "skip cache and force fresh fetch")
	fetchCmd.Flags().StringVar(&fetchFormat, "format", "legacy", "output format: legacy or normalized")
	fetchCmd.Flags().BoolVar(&recordHistory, "record-history", false, "save fresh, verified observations to private local history (normalized format only)")
	fetchCmd.Flags().BoolVar(&includeSource, "include-source", false, "include verified local source IDs without recording history (normalized format only)")
	fetchCmd.Flags().BoolVar(&includeSubscriptions, "include-subscriptions", false, "include Codex subscriptions from CLIProxyAPI in normalized codex, cliproxyapi, or all output")
	rootCmd.AddCommand(fetchCmd)
}
