# OpenTracker

A lightweight CLI tool for tracking AI provider quotas, API balances, and spending.

## Features

- **Usage tracking** - Monitor rolling, weekly, and monthly usage percentages
- **API balances** - Read the DeepSeek account balance in USD or CNY, with exact decimals, from DeepSeek's official balance API
- **Multiple providers** - OpenCode (Go/Zen plans), Codex, Claude Code OAuth, CLIProxyAPI proxy accounts, OpenRouter, DeepSeek, GitHub Copilot personal AI credit usage, and experimental z.ai Global, Kimi Code, and Cursor usage
- **Multiple plans** - Support for different OpenCode plans (go, zen) sharing the same workspace and cookies
- **Verified setup** - Detects the OpenCode workspace from the imported authenticated browser session before saving configuration
- **Automatic cookie import** - Scans Chrome, Firefox, Zen Browser, and more for session cookies
- **Clean JSON output** - Pipe-friendly output for integration with other tools
- **Subscriptions** - Best-effort period dates for proxy Codex workspaces and OpenCode Go, not next-payment dates
- **Normalized reports** - One versioned JSON document across providers, with opt-in local history
- **Setup diagnostics** - `opentracker doctor` checks the running binary, keyring, and CLIProxyAPI setup without changing anything

## Quick Start

```bash
# Build
make build

# Or install directly
make install

# Log in to OpenCode (auto-imports cookies from your browser)
opentracker login opencode

# Or log in to Codex (runs 'codex login')
opentracker login codex

# Save a CLIProxyAPI management key in the system keyring
opentracker login cliproxyapi

# Claude Code OAuth (uses existing Claude Code credentials)
opentracker login claude

# Save an OpenRouter API key in the system keyring
opentracker login openrouter

# Save a DeepSeek API key in the system keyring
opentracker login deepseek

# Save a personal z.ai Global API key (experimental)
opentracker login zai

# GitHub Copilot has no login command; export a classic personal access token
export OPENTRACKER_COPILOT_TOKEN=<token>

# Kimi Code has no login command; export an access token (experimental)
export OPENTRACKER_KIMI_ACCESS_TOKEN=<token>

# Cursor: sign in with Cursor's CLI (experimental, Linux only)
cursor-agent login

# Fetch usage
opentracker fetch opencode-go
opentracker fetch codex
opentracker fetch cliproxyapi
opentracker fetch claude
opentracker fetch openrouter
opentracker fetch deepseek
opentracker fetch zai
opentracker fetch copilot
opentracker fetch kimi
opentracker fetch cursor

# Show today's local OpenCode totals
opentracker stats opencode

# Check the running binary, keyring, and CLIProxyAPI setup
opentracker doctor
```

## Installation

### From source

```bash
git clone https://github.com/wsmajt/opentracker.git
cd opentracker
make build
sudo make install
```

### AUR (Arch Linux)

```bash
yay -S opentracker-cli
```

This guide covers OpenTracker CLI `1.6.0` and AUR package release `1.6.0-1`. Run `opentracker version` to check the installed CLI.

## Usage

### Fetch usage data

```bash
# Fetch current usage (OpenCode and local Claude are cached for 90 seconds)
opentracker fetch opencode-go
opentracker fetch codex
opentracker fetch claude
opentracker fetch openrouter
opentracker fetch deepseek
opentracker fetch zai
opentracker fetch copilot
opentracker fetch kimi
opentracker fetch cursor

# Force refresh (skip cache)
opentracker fetch opencode-go --force
opentracker fetch codex --force
opentracker fetch cliproxyapi --force
opentracker fetch claude --force

# Check version
opentracker version
```

For a single combined document across providers, including per-source history, see [Normalized usage report and local history](#normalized-usage-report-and-local-history).

### Local OpenCode stats

```bash
opentracker stats opencode
opentracker stats opencode --force
```

This command runs the installed `opencode` CLI with `stats --json --standalone --days 0`. It reports today's total tokens and session count as JSON, and caches the result for five minutes. Use it while the panel is open; it does not run as a background service. `--force` skips the cache.

OpenTracker does not read the OpenCode database, load account credentials, or make network requests for this command. It delegates to the official CLI, which may create or migrate its database. The output omits cost, model, project, and session history data. Install a current OpenTracker binary to use this command, and make sure `opencode` is available on `PATH`.

The `opencode` binary is resolved via `OPENCODE_BIN` first, then `PATH`, then `~/.bun/bin/opencode`, `~/.local/bin/opencode`, and `/usr/local/bin/opencode`. This matters for graphical panels, whose `PATH` is often smaller than a terminal's.

For integrations that select a CLIProxyAPI account, `opentracker reset codex` accepts `--expected-account-id <id>`. Pass the exact account ID from a verified `resetTarget`. OpenTracker checks it against the selected account before confirmation and again before sending the reset request. A mismatch cancels the operation. The flag does not replace the interactive `RESET` confirmation or the local journal protections.

### Login

```bash
# OpenCode: automatic cookie import (scans browsers silently)
opentracker login opencode

# Codex: runs 'codex login' to authenticate
opentracker login codex

# With verbose output (shows which browsers were checked)
opentracker login opencode --verbose
```

**OpenCode** will open `https://opencode.ai/console/login` in your browser. Sign in to the correct account and press **Enter** to import cookies. Import requires an authenticated console session cookie. OpenTracker verifies the session against `/console/api/orgs` and requires a validated workspace selection before changing credentials or configuration. If verification, workspace listing, or selection fails, login reports an error and the existing account remains selected; there is no manual workspace-ID override.

OpenCode session cookies are stored in the operating system keyring; OpenTracker does not write a plaintext cookie file and does not fall back to one. Login saves a new keyring record, verifies it, and then switches the active workspace/credential selector in the config. A previous keyring entry and any legacy plaintext cookie file are removed only after the new selector and credential have been confirmed. If migration cannot complete, the existing account remains selected and old data is retained. A legacy plaintext cookie file may be removed after a successful login migration; it is never read as a fallback.

The keyring must be available and unlocked when logging in and fetching OpenCode usage. If it is locked or unavailable, unlock or configure your desktop/system keyring and retry; OpenTracker will report an error rather than saving credentials in plaintext. Keyring storage reduces accidental exposure but is not protection from malware or other code running as the same user.

OpenCode and local Claude fetch results are cached for 90 seconds. Codex, CLIProxyAPI, OpenRouter, DeepSeek, z.ai, Copilot, Kimi Code, Cursor, and combined fetches bypass the usage cache. Use `--force` to skip the cache for providers that use it. A successful OpenCode login clears both OpenCode plan caches.

**Codex** will run the `codex login` command. After authentication completes, you can fetch usage with `opentracker fetch codex`.

### Diagnostics

```bash
opentracker doctor
opentracker doctor --json
```

`opentracker doctor` checks the running binary, the OpenTracker config file, the system keyring, and the OpenCode and CLIProxyAPI setup without changing anything. The report shows the executable by filename and a location category (`system` for `/bin`, `/usr/bin`, or `/usr/local/bin`; `user-local` for `~/.local/bin`; `other` otherwise), never the full path. The keyring check reads one known OpenTracker entry; it does not validate every provider credential. No credentials or account details are printed, and config or keyring errors are reported without their underlying details.

When a CLIProxyAPI management key is available — saved in the keyring or supplied through `OPENTRACKER_CLIPROXYAPI_KEY` — doctor also contacts the CLIProxyAPI management credentials list once and reports whether the endpoint is reachable and whether it accepts the key. The report notes when the key comes from the environment rather than the keyring. When CLIProxyAPI is not configured, the endpoint checks are reported as not checked rather than failed.

Use it when a login or fetch fails and the cause is not obvious, for example after moving the binary, with a locked keyring, or when CLIProxyAPI does not respond. `--json` writes the same report as JSON for scripts. Local checks and the CLIProxyAPI probe are each bounded by a short timeout, so a locked keyring or an unresponsive endpoint interrupts the check instead of hanging it. The command exits 0 when all applicable checks pass, including when CLIProxyAPI is not configured, and exits 1 when a check fails or the report cannot be written.

### CLIProxyAPI accounts

Run `opentracker login cliproxyapi` to enter the management key at a hidden terminal prompt. OpenTracker checks the key with CLIProxyAPI before replacing the saved key, then stores it in the operating system keyring. It does not put the key in the config file or command history. Login requires an interactive terminal and an available, unlocked system keyring.

For automation, set `OPENTRACKER_CLIPROXYAPI_KEY`. This environment variable takes precedence over the saved key. The default management URL is `http://127.0.0.1:8317`. Set `OPENTRACKER_CLIPROXYAPI_URL` to change it. HTTP is accepted only for loopback hosts. Remote hosts must use HTTPS. The client does not follow redirects. Set the URL in both the login and fetch environments when using a non-default endpoint. If no key is configured, `fetch cliproxyapi` reports the login command and environment variable to use.

`opentracker fetch cliproxyapi` lists each active Codex or Claude credential exposed by CLIProxyAPI's v8 management API that returns usage successfully. Codex credentials that share a ChatGPT account ID, such as seats in the same Business workspace, remain separate.

`opentracker fetch codex` combines local Codex usage with proxy Codex accounts. If the local ChatGPT account ID matches exactly one proxy credential with an unambiguous account ID and auth index, OpenTracker combines them into one result. If the ID is shared or the match is ambiguous, the local result and the proxy entries stay separate. When merging, OpenTracker fills in a missing local email from the matching proxy credential. `fetch all` uses the same matching rule but does not copy the proxy email. Email is a display label, not an account identifier.

`opentracker fetch claude` keeps the local Claude result when configured and appends proxy Claude accounts. Proxy results use provider `cliproxyapi` and include `accountProvider` to identify the upstream service. CLIProxyAPI does not provide a reliable Claude account ID, so Claude results remain separate even when emails match. Local Claude OAuth results do not include an email; a proxy Claude result may include one if CLIProxyAPI returns it.

Successful accounts go to stdout as JSON. Per-account failures go to stderr with a safe account-list ordinal, and the command exits with an error status if any account fails. A CLIProxyAPI 429 response asks you to retry later. OpenTracker does not refresh proxy tokens. `fetch all` fetches proxy accounts once and does not repeat them through the Codex or Claude fetch. It prints separate JSON arrays for provider groups, not one combined JSON document. Codex, proxy and combined results bypass cache; Claude's local rate-limit cooldown still applies.

### Subscription dates

`opentracker subscriptions codex` reports Codex subscription metadata for proxy credentials through CLIProxyAPI's v8 management API. It uses the same management key and URL configuration as `fetch cliproxyapi`, so no separate login is needed. It prints its own JSON document, separate from fetch output, with one entry per ChatGPT workspace rather than per credential.

Each entry reports only metadata the upstream service returns: a `plan` and a billing cadence such as monthly or annual when recognized, an `activeUntil` period end, a `willRenew` flag only when the live endpoint returns one, and a `source` of `live` (confirmed through the subscriptions endpoint) or `token` (a period end embedded in the credential's token claims, which may not reflect the current subscription state). A missing `willRenew` means renewal is unknown. The command does not report exact next-payment dates and does not expose renewal or payment actions.

The read is best-effort. A live read that fails or is unavailable falls back to token claims; a workspace confirmed by neither is omitted from stdout and counted in a warning on stderr. With no eligible Codex credentials, the command prints an empty list. It exits with an error only when workspaces were found but none could be read. A failed subscription lookup does not affect usage fetches. Output does not include the CLIProxyAPI management key or OAuth tokens.

`opentracker subscriptions all` returns the available Codex and OpenCode Go entries in a single array with a `provider` field but no account or workspace IDs. OpenCode Go reports a period end and reports non-renewal only when explicitly indicated by its status. The command keeps any available rows and exits nonzero on partial failure.

In `subscriptions codex`, `exactDate` means the live response supplied a timestamp rather than a date alone; `accountVerified` means it explicitly confirmed the requested account. Neither flag is a payment guarantee. A reminder should require both flags, not just a displayed date.

### Codex manual reset credits

Codex usage may include `resetCredits.available` and `resetCredits.applicable` when the service supplies them. Missing fields mean the count is unknown, not zero. Both local Codex and CLIProxyAPI fetches make a bounded, best-effort read of reset-credit details. A details count takes precedence when present, including a reported zero; a failed details request does not block usage output or replace an unknown count with zero. In multi-seat proxy fetches, the per-seat usage pass completes first. Reset-credit details are read afterwards in one optional pass that shares a three-second budget across all seats; the pass is skipped while CLIProxyAPI is rate limiting, so quota results are not slowed further by reset-credit lookups. The `credits` list contains available Codex rate-limit credits returned by the endpoint, but may be capped and incomplete when `available` is larger than the list. `expiresAt` is an RFC3339 timestamp, `null` when the service says a credit does not expire, and omitted when expiry is unknown. For example:

```json
"resetCredits": {
  "available": 2,
  "applicable": 1,
  "credits": [
    {"expiresAt": "2026-11-01T12:00:00Z"},
    {"expiresAt": null}
  ]
}
```

When a CLIProxyAPI Codex credential has one unambiguous, consistent account ID and auth index, its output may include `resetTarget` metadata with `accountId` and `authIndex`. A matching local Codex result may include the same metadata when OpenTracker verified the exact proxy account. The account ID in this selector is not a credential or token, but treat it as account data. Output does not include the CLIProxyAPI management key or OAuth tokens. `resetTarget` is omitted if the account ID or auth index is missing, conflicting, duplicated, or otherwise unsafe to select. Never infer a target from an email or account position. Metadata is a selector, not proof that a reset is available or supported by the upstream service.

For a guarded reset of an enabled Codex account through CLIProxyAPI v8, inspect `opentracker fetch cliproxyapi` and select an entry that includes `resetTarget`. Verify its `accountId` and `authIndex` against the intended account using your trusted CLIProxyAPI account list. Then run the command in an interactive terminal, passing both values:

```bash
opentracker reset codex --account '<authIndex>' --expected-account-id '<accountId>'
```

OpenTracker requires the selected account ID to match exactly before prompting and checks it again before sending the reset request. Review the account fingerprint shown by the prompt, then type `RESET` to confirm. This action may consume one reset credit. Fetch commands never reset usage. No live upstream reset is claimed or required by this documentation.

The reset command requires a resolvable ChatGPT account ID and a CLIProxyAPI management key. It sends reset actions only through CLIProxyAPI. Direct/local Codex resets and FedRAMP backends are not supported. A completed reset returns an `operation_id`; a separate reset requires `--new <operation-id>` with that exact ID and a new interactive confirmation. OpenTracker does not retry consumption automatically. An unknown outcome or failed cooldown cleanup leaves the local journal unresolved and blocks further resets. Do not retry or delete the reset state. Inspect the account and proxy, then seek manual assistance. The journal is local and is not shared across machines or state directories. Safe locking and durable storage are supported on Linux, macOS, FreeBSD, OpenBSD, NetBSD, and DragonFly BSD. Other platforms refuse reset actions. The upstream API and CLIProxyAPI can change.

**Claude** reuses the access token from `~/.claude/.credentials.json` and does not start Claude Code or modify its files. Set `CLAUDE_CONFIG_DIR` or `CLAUDE_SECURESTORAGE_CONFIG_DIR` when Claude Code uses a custom config directory. You can instead set `OPENTRACKER_CLAUDE_ACCESS_TOKEN`. An explicitly set token takes precedence, and the API response determines whether it is accepted. OpenTracker does not fall back to a credentials file when the environment variable is set. macOS keychain-only credentials are not supported. The usage endpoint is private to Claude Code and may change. OpenTracker does not refresh tokens, and expired credentials require signing in with Claude Code again. A 429 response creates a credential-specific cooldown that also applies to forced fetches.

Claude output includes `fiveHour` and `sevenDay` windows, plus `sonnet` and `opus` windows when the API returns them. Each window has `usedPercent`, `resetsAt` when supplied, and `windowSeconds`. Plan metadata may appear as `plan`; `source` is `claude-oauth`.

### OpenRouter

Run `opentracker login openrouter` and paste a regular OpenRouter API key at the hidden terminal prompt. Login requires an interactive terminal and an available, unlocked system keyring. OpenTracker verifies the key with OpenRouter before saving it and rejects management and provisioning keys; use a regular API key. The key is stored only in the system keyring, not in the config file or command history.

For automation, set `OPENTRACKER_OPENROUTER_API_KEY`. This environment variable takes precedence over the saved key. If no key is configured, `fetch openrouter` reports the login command and environment variable to use.

`opentracker fetch openrouter` reads the current key's reported spend and spend limit from OpenRouter's key API (`https://openrouter.ai/api/v1/key`). The result's `usage` object always includes `currency` (`USD`); every other field is reported only when OpenRouter returns it:

- `spendUsd` is the key's lifetime spend; `dailySpendUsd`, `weeklySpendUsd`, and `monthlySpendUsd` are the current UTC day, week, and month as OpenRouter reports them.
- `hasLimit` and `limitUsd` describe the key's spend limit. `hasLimit` is `true` together with `limitUsd` when a limit is set, and `false` without `limitUsd` when OpenRouter explicitly reports the key as uncapped. When `hasLimit` is omitted, the limit state is unknown.
- `remainingUsd` is the remaining spend before the limit, reported independently as OpenRouter returns it.
- `limitReset` is the limit's reset cadence (`daily`, `weekly`, or `monthly`) when OpenRouter reports a recognized one.
- `includesByok` is reported when OpenRouter states whether external bring-your-own-key usage counts toward the limit.

Omitted fields mean OpenRouter did not report a value, not zero. A key response containing no spend or limit data at all is rejected as an error. For example, with a monthly limit set:

```json
[
  {
    "provider": "openrouter",
    "usage": {
      "currency": "USD",
      "spendUsd": 12.34,
      "dailySpendUsd": 1.25,
      "weeklySpendUsd": 8.4,
      "monthlySpendUsd": 12.34,
      "hasLimit": true,
      "limitUsd": 50,
      "remainingUsd": 37.66,
      "limitReset": "monthly",
      "includesByok": false
    }
  }
]
```

This is the current key's reported usage, not a prepaid-credit balance and not OpenRouter's account spend history. OpenRouter fetches bypass the usage cache, like Codex: usage belongs to the key, which may change between calls, so each fetch contacts OpenRouter. A rejected key or an HTTP 429 is reported as an error; 429 asks you to retry later. `fetch all` includes OpenRouter when a key is configured and skips it otherwise.

### DeepSeek

Run `opentracker login deepseek` and paste a DeepSeek API key at the hidden terminal prompt. Login requires an interactive terminal and an available, unlocked system keyring. OpenTracker verifies the key against DeepSeek before saving it and stores it only in the system keyring, not in the config file or command history.

For automation, set `OPENTRACKER_DEEPSEEK_API_KEY`. This environment variable takes precedence over the saved key. If no key is configured, `fetch deepseek` reports the login command and environment variable to use.

`opentracker fetch deepseek` reads the account balance from DeepSeek's official balance API (`https://api.deepseek.com/user/balance`). The result's `usage` object reports:

- `available` — DeepSeek's `is_available` flag: whether the balance is sufficient for API calls.
- `balances` — one entry per currency DeepSeek returns, each with `currency` (`USD` or `CNY`), `total`, and `granted` and `toppedUp` when DeepSeek reports the split. Amounts are decimal strings exactly as DeepSeek returns them; OpenTracker does not round or convert them.

For example:

```json
[
  {
    "provider": "deepseek",
    "usage": {
      "available": true,
      "balances": [
        {
          "currency": "CNY",
          "total": "110.00",
          "granted": "10.00",
          "toppedUp": "100.00"
        }
      ]
    }
  }
]
```

Omitted `granted` or `toppedUp` mean DeepSeek did not report that amount, not zero. A response naming a currency other than USD or CNY, or a malformed amount, is rejected as an error. A rejected key is reported as an error, and an HTTP 429 asks you to retry later.

This is the prepaid balance of the API account, not usage quota windows and not a chat subscription; DeepSeek's balance API provides no reset times or usage percentages, so none are reported. DeepSeek fetches bypass the usage cache, like Codex and OpenRouter: the balance belongs to the key, which may change between calls, so each fetch contacts DeepSeek. `fetch all` includes DeepSeek when a key is configured and skips it otherwise.

### z.ai Global (experimental)

Run `opentracker login zai` and paste a personal z.ai Global API key at the hidden terminal prompt. Login requires an interactive terminal and an available, unlocked system keyring. OpenTracker verifies the key against z.ai before saving it and stores it only in the system keyring, not in the config file or command history.

For automation, set `OPENTRACKER_ZAI_API_KEY`. This environment variable takes precedence over the saved key. If no key is configured, `fetch zai` reports the login command and environment variable to use.

`opentracker fetch zai` reads the key's quota from z.ai's Global usage endpoint. The result reports:

- `plan` — the plan level, reported only when z.ai returns a recognized personal plan label (`lite`, `pro`, or `max`); unrecognized levels are omitted rather than guessed.
- `fiveHour` and `weekly` windows, each with `usedPercent`, `resetsAt` when z.ai supplies a valid reset time, and `windowMinutes` (300 for the five-hour window, 10080 for the weekly window).

Omitted windows mean z.ai did not report them in a form OpenTracker recognizes; a response with no recognized window is rejected as an error. A rejected key is reported as an error, and an HTTP 429 asks you to retry later.

This provider is experimental and supports personal z.ai Global plans only. It has not yet been verified against a live z.ai Global account, and the quota endpoint or its response shape may change without notice, which can break fetches until OpenTracker is updated. z.ai fetches bypass the usage cache, like Codex and OpenRouter: usage belongs to the key, which may change between calls, so each fetch contacts z.ai. `fetch all` includes z.ai when a key is configured and skips it otherwise.

### GitHub Copilot

Copilot has no login command, and nothing is stored in the system keyring or the config file. Set `OPENTRACKER_COPILOT_TOKEN` to a classic GitHub personal access token, as GitHub's Copilot AI credit documentation requires. OpenTracker does not document which permissions the token needs, and no permission set is recommended here; check GitHub's current documentation and grant only what it requires. The token must contain only ASCII letters, digits, and underscores; any other value is rejected before a request is made. OpenTracker does not import GitHub credentials from other apps, such as VS Code or the GitHub CLI.

`opentracker fetch copilot` resolves the token's account through GitHub's REST API (`https://api.github.com/user`), then reads that account's personal billing AI credit usage report for the current UTC month from `/users/<login>/settings/billing/ai_credit/usage`. The report must match the requested account and month. Redirects are not followed, and a response with pagination links is rejected so only a complete report is accepted. Each request is bounded by a 10-second timeout.

The result's `usage` object reports `timePeriod` (`year` and `month`) and `usageItems`, one entry per Copilot product row, each with `product`, `sku`, `model`, `unitType`, and the `grossQuantity`, `discountQuantity`, and `netQuantity` counters exactly as GitHub returns them. Rows for other products are dropped; a report with no Copilot rows prints an empty `usageItems` list, and a report without the `usageItems` field is rejected as invalid. For example:

```json
[
  {
    "provider": "copilot",
    "usage": {
      "timePeriod": { "year": 2026, "month": 12 },
      "usageItems": [
        {
          "product": "Copilot",
          "sku": "copilot_pro_bundle_monthly",
          "model": "claude-sonnet-4",
          "unitType": "premium requests",
          "grossQuantity": 12.125,
          "discountQuantity": 2.125,
          "netQuantity": 10
        }
      ]
    }
  }
]
```

This is the personal account's consumed AI credit report, not a quota window: it has no usage limit, percentage, or reset time, and no organization billing data is read. A 401 means GitHub rejected the token, 403 that access was denied or the request was rate limited, 404 that the resource is missing or the token cannot access it, and 429 that GitHub's rate limit was reached and you should retry later. If the token is not set, the fetch fails with the variable to set. Copilot fetches bypass the usage cache because the token can change between calls, and the token is never written to the cache, the config file, or the keyring. `fetch all` includes Copilot when the token is set and skips it otherwise.

### Kimi Code (experimental)

Kimi Code has no login command, and nothing is stored in the system keyring or the config file. Set `OPENTRACKER_KIMI_ACCESS_TOKEN` to a Kimi Code access token, the preferred credential, or `OPENTRACKER_KIMI_API_KEY` to a Kimi Code API key, which remains an experimental fallback. OpenTracker reads these variables only and never reads the Kimi CLI's credential store.

`OPENTRACKER_KIMI_REGION` selects the endpoint: `mainland-cn` (the default) reads `https://api.kimi.com/coding/v1/usages`, and `global` reads `https://api.kimi.ai/coding/v1/usages`. Any other value fails before a request is made. Kimi Code is distinct from Moonshot's Open Platform API, and a Moonshot platform key is not the supported credential.

`opentracker fetch kimi` sends the credential as a bearer token. The result's `usage` object is always marked `experimental: true` and lists the windows OpenTracker recognizes, each with an `id` (`5h`, `7d`, `month_total`, or `month_code`), `used_percent`, and `reset_at` (RFC 3339 UTC) when Kimi supplies a valid reset time; an invalid or missing reset time is omitted. Windows Kimi did not report are omitted, and a response with no recognized window is rejected as an error. Kimi can report one window twice — as request counters and as a usage ratio — and OpenTracker cross-checks the two: the counter's usage wins when its reset time matches the ratio's and shows more usage, the ratio wins otherwise, and when one side reports no reset time, the two must agree on usage or the response is rejected as an error. For example:

```json
[
  {
    "provider": "kimi",
    "usage": {
      "experimental": true,
      "windows": [
        {
          "id": "5h",
          "used_percent": 100,
          "reset_at": "2026-10-06T13:23:46.915474Z"
        },
        {
          "id": "month_total",
          "used_percent": 55.31,
          "reset_at": "2026-10-22T14:26:29Z"
        }
      ]
    }
  }
]
```

This provider is experimental and has not been verified against a live Kimi Code account. Parsing is covered by fixtures recorded from Kimi Code quota responses, including one where the ratio pool reports zero while the request counters show a full window. The endpoint or its response shape may change without notice, which can break fetches until OpenTracker is updated. A 401 or 403 means Kimi Code rejected the credential; check the credential and region variables, and a 429 asks you to retry later. If no credential is set, the fetch fails with the variables to set. Kimi fetches bypass the usage cache because the credential can change between calls. `fetch all` includes Kimi Code when a credential is set and skips it otherwise.

### Cursor usage (experimental, Linux)

Run `cursor-agent login` in a terminal, then `opentracker fetch cursor`. There is no `opentracker login cursor`. OpenTracker reads the existing Cursor CLI sign-in to request its personal usage summary. It does not launch the CLI, import browser cookies, read the Cursor desktop database, refresh tokens, or change the sign-in file. If the session is missing, expired, or rejected, sign in again with `cursor-agent login`.

The provider reports a plan usage percentage and cycle end when available, or plan spend in USD when it cannot determine a percentage. It does not infer a weekly limit, report prepaid balance, or fetch team and additional billing details. It bypasses the OpenTracker usage cache. On Linux, `fetch all` skips Cursor when there is no Cursor CLI sign-in file. Cursor's endpoint is undocumented; support is experimental and backed by fixtures, not a live-account test in this environment.

`opentracker cursor status` is unchanged. It only reports whether `cursor-agent` is on `PATH`, without executing it or checking sign-in. Its “Cursor usage quota is unavailable” message is part of that diagnostic, not a result from `fetch cursor`.

### Normalized usage report and local history

`opentracker fetch <provider|all> --format normalized` prints one JSON document instead of the legacy per-provider arrays. A provider or `all` is required. Every provider is fetched fresh on each run: the usage cache and the `--force` flag do not apply. When CLIProxyAPI is configured, its accounts appear as observations with `transport: "cliproxyapi"` next to the `transport: "direct"` results.

The document has `schemaVersion` (currently 1), `observations`, and `errors`. Each observation reports `provider`, `transport`, `sourceId`, and `observedAt`. Depending on the provider it may also include `windows` (`key`, `usedPercent`, `windowSeconds`, `resetsAt`), `amounts` (`kind`, `value`, `currency`, `period`), `creditUsage`, or `billing`. Kimi Code and Cursor observations are marked `experimental: true`. For example:

```json
{
  "schemaVersion": 1,
  "observations": [
    {
      "provider": "kimi",
      "transport": "direct",
      "sourceId": null,
      "observedAt": "2026-12-03T12:00:00Z",
      "experimental": true,
      "windows": [
        { "key": "5h", "usedPercent": 42.5, "resetsAt": "2026-12-03T14:23:46Z" }
      ]
    }
  ],
  "errors": []
}
```

Failures are reported in `errors` with an allowlisted code — `unavailable`, `not_configured`, `keyring`, `auth`, `rate_limit`, `network`, `invalid_response`, or `unsupported` — and the command exits nonzero when any error is present; the report is printed either way. Providers that are not configured are skipped under `all` and reported as `not_configured` when fetched directly, unless a configured CLIProxyAPI provides accounts for them.

`--include-source` (normalized format only) fills `sourceId` for direct observations where OpenTracker can link the request to its actual credential, including supported OpenCode, Codex, Claude, Copilot, DeepSeek, Kimi Code, OpenRouter and z.ai sources. The ID (`v1-` plus 64 hexadecimal characters) is derived with a 32-byte installation key stored privately under `~/.config/opentracker`. No history is written by this flag alone. Proxy accounts and sources without verified identity retain `sourceId: null`.

`--record-history` (normalized format only) derives source IDs and saves supported observations to a private local history. Recording is opt-in: a plain fetch never writes history. History is stored under `$XDG_STATE_HOME/opentracker/history` (default `~/.local/state/opentracker/history`) as a private file, keeping the latest observation per provider, source, and UTC day for 14 days, capped at 2048 records. Only observations with verified local source IDs are recorded; proxy accounts are never persisted. Each stored point keeps the provider, the opaque source ID, the observation time, and the windows or amounts OpenTracker recognizes for that provider — never credentials, emails, or account labels. If the local identity or history store cannot be opened or written, the report is still printed and the command exits nonzero.

`opentracker history` prints the stored history without fetching anything. Copilot credit-only reports are not part of the current history format. Cursor observations have no verified source ID and are not recorded. `--include-subscriptions` adds available Codex subscription metadata to normalized Codex, CLIProxyAPI or combined reports, without account IDs. To list both Codex and OpenCode Go subscription dates, use `opentracker subscriptions all`.

### Example output

```json
[
  {
    "provider": "opencode-go",
    "usage": {
      "rolling": {
        "usedPercent": 35,
        "resetsAt": "2026-05-14T23:46:05Z",
        "windowMinutes": 175
      },
      "weekly": {
        "usedPercent": 38,
        "resetsAt": "2026-05-18T00:00:00Z",
        "windowMinutes": 4509
      },
      "monthly": {
        "usedPercent": 41,
        "resetsAt": "2026-05-22T19:18:53Z",
        "windowMinutes": 11442
      }
    }
  }
]
```

## Documentation

Full documentation is available in the [GitHub Wiki](https://github.com/wsmajt/opentracker/wiki):

- [Configuration](https://github.com/wsmajt/opentracker/wiki/Configuration) — Config file format, locations, and troubleshooting
- [Providers](https://github.com/wsmajt/opentracker/wiki/Providers) — Provider system overview and how to add new ones
- [OpenCode](https://github.com/wsmajt/opentracker/wiki/OpenCode) — OpenCode provider details, login, and usage
- [Codex](https://github.com/wsmajt/opentracker/wiki/Codex) — Codex/OpenAI provider details, login, and usage
- [Claude](https://github.com/wsmajt/opentracker/wiki/Claude) — Claude Code OAuth usage, credential paths, and limitations
- [CLIProxyAPI](https://github.com/wsmajt/opentracker/wiki/CLIProxyAPI) — Management API setup, proxy accounts, and security
- [Local OpenCode stats](https://github.com/wsmajt/opentracker/wiki/LocalStats) — Local token and session totals, separate from quota data

## License

MIT License — see [LICENSE](LICENSE)

## Credits
[steipete](https://github.com/steipete/CodexBar) - CodexBar
