package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"opentracker/internal/app"
	"opentracker/internal/browsercookies"
	"opentracker/internal/cache"
	"opentracker/internal/config"
	"opentracker/internal/provider/antigravity"
	"opentracker/internal/provider/claude"
	"opentracker/internal/provider/cliproxyapi"
	"opentracker/internal/provider/deepseek"
	"opentracker/internal/provider/opencode"
	"opentracker/internal/provider/openrouter"
	"opentracker/internal/provider/zai"
)

var verbose bool

var loginCmd = &cobra.Command{
	Use:   "login [provider]",
	Short: "Open the login page for a provider",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			printProviderList("login")
			return nil
		}
		provider := args[0]

		var url string
		switch provider {
		case antigravity.Name:
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Sign in through Antigravity CLI 1.5.22 or later, then run 'opentracker fetch antigravity'."); err != nil {
				return errors.New("cannot write Antigravity sign-in instructions")
			}
			return nil
		case "codex":
			return loginCodex()
		case "cliproxyapi":
			return loginCLIProxyAPI()
		case "claude":
			return loginClaude()
		case openrouter.Name:
			return loginOpenRouter(cmd.Context(), cmd.ErrOrStderr())
		case deepseek.Name:
			return loginDeepSeek(cmd.Context(), cmd.ErrOrStderr())
		case zai.Name:
			return loginZAI(cmd.Context(), cmd.ErrOrStderr())
		case "opencode":
			url = "https://opencode.ai/console/login"
		default:
			return fmt.Errorf("unknown provider: %s", provider)
		}

		fmt.Printf("Open this URL to log in: %s\n", url)

		switch runtime.GOOS {
		case "linux":
			_ = exec.Command("xdg-open", url).Start()
		case "darwin":
			_ = exec.Command("open", url).Start()
		case "windows":
			_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
		}

		fmt.Println()
		fmt.Println("After logging in, press Enter to automatically import cookies...")
		input := bufio.NewReader(os.Stdin)
		_, _ = input.ReadBytes('\n')

		var logger func(string)
		if verbose {
			logger = func(msg string) {
				fmt.Println(msg)
			}
		}

		cookies, source, err := browsercookies.ImportOpenCode(context.Background(), logger)
		if err != nil {
			return fmt.Errorf("automatic OpenCode browser import failed: %w; sign in to opencode.ai in a supported browser, then retry 'opentracker login opencode'", err)
		}

		// Only an authenticated session that independently identifies its
		// workspace may replace the currently selected account.
		workspaceID, err := loginOpenCodeWithWorkspaceList(cookies, opencode.NewCredentialStore(), opencode.ListWorkspaceIDsFromCookies, input)
		if err != nil {
			return err
		}
		fmt.Printf("Imported %d cookies from %s; workspace saved: %s\n", len(cookies), source, workspaceID)

		return nil
	},
}

func loginOpenRouter(ctx context.Context, prompt io.Writer) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("OpenRouter login requires an interactive terminal; set %s for automation", openrouter.EnvKey)
	}
	if _, err := fmt.Fprint(prompt, "OpenRouter API key: "); err != nil {
		return fmt.Errorf("cannot show OpenRouter key prompt")
	}
	key, err := term.ReadPassword(fd)
	_, _ = fmt.Fprintln(prompt)
	if err != nil {
		return fmt.Errorf("cannot read OpenRouter API key from the terminal")
	}
	defer clear(key)
	if err := openrouter.SaveKey(ctx, string(key), openrouter.NewCredentialStore()); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(prompt, "OpenRouter API key saved in the system keyring.")
	return nil
}

func loginDeepSeek(ctx context.Context, prompt io.Writer) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("DeepSeek login requires an interactive terminal; set %s for automation", deepseek.EnvKey)
	}
	if _, err := fmt.Fprint(prompt, "DeepSeek API key: "); err != nil {
		return fmt.Errorf("cannot show DeepSeek key prompt")
	}
	key, err := term.ReadPassword(fd)
	defer clear(key)
	_, _ = fmt.Fprintln(prompt)
	if err != nil {
		return fmt.Errorf("cannot read DeepSeek API key from the terminal")
	}
	if err := deepseek.SaveKey(ctx, string(key), deepseek.NewCredentialStore()); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(prompt, "DeepSeek API key saved in the system keyring.")
	return nil
}

func loginZAI(ctx context.Context, prompt io.Writer) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("z.ai login requires an interactive terminal; set %s for automation", zai.EnvKey)
	}
	if _, err := fmt.Fprint(prompt, "z.ai Global API key: "); err != nil {
		return fmt.Errorf("cannot show z.ai key prompt")
	}
	key, err := term.ReadPassword(fd)
	defer clear(key)
	_, _ = fmt.Fprintln(prompt)
	if err != nil {
		return fmt.Errorf("cannot read z.ai API key from the terminal")
	}
	if err := zai.SaveKey(ctx, string(key), zai.NewCredentialStore()); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(prompt, "z.ai API key saved in the system keyring.")
	return nil
}

func loginCLIProxyAPI() error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("CLIProxyAPI login requires an interactive terminal; set %s for automation", cliproxyapi.EnvKey)
	}
	return loginCLIProxyAPIWithPrompt(context.Background(), os.Stderr, func() ([]byte, error) {
		return term.ReadPassword(fd)
	}, cliproxyapi.NewCredentialStore())
}

func loginCLIProxyAPIWithPrompt(ctx context.Context, prompt io.Writer, readPassword func() ([]byte, error), store cliproxyapi.CredentialStore) error {
	if _, err := fmt.Fprint(prompt, "CLIProxyAPI management key: "); err != nil {
		return fmt.Errorf("cannot show key prompt")
	}
	secret, err := readPassword()
	_, _ = fmt.Fprintln(prompt)
	if err != nil {
		return fmt.Errorf("cannot read CLIProxyAPI key from terminal")
	}
	if err := cliproxyapi.VerifyManagementKey(ctx, string(secret)); err != nil {
		return fmt.Errorf("cannot verify CLIProxyAPI management key: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("cannot load config")
	}
	if err := cliproxyapi.SaveManagementKey(cfg, string(secret), store); err != nil {
		return fmt.Errorf("cannot save CLIProxyAPI login: %w", err)
	}
	_, _ = fmt.Fprintln(prompt, "CLIProxyAPI login saved in the system keyring.")
	return nil
}

func loginOpenCodeWithWorkspaceList(cookies []*http.Cookie, store opencode.CredentialStore, listWorkspaces func([]*http.Cookie) ([]string, error), choiceReader io.Reader) (string, error) {
	workspaceIDs, err := listWorkspaces(cookies)
	if err != nil {
		return "", fmt.Errorf("cannot verify OpenCode workspaces from the imported console session: %w; sign in to the correct account in your browser and retry; the existing account was not changed", err)
	}
	if len(workspaceIDs) == 0 {
		return "", fmt.Errorf("no OpenCode workspaces were returned for the imported console session; sign in to an account with an available workspace and retry; the existing account was not changed")
	}

	workspaceID := ""
	if len(workspaceIDs) == 1 {
		workspaceID = workspaceIDs[0]
	} else {
		fmt.Println("Choose an OpenCode workspace:")
		for i, id := range workspaceIDs {
			fmt.Printf("  %d) %s\n", i+1, id)
		}
		fmt.Print("Workspace number: ")
		if choiceReader == nil {
			return "", fmt.Errorf("workspace selection input is unavailable; the existing account was not changed")
		}
		choice, readErr := bufio.NewReader(choiceReader).ReadString('\n')
		if readErr != nil {
			return "", fmt.Errorf("workspace selection was not completed; the existing account was not changed: %w", readErr)
		}
		index, parseErr := strconv.Atoi(strings.TrimSpace(choice))
		if parseErr != nil || index < 1 || index > len(workspaceIDs) {
			return "", fmt.Errorf("invalid workspace selection; enter a number from 1 to %d; the existing account was not changed", len(workspaceIDs))
		}
		workspaceID = workspaceIDs[index-1]
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if !validSelectedWorkspaceID(workspaceID) {
		return "", fmt.Errorf("OpenCode returned an invalid workspace ID; sign in to the correct account and retry; the existing account was not changed")
	}
	if err := completeOpenCodeLoginWithStore(cookies, workspaceID, store); err != nil {
		return "", err
	}
	return workspaceID, nil
}

func validSelectedWorkspaceID(id string) bool {
	for _, prefix := range []string{"wrk_", "org_"} {
		if strings.HasPrefix(id, prefix) {
			return len(id) > len(prefix)
		}
	}
	return false
}

func completeOpenCodeLoginWithStore(cookies []*http.Cookie, workspaceID string, store opencode.CredentialStore) error {
	return completeOpenCodeLoginWithStoreAndUpdate(cookies, workspaceID, store, func(cfg *config.Config, name string, raw json.RawMessage) error {
		return cfg.UpdateProvider(name, raw)
	})
}

func completeOpenCodeLoginWithStoreAndUpdate(cookies []*http.Cookie, workspaceID string, store opencode.CredentialStore, updateProvider func(*config.Config, string, json.RawMessage) error) error {
	id, err := opencode.SaveCredential(store, workspaceID, cookies)
	if err != nil {
		return fmt.Errorf("cannot save OpenCode credentials to the system keyring (check that a keyring is available and unlocked): %w", err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("cannot determine home directory: %w", err)
	}
	return config.WithCredentialLock(func() error {
		// Always re-read inside the cross-process lock so a concurrent login's
		// selector is the one whose keyring entry may eventually be retired.
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("cannot load config: %w", err)
		}
		previousWorkspace, previousID := "", ""
		if previousRaw, ok := cfg.Providers["opencode"]; ok {
			var previous struct {
				Workspace    string `json:"workspace"`
				CredentialID string `json:"credentialId"`
			}
			if json.Unmarshal(previousRaw, &previous) == nil {
				previousWorkspace = previous.Workspace
				previousID = previous.CredentialID
			}
		}
		raw, err := json.Marshal(struct {
			Workspace    string `json:"workspace"`
			CredentialID string `json:"credentialId"`
		}{Workspace: workspaceID, CredentialID: id})
		if err != nil {
			return err
		}

		updateErr := updateProvider(cfg, "opencode", raw)
		active, loadErr := config.Load()
		verified := false
		if loadErr == nil {
			var selected struct {
				Workspace    string `json:"workspace"`
				CredentialID string `json:"credentialId"`
			}
			if activeRaw, ok := active.Providers["opencode"]; ok && json.Unmarshal(activeRaw, &selected) == nil && selected.Workspace == workspaceID && selected.CredentialID == id {
				if _, credentialErr := opencode.LoadCredential(store, id, workspaceID); credentialErr == nil {
					verified = true
				}
			}
		}
		if !verified {
			if updateErr != nil {
				return fmt.Errorf("cannot save OpenCode credential selector: %w", updateErr)
			}
			if loadErr != nil {
				return fmt.Errorf("cannot verify saved OpenCode credential selector: %w", loadErr)
			}
			return fmt.Errorf("saved OpenCode credential selector or keyring record could not be verified")
		}
		if updateErr != nil {
			fmt.Fprintf(os.Stderr, "warning: config save reported an error, but the new OpenCode selector and credential were verified; continuing cleanup: %v\n", updateErr)
		}

		cookieFile := filepath.Join(home, ".config", "opentracker", "opencode-cookies.txt")
		if err := os.Remove(cookieFile); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "warning: cannot remove legacy plaintext OpenCode cookies: %v\n", err)
		}

		// The legacy workspace file is no longer read. Clear both plan caches once
		// the new keyring record and selector have both been confirmed.
		legacy := filepath.Join(home, ".config", "opentracker", "opencode-workspace.txt")
		if err := os.Remove(legacy); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "warning: cannot remove legacy workspace cache: %v\n", err)
		}
		usageCache := cache.New(filepath.Join(home, ".cache", "opentracker"))
		for _, name := range []string{"opencode-go", "opencode-zen"} {
			keys := []string{name}
			if previousWorkspace != "" && previousID != "" {
				keys = append(keys, app.OpenCodeCacheKey(name, previousWorkspace, previousID))
			}
			for _, key := range keys {
				if err := usageCache.Invalidate(key); err != nil {
					fmt.Fprintf(os.Stderr, "warning: cannot clear %s cache; use fetch --force: %v\n", name, err)
				}
			}
		}
		if previousID != "" && previousID != id {
			if err := store.Delete(previousID); err != nil {
				fmt.Fprintf(os.Stderr, "warning: OpenCode account switched, but old keyring credential could not be removed: %v\n", err)
			}
		}
		return nil
	})
}

func loginCodex() error {
	cmd := exec.Command("codex", "login")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("codex login failed: %w", err)
	}
	fmt.Println("Codex login complete. You can now run: opentracker fetch codex")
	return nil
}

func loginClaude() error {
	if err := claude.ValidateAuth(); err != nil {
		return err
	}
	fmt.Println("Claude Code OAuth credentials found. You can now run: opentracker fetch claude")
	return nil
}

func init() {
	rootCmd.AddCommand(loginCmd)
	loginCmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "show detailed browser scanning output")
}
