# Command guide

See the [README](../README.md) for installation and the [provider reference](providers.md) for login, provider-specific output, and [guarded Codex resets](providers.md#codex-manual-reset-credits).

## Fetch usage

```bash
opentracker fetch                            # List available providers
opentracker fetch opencode-go                # Use the cache when fresh
opentracker fetch opencode-go --force        # Bypass the usage cache
opentracker fetch claude --force
opentracker fetch codex --force
opentracker fetch cliproxyapi --force
opentracker fetch antigravity                # Explicit, uncached quota read via agy
opentracker fetch all --format normalized    # Print one cross-provider report
opentracker version
```

In the default (`legacy`) format, `fetch all` prints separate JSON arrays for provider groups, not a single combined document. OpenCode and local Claude results can use a 90-second cache, including in `fetch all`. `--force` skips that cache. Codex, CLIProxyAPI, OpenRouter, DeepSeek, z.ai, Copilot, Kimi Code, and Cursor bypass the usage cache. Claude's credential-specific rate-limit cooldown still applies to forced fetches.

[Antigravity](providers.md#antigravity-experimental) requires a signed-in `agy` CLI (1.5.22 or later). It bypasses the usage cache and is excluded from `fetch all` in both formats.

## Normalized usage report and local history

```bash
opentracker fetch all --format normalized
opentracker fetch all --format normalized --include-source
opentracker fetch all --format normalized --record-history
opentracker fetch antigravity --format normalized
opentracker history
```

`--format normalized` requires a provider ID or `all`. It always fetches fresh usage; the usage cache and `--force` do not apply. When CLIProxyAPI is configured and included in the requested fetch, its accounts use `transport: "cliproxyapi"`; other results use `transport: "direct"`.

The document has `schemaVersion` (currently `1`), `observations`, and `errors`. Each observation reports `provider`, `transport`, `sourceId`, and `observedAt`. Depending on the provider it may also include `windows` (`key`, `usedPercent`, `windowSeconds`, `resetsAt`), `amounts` (`kind`, `value`, `currency`, `period`), `creditUsage`, or `billing`. Kimi Code, Cursor, and Antigravity are marked `experimental: true`. Antigravity windows also have a `group` label; use `(group, key)` to distinguish windows that share the same key.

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

Failures use these codes in `errors`: `unavailable`, `not_configured`, `keyring`, `auth`, `rate_limit`, `network`, `invalid_response`, and `unsupported`. If any provider fails, the command still prints the report and exits nonzero. Unconfigured providers are skipped under `all`; a single-provider fetch reports `not_configured` unless a configured CLIProxyAPI supplies accounts for that provider.

`--include-source` fills `sourceId` for direct observations when OpenTracker can link the request to its actual credential, including supported OpenCode, Codex, Claude, Copilot, DeepSeek, Kimi Code, OpenRouter, and z.ai sources. The ID (`v1-` plus 64 hexadecimal characters) is derived with a 32-byte installation key stored privately under `~/.config/opentracker`. It does not record history. Proxy accounts and sources without verified identity retain `sourceId: null`.

`--record-history` derives source IDs and saves supported observations. Recording is opt-in. The private file under `$XDG_STATE_HOME/opentracker/history` (default `~/.local/state/opentracker/history`) keeps the latest observation per provider, source, and UTC day for 14 days, capped at 2,048 records. Each record contains the provider, opaque source ID, observation time, and supported windows or amounts, never credentials, emails, or account labels. Proxy and Cursor observations lack verified local source IDs and are not recorded. Copilot credit-only reports are not part of the current history format. If the identity or history store fails, the command still prints the report and exits nonzero.

`opentracker history` reads the saved observations without fetching usage. Both `--include-source` and `--record-history` require normalized format.

Antigravity reports `sourceId: null` even with `--include-source`; the `agy` quota report does not verify the account. An explicit Antigravity fetch rejects `--record-history`, and recording with `fetch all` does not fetch Antigravity.

## Subscription dates

```bash
opentracker subscriptions all
opentracker subscriptions codex
opentracker fetch codex --format normalized --include-subscriptions
```

`subscriptions all` returns available Codex and OpenCode Go entries in one array with a `provider` field but no account or workspace IDs. OpenCode Go reports a period end and reports non-renewal only when explicitly indicated by its status. The command keeps available rows and exits nonzero on partial failure.

`subscriptions codex` uses the same [CLIProxyAPI v8 management key and URL](providers.md#cliproxyapi-accounts) as `fetch cliproxyapi`. It prints one entry per ChatGPT workspace, not per credential. A row can include a recognized `plan` and billing cadence, an `activeUntil` period end, and `willRenew` when the live endpoint supplies a renewal flag. An omitted `willRenew` means unknown. `source: "live"` means the subscriptions endpoint supplied the date; `source: "token"` is a period end from token claims and may be stale. These are not prices or next-payment dates, and the command provides no renewal or payment actions.

When a live read fails or is unavailable, the command falls back to token claims. Workspaces with neither source are omitted and counted in a warning on stderr if other rows are available. With no eligible credentials it prints an empty list; if workspaces were found but none can be read, it fails. A failed subscription read does not affect a separate usage fetch. Output does not contain management keys or OAuth tokens.

In `subscriptions codex`, `exactDate` means the live response supplied a timestamp rather than a date alone; `accountVerified` means it explicitly confirmed the requested account. Neither flag is a payment guarantee. A reminder should require both, not just a displayed date.

`--include-subscriptions` adds available Codex subscription metadata without account IDs to normalized `codex`, `cliproxyapi`, or `all` reports. Use `subscriptions all` to include OpenCode Go dates.

## Local OpenCode stats

```bash
opentracker stats opencode
opentracker stats opencode --force
```

This command runs the installed `opencode` CLI with `stats --json --standalone --days 0` and reports today's total tokens and session count as JSON. It does not run as a background service. Results are cached for five minutes; `--force` skips the cache.

OpenTracker does not read the OpenCode database, load account credentials, or make network requests for this command. It delegates to the OpenCode CLI, which may create or migrate its own database. The result omits cost, model, project, and session history data.

OpenTracker looks for `opencode` via `OPENCODE_BIN`, then `PATH`, then `~/.bun/bin/opencode`, `~/.local/bin/opencode`, and `/usr/local/bin/opencode`. This matters for graphical panels with a different `PATH` than your terminal.

## Diagnostics

```bash
opentracker doctor
opentracker doctor --json
```

`doctor` checks the running binary, OpenTracker config, system keyring, and OpenCode and CLIProxyAPI setup without changing them. It prints the executable filename and a location category, not the full path: `system` for `/bin`, `/usr/bin`, or `/usr/local/bin`; `user-local` for `~/.local/bin`; `other` otherwise. It reads one known OpenTracker keyring entry, not every provider's credential. It prints no credentials, account details, or raw config and keyring errors.

When a CLIProxyAPI management key is available in the keyring or through `OPENTRACKER_CLIPROXYAPI_KEY`, `doctor` checks the management credentials list once to see whether the endpoint is reachable and accepts the key. It reports whether the key came from the environment. If CLIProxyAPI is not configured, its endpoint checks are marked not checked, not failed.

Local checks and the CLIProxyAPI probe each have a short timeout. `--json` writes the report as JSON. The command exits `0` when all applicable checks pass and `1` if a check fails or the report cannot be written.
