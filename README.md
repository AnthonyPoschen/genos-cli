# genos-cli

Customer command line for Genos game servers.

## Install

```bash
go install github.com/AnthonyPoschen/genos-cli/cmd/genos@latest
```

Pin a commit or tag instead of `@latest` when you want a fixed build.

## Origin

The API origin defaults to `https://genosservers.com`. You do not need to set a host for production.

Optional overrides, first match wins:

1. `GENOS_HOST` — debug/local override for one command (or process).
2. `currentHost` in `$XDG_CONFIG_HOME/genos/config.toml` (default `~/.config/genos/config.toml`).

```toml
currentHost = "http://127.0.0.1:8000"
```

That file has no token. `http` is allowed only for `localhost`, `127.0.0.1`, and `genos.localhost`. Any other host must be `https`.

## Credentials

The first match wins. A set `GENOS_TOKEN` is never written to disk.

1. `GENOS_TOKEN`, when it is set and non-empty.
2. The OS keyring, service `genos`, attribute `host` equal to the API origin (same item the Omarchy panel uses; the `username`/`account` attribute is not used).
3. `$XDG_CONFIG_HOME/genos/credentials.json` (default `~/.config/genos/credentials.json`), mode `0600`:

```json
{"hosts":{"https://genosservers.com":{"token":"..."}}}
```

If `credentials.json` is group- or world-readable, genos refuses it until you `chmod 0600` it. `~/.config/genos/local.env` is never read.

**Sign in with `genos auth login`.** That is the device-code flow. It sends no bearer token. It POSTs `{clientName, machineName, host}` to `/api/v1/auth/device/codes` (`clientName` is `genos-cli`, `machineName` is the hostname or `unknown`, `host` is the API origin). It prints `user code: …` and the approval URL, then opens that URL with `xdg-open`. The approval URL is the origin plus `verificationPath`. An absolute `verificationPath` is used only when it is the same origin. The access token is not put on the URL and is not printed.

The CLI then polls `POST /api/v1/auth/device/tokens` with `{deviceCode}`. `authorization_pending` and `pending` keep polling. `slow_down` and HTTP 429 add 5 seconds to the interval, up to 1 minute. The interval starts at the API `interval` (seconds), or 5 seconds when that is missing or not positive. A dropped connection, timeout, or short read keeps that interval and tries again. Polling stops at `expiresAt` when the code response includes it, otherwise after `expiresIn` seconds, otherwise after 15 minutes. If the deadline passes during transport retries, login exits with the last transport error. `access_denied`, `expired`, and `expired_token` stop immediately with that error. A successful body is `accessToken`, or `token` when `accessToken` is empty. The value is stored with the same host store as `genos auth token` (keyring first; `credentials.json` mode `0600` when the keyring write fails). There is no refresh token and no refresh call. When the stored bearer stops working, run `genos auth login` again or store a new PAT.

If `POST /api/v1/auth/device/codes` returns 404, login exits with `device login requires an upcoming Genos API; use genos auth token (PAT) instead`. Approve and deny stay in the browser: this CLI does not call `GET /api/v1/auth/device/pending` or `POST …/approvals` / `…/denials`.

**PAT path:** paste a personal access token, then `genos auth token` (stdin only; do not pass it as a flag). That writes the same host store (keyring attribute `host`, or `credentials.json` when no keyring is available). `GENOS_TOKEN` still wins for one process and is never written.

`genos auth status` prints the origin, the source (`env`, `keyring`, or `file`), and the first 16 characters of the token.

## Commands

Built with [Cobra](https://github.com/spf13/cobra). Root help lists **groups only**; use `genos <group> --help` for direct children.

Environment: optional `GENOS_HOST` (debug/local API origin override) and `GENOS_TOKEN` via [envconfig](https://github.com/kelseyhightower/envconfig) (prefix `GENOS`). Origin resolution: `GENOS_HOST` → `config.toml` `currentHost` → default `https://genosservers.com`. Token resolution after env: OS keyring → `credentials.json` `0600`. `GENOS_TOKEN` is never written to disk; `local.env` is not read.

```text
genos server list
genos server status <serverID>
genos server start|stop|force-stop|restart <serverID> [--yes]
genos server rename <serverID> <name>
genos server order <serverID> [<serverID>...]
genos server plan <serverID>
genos server config get|put <serverID> [--file path]
genos server mods … / genos server saves …
genos server profile list|select|unload …

genos profile list|games|create|rename|delete …
genos profile config get|put …
genos profile mods … / genos profile saves …
genos profile copy destinations|start|status …

genos rcon send <serverID> <text...>
genos rcon broadcast|broadcast-status <serverID> [--message text]
genos rcon public-credential <serverID> [--rotate --yes]

genos auth login|token|status|tokens|token-create|token-revoke …

genos catalog
genos me
genos dashboard
genos schema <gameID>
```

### `genos server` — operate a game server

`list` / `status` print a headered table of ID, NAME, GAME, STATUS (`No servers.` when the list is empty).

`start` does not prompt. `stop` asks `Stop <name>?` unless `--yes`. `force-stop` asks for confirmation that mentions unsaved progress unless `--yes`, then tells the API that unsaved progress may be lost. `restart` asks when `playerCount` is greater than zero or `notableUpdates` is not empty, unless `--yes`. If a prompt is required, stdin is not a terminal, and `--yes` was not passed, genos exits without sending the action.

## Exit codes, JSON errors, and no-input mode

Exit codes are stable (`genos help exit-codes`):

| Code | Name | When |
|---|---|---|
| 0 | ok | success |
| 1 | failure | generic failure (API 5xx, validation, a declined prompt) |
| 2 | usage | bad arguments or flags |
| 3 | confirmation_required | a prompt or typed secret was needed but input is not interactive; re-run with `--yes` or pipe the value on stdin |
| 4 | auth | no token, or API 401 |
| 5 | forbidden | API 403 |
| 6 | not_found | API 404 |
| 7 | conflict | API 409 or 412 |
| 8 | rate_limited | API 429 |
| 9 | network | the API could not be reached |

On commands that accept `--json` (`me`, `catalog`, `auth tokens`), a failure prints exactly one JSON object on stderr (stdout stays empty for the error):

```json
{"error":{"code":"not_found","message":"not_found: server not found","http_status":404,"api_code":"not_found","exit_code":6}}
{"error":{"code":"auth","message":"no token for https://genos.example","hint":"set GENOS_TOKEN or run genos auth token","exit_code":4}}
```

`code` and `exit_code` are always present. `http_status` and `api_code` appear only for API errors; `hint` only when there is one. Every error path renders through one place, so this holds for usage errors, unknown commands and help topics, refusals and `not confirmed` too. `--json=false` means text output and text errors. Without `--json`, errors stay `genos: <message>`.

`--no-input` (or `GENOS_NONINTERACTIVE=1`) never prompts and never opens a browser, even on a TTY. A confirmation then needs `--yes`, or genos exits 3 without sending the action. `auth token` and `mods credentials` exit 3 instead of prompting for a pasted secret on a terminal; piped stdin works as before. `auth login` prints the user code and approval URL and keeps polling without opening a browser; for fully headless use set `GENOS_TOKEN`.

`profile list` prints a headered table (ID, NAME, GAME, SELECTED) and a separate `Creatable games:` section when present. `profile select` / `profile unload` change the selected profile (PUT/DELETE `/api/v1/servers/{id}/selected-setup`). They require the server to be confirmed Stopped on the API. Both send `expectedSelectedSetupID` for compare-and-swap. When `--expected` is omitted, genos GETs setups first and uses `selectedSetupID`. **Attach only** — create/rename/delete/config/mods/saves for profiles live under `genos profile`.

`rename` renames a server (`PATCH /api/v1/servers/{id}`). API must confirm Stopped.

`order` replaces fleet display order (`PUT /server-order`); positional order must list every owned server exactly once.

`plan` is read-only (`GET …/plan`). Do not invent plan-changes / reactivate / checkout / portal follow-ups.

`config get` / `config put` mirror the former top-level config commands (put autofills concurrency fields from GET when omitted).

`mods …` / `saves …` keep the same leaf verbs as before, nested under `server`.

### `genos profile` — library edits

`list` prints a headered library-profile table then a separate `Capacity: used/limit` line. `games` / `create --game` / `rename` / `delete --yes` manage library profiles (`POST /profiles`, etc.). Attach to a running server with `genos server profile select`.

`config get|put`, `mods …`, and `saves …` prep a library profile before attach (same flags as the server-side commands).

`copy destinations|start|status` covers setup copy/transfer between owned servers (was `setup-copy`). `--wait` polls until succeeded|failed.

### `genos rcon`

`send` sends interactive console text (was `console`). `broadcast` / `broadcast-status` send or preview in-game notices. `public-credential` reveals the public RCON password once; `--rotate` requires `--yes`.

### Awareness

`me` prints a headered account table (ID, CLERK USER, SESSION, EMAIL, ADMIN). `catalog` prints a headered game table (ID, NAME), or `No games.` when empty. Both accept `--json` for the API body. `dashboard` and `schema <gameID>` still print JSON (management schema; former `management-schema` alias dropped).

### Auth

`auth login` is the device-code flow described under Credentials. `auth token` reads a PAT from stdin. `auth status` reports origin, source, and prefix. `auth token-create` prints a new PAT secret once on stdout. `auth token-revoke --yes` revokes one id. `auth tokens` prints a headered metadata table (ID, PREFIX, NAME, CLIENT, MACHINE, CREATED, LAST USED, EXPIRES, REVOKED). Dates are `YYYY-MM-DD`. A missing expiry is `never`; a future expiry is `in Nd`. The plaintext secret is never listed. Empty list prints `No tokens.`. `--json` prints `{"tokens":[…]}` from the API metadata.

Tables are the default for `auth tokens`, `me`, and `catalog` whether or not stdout is a TTY. That matches `server list` and the other list commands, which do not check `isatty`. `--json` is the machine-readable mode.

**Files not released:** no `files` command. Save workflows use `genos server saves …` / `genos profile saves …`.


## Mods (server path)

Server mod routes under `/api/v1/servers/{serverID}/mods`. Library prep uses the same shapes under `/api/v1/profiles/{profileID}/mods` via `genos profile mods …` (see below).

| CLI | HTTP |
| --- | --- |
| `genos server mods list <serverID>` | `GET …/mods` → prints the `mods` object |
| `genos server mods search <serverID> [--query q] [--category c] [--sort s] [--page n] [--page-size n]` | `GET …/mods/catalog?q&category&sort&page&pageSize` → prints the `catalog` object |
| `genos server mods show <serverID> <providerModID>` | `GET …/mods/catalog/{modID}` → prints the `mod` object |
| `genos server mods credentials <serverID> --username U [--expected-setup ID]` | `PUT …/mods/credentials` `{expectedSetupID,username,token}` — provider token on stdin, not `--token` |
| `genos server mods credentials-clear <serverID> [--expected-setup ID]` | `DELETE …/mods/credentials` `{expectedSetupID}` |
| `genos server mods stage <serverID> <providerModID> --provider ID [--expected-setup ID]` | `PUT …/mods/staged-selection` `{expectedSetupID,providerID,providerModID}` |
| `genos server mods unstage <serverID> [--expected-setup ID]` | `POST …/mods/staged-removal` `{expectedSetupID}` (stages removal of the enabled mod) |
| `genos server mods discard <serverID> [--expected-setup ID]` | `POST …/mods/discard` `{expectedSetupID}` (discards staged selection/removal) |
| `genos server mods apply <serverID> [--stage-id ID] [--expected-setup ID]` | `POST …/mods/apply` `{expectedSetupID,stageID}` |
| `genos server mods draft <serverID> --provider ID [--mod-id ID …] [--expected-setup ID]` | `PUT …/mods/draft` `{expectedSetupID,providerID,directModIDs}` |
| `genos server mods import <serverID> [--file path.json] [--expected-setup ID]` | `POST …/mods/import` `{expectedSetupID,content}` |
| `genos server mods draft-apply <serverID> [--expected-setup ID] [--expected-revision N]` | `POST …/mods/draft/apply` `{expectedSetupID,expectedRevision}` |
| `genos rcon public-credential <serverID> [--rotate --yes]` | `POST …/public-rcon/credential` `{rotate}` — password shown once |
| `genos server order <serverID> [<serverID>…]` | `PUT /server-order` `{serverIDs}` |
| `genos server plan <serverID>` | `GET …/plan` → prints `plan` object (**read-only**) |

**Autofill (P1.1/P1.2 style):** when `--expected-setup` is omitted, genos GETs mods and uses `setupID`. When `mods apply` omits `--stage-id`, genos GETs mods and uses `staged.stageID` (fails clearly if nothing is staged). `--provider` is **required** for `stage` (agents know the game provider). Examples: `factorio-mod-portal`, `steam-workshop` (and other provider IDs returned by catalog/list state).

List and mutating commands print the `mods` JSON object (pretty), same spirit as `config get`. Search/show print catalog JSON as returned. API errors (`server_not_confirmed_stopped`, `mod_provider_credentials_required`, `selected_setup_changed`, etc.) are surfaced as-is — never invent success. No `Idempotency-Key` (matches the dashboard).

**P1.8 leftovers:** `server mods draft|import|draft-apply` (and `profile mods …` mirrors), `rcon public-credential`, `server order`, and read-only `server plan` are implemented. Billing money flows remain out of scope.

## Saves (server path)

Server save export/import under `/api/v1/servers/{serverID}/save-exports` and `…/save-imports`. Library prep uses `genos profile saves …` against `/api/v1/profiles/{profileID}/save-*`.

| CLI | HTTP |
| --- | --- |
| `genos server saves export <serverID> [--wait] [--interval 2s] [--timeout 15m] [--output path]` | `POST …/save-exports` → poll `GET …/save-exports/{id}` when `--wait` |
| `genos server saves export-status <serverID> <exportID>` | `GET …/save-exports/{id}` |
| `genos server saves import <serverID> --file path.zip […]` | `POST …/save-imports` → `PUT uploadURL` (zip, no bearer) → optional validate/replace |
| `genos server saves import-status <serverID> <importID>` | `GET …/save-imports/{id}` |
| `genos server saves import-validate <serverID> <importID>` | `POST …/save-imports/{id}/validate` |
| `genos server saves import-replace <serverID> <importID> --yes […]` | `POST …/save-imports/{id}/replace` `{acknowledged:true, applySaveMods?}` |

**Export:** without `--wait`, prints export JSON after create. With `--wait`, polls until `succeeded|failed|expired` (default interval `2s`, timeout `15m`; caps: interval `100ms–1m`, timeout ≤`24h`). Progress on stderr; final JSON on stdout. On success prints `downloadURL` to stderr; downloads bytes **only** with `--output`. `failed`/`expired` exit non-zero after printing JSON. No Idempotency-Key (matches dashboard).

**Import:** create body `{fileName, mediaType, archiveBytes}` then PUT bytes to `uploadURL` with `Content-Type: application/zip` (no Genos bearer). Without `--wait`, stops after upload and prints import JSON. With `--wait`: validate → poll to `ready` → require `--yes` for replace (destructive); without `--yes`, print JSON + `import-replace --yes` hint and exit non-zero. With `--yes`: replace → poll to `succeeded|failed|expired` (default timeout `30m`). `--apply-save-mods` / `--no-apply-save-mods` set `applySaveMods` when the review requires a mod choice. `recovery` is shown on progress lines and in JSON. API errors pass through unchanged.

## Profiles mods/saves (library prep, P1.7)

Prep a library profile the same way you prep a live server, then attach with `genos server profile select`.

| CLI | HTTP |
| --- | --- |
| `genos profile mods … <profileID> …` | `/api/v1/profiles/{profileID}/mods…` (same subcommands/flags as `genos server mods`, including draft/import/draft-apply) |
| `genos profile saves … <profileID> …` | `/api/v1/profiles/{profileID}/save-exports` / `save-imports…` (same flags/poll/`--wait`/`--output` as `genos server saves`) |

On profiles, `--expected-setup` autofills from GET mods `setupID` (the profile id). Live-server targeting stays `genos mods|saves …`.
