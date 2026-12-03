package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"github.com/zalando/go-keyring"

	"opentracker/internal/config"
	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/provider/opencode"
	"opentracker/internal/provider/openrouter"
)

type doctorCheck struct {
	Status string `json:"status"`
	Hint   string `json:"hint,omitempty"`
}

type doctorReport struct {
	Executable string      `json:"executable"`
	Source     string      `json:"executableSource"`
	Version    string      `json:"version"`
	Config     doctorCheck `json:"config"`
	Keyring    doctorCheck `json:"keyring"`
	OpenCode   doctorCheck `json:"openCode"`
	Proxy      doctorCheck `json:"cliProxyAPI"`
	Selection  string      `json:"cliProxyAPIConfiguration"`
	Reachable  string      `json:"cliProxyAPIReachable"`
	Auth       string      `json:"cliProxyAPIAuthenticated"`
}

type doctorDeps struct {
	load      func() (*config.Config, error)
	proxyGet  func(string) (string, error)
	codeGet   func(string) (string, error)
	routerGet func(string) (string, error)
	verify    func(context.Context, string) error
	timeout   time.Duration
}

type doctorReadStore struct {
	get func(string) (string, error)
}

func (s doctorReadStore) Get(id string) (string, error) { return s.get(id) }
func (doctorReadStore) Put(string, string) error        { return errors.ErrUnsupported }
func (doctorReadStore) Delete(string) error             { return errors.ErrUnsupported }

func init() {
	rootCmd.AddCommand(newDoctorCmd(doctorDeps{
		load: config.Load, proxyGet: cliproxyapi.NewCredentialStore().Get,
		codeGet: opencode.NewCredentialStore().Get, routerGet: openrouter.NewCredentialStore().Get,
		verify: cliproxyapi.VerifyManagementKey, timeout: 3 * time.Second,
	}))
}

func newDoctorCmd(deps doctorDeps) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the running binary, keyring, and CLIProxyAPI setup",
		Long: "Check the running binary, keyring, and CLIProxyAPI setup without changing them.\n" +
			"The executable is shown by filename and location category, without its full path.\n\n" +
			"The keyring check reads one known OpenTracker entry. It does not validate every provider credential.\n\n" +
			"Exit 0 if all applicable checks pass, including when CLIProxyAPI is not configured.\n" +
			"Exit 1 if a check fails or the report cannot be written.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceErrors = true
			report, failed := runDoctor(cmd.Context(), deps)
			out := cmd.OutOrStdout()
			var err error
			if asJSON {
				encoder := json.NewEncoder(out)
				encoder.SetIndent("", "  ")
				err = encoder.Encode(report)
			} else {
				var text strings.Builder
				fmt.Fprintf(&text, "Executable: %s (%s)\nVersion: %s\n", report.Executable, report.Source, report.Version)
				for _, row := range []struct {
					name  string
					check doctorCheck
				}{{"Config", report.Config}, {"Keyring", report.Keyring}, {"OpenCode", report.OpenCode}, {"CLIProxyAPI", report.Proxy}} {
					fmt.Fprintf(&text, "%s: %s", row.name, row.check.Status)
					if row.check.Hint != "" {
						fmt.Fprintf(&text, ". %s", row.check.Hint)
					}
					text.WriteByte('\n')
				}
				fmt.Fprintf(&text, "CLIProxyAPI configuration: %s\nCLIProxyAPI reachable: %s\nCLIProxyAPI authenticated: %s\n", report.Selection, report.Reachable, report.Auth)
				_, err = fmt.Fprint(out, text.String())
			}
			if err != nil {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Cannot write the doctor report.")
				return errors.New("cannot write the doctor report")
			}
			if failed {
				return errors.New("a doctor check failed")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "write the report as JSON")
	return cmd
}

type doctorLocal struct {
	config, keyring, proxy, code doctorCheck
	selection                    string
	key                          string
	failed                       bool
}

func checkDoctorLocal(deps doctorDeps) doctorLocal {
	state := doctorLocal{config: doctorCheck{Status: "readable"}, proxy: doctorCheck{Status: "not configured", Hint: "If you use CLIProxyAPI, run 'opentracker login cliproxyapi'."}, selection: "not configured"}
	cfg, err := deps.load()
	if err != nil {
		state.config = doctorCheck{"unreadable", "Check that the OpenTracker config file is readable and contains valid JSON."}
		state.proxy = doctorCheck{Status: "unknown"}
		state.selection = "unknown"
		state.failed = true
	} else if cfg == nil || len(cfg.Providers) == 0 {
		state.config = doctorCheck{Status: "no provider entries"}
	}
	var codeID string
	state.code, codeID = checkDoctorOpenCode(cfg)
	if err != nil {
		state.code = doctorCheck{Status: "unknown"}
	}
	switch state.code.Status {
	case "invalid config", "legacy cookie file missing", "cannot check legacy cookie file", "invalid legacy cookie file":
		state.failed = true
	}
	probe := func(get func(string) (string, error), id string, selected bool) (string, error) {
		secret, err := get(id)
		switch {
		case errors.Is(err, keyring.ErrNotFound) || (err == nil && strings.TrimSpace(secret) == ""):
			state.keyring = doctorCheck{Status: "no saved credential found"}
			if selected {
				state.keyring.Hint = "Run login again for the provider with a missing credential."
				state.failed = true
			}
		case err != nil:
			state.keyring = doctorCheck{"unavailable", "Unlock or configure the system keyring and try again."}
			state.failed = true
		default:
			state.keyring = doctorCheck{Status: "readable"}
		}
		return secret, err
	}
	if cliproxyapi.ConfiguredWithConfig(cfg) {
		if strings.TrimSpace(os.Getenv(cliproxyapi.EnvKey)) != "" {
			state.selection = "environment override"
		} else {
			state.selection = "configured"
		}
		key, _, err := cliproxyapi.ResolveManagementKey(cfg, doctorReadStore{get: func(id string) (string, error) {
			return probe(deps.proxyGet, id, true)
		}})
		if err != nil {
			state.proxy = doctorCheck{"configured; key unavailable", "Run 'opentracker login cliproxyapi' or check OPENTRACKER_CLIPROXYAPI_KEY."}
			state.failed = true
		} else {
			state.proxy = doctorCheck{Status: "configured"}
			state.key = key
		}
	}
	if state.keyring.Status == "" && codeID != "" {
		_, _ = probe(deps.codeGet, codeID, true)
	}
	if state.keyring.Status == "" {
		_, _ = probe(deps.routerGet, "openrouter:api-key", false)
	}
	return state
}

func checkDoctorOpenCode(cfg *config.Config) (doctorCheck, string) {
	if cfg == nil {
		return doctorCheck{Status: "not configured"}, ""
	}
	raw, ok := cfg.Providers["opencode"]
	if !ok {
		return doctorCheck{Status: "not configured"}, ""
	}
	const login = "Run 'opentracker login opencode'."
	entry, err := opencode.ParseConfig(raw)
	if err != nil || strings.TrimSpace(entry.Workspace) == "" || (entry.CredentialID != "" && strings.TrimSpace(entry.CredentialID) == "") {
		return doctorCheck{"invalid config", login}, ""
	}
	if entry.CredentialID != "" {
		return doctorCheck{Status: "keyring credential configured"}, entry.CredentialID
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return doctorCheck{"cannot check legacy cookie file", login}, ""
	}
	info, err := os.Lstat(filepath.Join(home, ".config", "opentracker", "opencode-cookies.txt"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return doctorCheck{"legacy cookie file missing", login}, ""
	case err != nil:
		return doctorCheck{"cannot check legacy cookie file", login}, ""
	case !info.Mode().IsRegular() || info.Size() == 0:
		return doctorCheck{"invalid legacy cookie file", login}, ""
	default:
		return doctorCheck{"legacy cookie file present", "Doctor does not verify the cookies or attempt migration."}, ""
	}
}

func doctorExecutableSource(path, home string) string {
	dir := filepath.Dir(path)
	if home != "" && dir == filepath.Join(home, ".local", "bin") {
		return "user-local"
	}
	switch dir {
	case "/bin", "/usr/bin", "/usr/local/bin":
		return "system"
	default:
		return "other"
	}
}

func runDoctor(ctx context.Context, deps doctorDeps) (doctorReport, bool) {
	report := doctorReport{Executable: "unknown", Source: "unknown", Version: version, Selection: "unknown", Reachable: "not checked", Auth: "not checked"}
	if report.Version == "" {
		report.Version = "dev"
	}
	path, exeErr := os.Executable()
	if exeErr == nil {
		report.Executable = filepath.Base(path)
		home, _ := os.UserHomeDir()
		report.Source = doctorExecutableSource(path, home)
	}
	localCtx, cancel := context.WithTimeout(ctx, deps.timeout)
	defer cancel()
	// The system keyring does not accept a context. Limit how long the command waits for it.
	local := make(chan doctorLocal, 1)
	go func() { local <- checkDoctorLocal(deps) }()
	var state doctorLocal
	select {
	case state = <-local:
		cancel()
	case <-localCtx.Done():
		report.Config = doctorCheck{Status: "unknown"}
		report.Keyring = doctorCheck{"check interrupted", "Check that the config file and system keyring are accessible, then retry."}
		report.Proxy = doctorCheck{Status: "unknown"}
		report.OpenCode = doctorCheck{Status: "unknown"}
		return report, true
	}
	report.Config, report.Keyring, report.Proxy = state.config, state.keyring, state.proxy
	report.OpenCode = state.code
	report.Selection = state.selection
	failed := state.failed || exeErr != nil
	if state.key == "" {
		return report, failed
	}
	probeCtx, stop := context.WithTimeout(ctx, deps.timeout)
	defer stop()
	var responded atomic.Bool
	probeCtx = httptrace.WithClientTrace(probeCtx, &httptrace.ClientTrace{GotFirstResponseByte: func() { responded.Store(true) }})
	err := deps.verify(probeCtx, state.key)
	if err == nil {
		report.Proxy.Status = "authenticated"
		report.Reachable, report.Auth = "yes", "yes"
		return report, failed
	}
	if responded.Load() {
		report.Reachable = "yes"
	}
	status, isHTTP := cliproxyapi.ManagementHTTPStatus(err)
	switch {
	case probeCtx.Err() != nil:
		report.Proxy.Status = "interrupted"
		if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
			report.Proxy.Status = "timed out"
		}
		report.Proxy.Hint = "The management request did not finish. Check that CLIProxyAPI is running and try again."
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		report.Proxy.Status = "denied"
		report.Reachable, report.Auth = "yes", "no"
		report.Proxy.Hint = "The management request was denied. Check the management key and server settings."
	case status == http.StatusTooManyRequests:
		report.Reachable = "yes"
		report.Proxy = doctorCheck{"rate limited", "Retry the management request later."}
	case status >= 500 && status < 600:
		report.Reachable = "yes"
		report.Proxy = doctorCheck{"server error", "Check the CLIProxyAPI server logs and retry."}
	case isHTTP:
		report.Reachable = "yes"
		report.Proxy = doctorCheck{"unexpected HTTP status", "Check the CLIProxyAPI URL and server settings."}
	case responded.Load():
		report.Proxy.Status = "invalid reply"
		report.Proxy.Hint = "The server did not return a usable credentials list. Check the CLIProxyAPI URL and version."
	default:
		report.Proxy.Status = "unreachable"
		report.Reachable = "no"
		report.Proxy.Hint = "Cannot contact CLIProxyAPI. Check that it is running and verify OPENTRACKER_CLIPROXYAPI_URL."
	}
	return report, true
}
