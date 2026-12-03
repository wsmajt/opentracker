package cmd

import (
	"fmt"
	"sort"
	"strings"

	"opentracker/internal/provider"
	"opentracker/internal/provider/antigravity"
	"opentracker/internal/provider/copilot"
	"opentracker/internal/provider/cursor"
	"opentracker/internal/provider/deepseek"
	"opentracker/internal/provider/kimi"
	"opentracker/internal/provider/zai"
)

// SetupProviderHelp updates command help text with the current list of providers.
// Call this after all provider packages have been imported.
func SetupProviderHelp() {
	names := provider.List()
	sort.Strings(names)

	loginCmd.Long = buildLoginLong(names)
	fetchCmd.Long = buildFetchLong(names)
}

func printProviderList(action string) {
	names := provider.List()
	if len(names) == 0 {
		fmt.Println("No providers registered.")
		return
	}
	sort.Strings(names)

	if action == "login" {
		names = groupOpencode(names)
	}

	fmt.Println("Available providers:")
	for _, name := range names {
		if action == "login" {
			fmt.Printf("  %-12s %s\n", name, providerLoginDescription(name))
		} else {
			fmt.Printf("  %s\n", providerFetchLabel(name))
		}
	}
	if action == "fetch" {
		fmt.Println()
		fmt.Println("Use 'all' to fetch from configured providers except Antigravity.")
	}
	fmt.Println()
	fmt.Printf("Usage: opentracker %s <provider>\n", action)
}

func buildLoginLong(names []string) string {
	names = groupOpencode(names)
	var b strings.Builder
	b.WriteString("Open the login page or run the login flow for a provider.\n\n")
	b.WriteString("Available providers:\n")
	for _, name := range names {
		fmt.Fprintf(&b, "  %-12s %s\n", name, providerLoginDescription(name))
	}
	return b.String()
}

func buildFetchLong(names []string) string {
	var b strings.Builder
	b.WriteString("Fetch usage data from a provider.\n\n")
	b.WriteString("Available providers:\n")
	for _, name := range names {
		fmt.Fprintf(&b, "  %s\n", providerFetchLabel(name))
	}
	b.WriteString("\nUse 'all' to fetch from configured providers except Antigravity.\n")
	return b.String()
}

func groupOpencode(names []string) []string {
	var result []string
	hasOpencode := false
	for _, name := range names {
		if strings.HasPrefix(name, "opencode-") {
			hasOpencode = true
		} else {
			result = append(result, name)
		}
	}
	if hasOpencode {
		result = append(result, "opencode")
	}
	sort.Strings(result)
	return result
}

func providerLoginDescription(name string) string {
	switch name {
	case antigravity.Name:
		return "Sign in through the Antigravity CLI."
	case "codex":
		return "Run 'codex login'"
	case "claude":
		return "Use existing Claude Code OAuth credentials"
	case "opencode":
		return "Open opencode.ai and import browser cookies"
	case "openrouter":
		return "Save an OpenRouter API key in the system keyring"
	case copilot.Name:
		return "No login command. Set " + copilot.TokenEnv + " to a GitHub personal access token."
	case cursor.Name:
		return "No login command. Run 'cursor-agent login'."
	case deepseek.Name:
		return "Save a DeepSeek API key in the system keyring"
	case kimi.Name:
		return "No login command. Set " + kimi.EnvAccessToken + " for Kimi Code (experimental)."
	case zai.Name:
		return "Save a personal z.ai Global API key in the system keyring (experimental)"
	default:
		return ""
	}
}

func providerFetchLabel(name string) string {
	if name == antigravity.Name {
		return name + " (experimental; requires a signed-in agy 1.5.22 or later; excluded from 'all')"
	}
	if name == cursor.Name {
		return name + " (experimental; uses the local cursor-agent sign-in on Linux)"
	}
	if name == copilot.Name {
		return name + " (GitHub Copilot personal billing AI credit usage; set " + copilot.TokenEnv + ")"
	}
	if name == deepseek.Name {
		return name + " (API balance)"
	}
	if name == kimi.Name {
		return name + " (Kimi Code usage, experimental; set " + kimi.EnvAccessToken + ")"
	}
	if name == zai.Name {
		return name + " (experimental; personal z.ai Global plans only)"
	}
	return name
}
