# OpenTracker

A lightweight CLI for tracking AI provider quotas, API balances, and spending.

## Features

- Track usage windows, API balances, and key spending where providers report them.
- Import OpenCode browser sessions into the system keyring after verifying the selected workspace.
- Read subscription period dates for OpenCode Go and Codex through CLIProxyAPI, not next-payment dates.
- Get one versioned JSON report across providers, with opt-in local history.
- Diagnose installation, configuration, and keyring issues with `opentracker doctor`.

## Installation

### Arch Linux (AUR)

```bash
yay -S opentracker-cli
```

### From source

```bash
git clone https://github.com/wsmajt/opentracker.git
cd opentracker
make build
sudo make install
```

Run `opentracker version` to check the installed CLI. This guide describes the upcoming CLI `1.6.1`, planned for AUR as `1.6.1-1`. The install command above uses the version currently published on the AUR.

## Quick start

For OpenCode, sign in through the browser that opens and select a workspace if prompted:

```bash
opentracker login opencode
opentracker fetch opencode-go
```

Or, with the Codex CLI installed:

```bash
opentracker login codex
opentracker fetch codex
```

Once your providers are configured, get one JSON document across them (Antigravity requires a separate fetch):

```bash
opentracker fetch all --format normalized
```

This does not record history. If setup fails, run `opentracker doctor`.

Example: `opentracker fetch claude` returns JSON with the five-hour and seven-day usage windows.

<img src="docs/images/claude-fetch.png" width="440" alt="Terminal showing the JSON output of opentracker fetch claude, including usage percentages and reset times" />

## Providers

Use the provider ID with `opentracker fetch <provider>`. The [provider reference](docs/providers.md) covers setup, credentials, output fields, and limitations.

| Provider | ID | What it reports |
| --- | --- | --- |
| OpenCode Go | `opencode-go` | Rolling, weekly, and monthly quotas |
| OpenCode Zen | `opencode-zen` | Pay-as-you-go balance and billing mode |
| Codex | `codex` | Usage windows and reported credits |
| Claude Code | `claude` | OAuth usage windows |
| CLIProxyAPI | `cliproxyapi` | Codex and Claude proxy account usage |
| OpenRouter | `openrouter` | Spending and cap for the current API key |
| DeepSeek | `deepseek` | API balance in USD or CNY |
| z.ai Global | `zai` | Personal quota windows (experimental) |
| GitHub Copilot | `copilot` | Personal AI credit usage for the current UTC month |
| Kimi Code | `kimi` | Coding quota windows (experimental) |
| Cursor | `cursor` | Personal plan usage from `cursor-agent login` (experimental, Linux only) |
| Antigravity | `antigravity` | Model-group quota via signed-in `agy` 1.5.22 or later (experimental, explicit fetch only) |

## Documentation

- [Provider reference](docs/providers.md) — authentication, per-provider examples and schemas, proxy accounts, and guarded Codex resets.
- [Command guide](docs/commands.md) — fetch formats, normalized schema v1, local history, subscription dates, local OpenCode stats, and diagnostics.
- [AUR release checklist](docs/releasing.md) — prepare and verify an `opentracker-cli` package update.
- [GitHub Wiki](https://github.com/wsmajt/opentracker/wiki) — additional background, including [configuration](https://github.com/wsmajt/opentracker/wiki/Configuration) and the [provider system](https://github.com/wsmajt/opentracker/wiki/Providers).

## License

MIT License — see [LICENSE](LICENSE).

## Credits

[steipete](https://github.com/steipete/CodexBar) — CodexBar.
