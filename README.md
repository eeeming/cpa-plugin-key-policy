# cpa-key-quota

Per-key USD and RPM quota plugin for [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI).

It does **not** issue keys and does **not** replace Plus authentication. You bind keys that already exist in Plus `api-keys`. USD amounts are billed from the **CPA-Manager-Plus** price table (this plugin has no prices of its own). Bound, enabled policies that exceed daily USD, weekly USD, or RPM return HTTP 429. Unbound keys and disabled policies are no-ops (Plus still serves them).

| | |
|---|---|
| **Plugin ID** | `cpa-key-quota` |
| **License** | MIT |
| **Chinese** | [README.zh-CN.md](./README.zh-CN.md) |

## Requirements

- CLIProxyAPI v7 plugin host that can `dlopen` a c-shared `.so`. Use a glibc image such as `eceasy/cli-proxy-api`. Alpine / `CGO_ENABLED=0` hosts cannot load this plugin.
- Linux `amd64` or `arm64` matching the CPA host (`CGO_ENABLED=1`).
- **CPA-Manager-Plus** for USD limits. The plugin reads Plus `GET /v0/management/model-prices` and bills with those rates. RPM still works if Plus is missing.
- Codex binding additionally requires a host supporting `scheduler.pick` and `scheduler_across_priorities`; account listing uses the optional `host.auth.list` callback. ABI version 1 alone does not prove those capabilities are supported.

Do **not** declare `frontend_auth_provider`. Over-quota must `Terminate` with 429, not `Authenticated: false`.

## Deploy

The plugin is a `.so` that CPA `dlopen`s. Typical layout: CPA and CPA-Manager-Plus on the same Docker network; the `.so` is bind-mounted into CPA’s `plugins/` directory.

### 1. Build the `.so`

On a Linux host of the same arch as CPA:

```bash
make build-linux-amd64   # or: make build-linux-arm64
```

Output: `dist/cpa-key-quota_linux_<arch>.so`.

From macOS (or any machine that is not the CPA arch), cross-compile with Docker. CPA on x86_64 needs `linux/amd64` even if your laptop is ARM:

```bash
docker build --platform linux/amd64 -f e2e/Dockerfile.plugin -t cpa-key-quota-so:amd64 .
cid=$(docker create --platform linux/amd64 cpa-key-quota-so:amd64)
mkdir -p dist
docker cp "$cid":/cpa-key-quota.so dist/cpa-key-quota_linux_amd64.so
docker rm "$cid"
file dist/cpa-key-quota_linux_amd64.so   # must say: ELF 64-bit LSB shared object, x86-64
```

Use `--platform linux/arm64` and `cpa-key-quota_linux_arm64.so` on ARM CPA hosts. Do not copy an ARM `.so` onto an amd64 host (or the reverse): CPA will fail to load it.

### 2. Install the file

Copy it to the directory CPA loads (`plugins` in `config.yaml`, often mounted at `/CLIProxyAPI/plugins`):

```text
plugins/linux/amd64/cpa-key-quota.so
```

ARM hosts: `plugins/linux/arm64/cpa-key-quota.so`.

### 3. Point the plugin at CPA-Manager-Plus

Add the snippet in [Configure](#configure) to CPA `config.yaml`. `plus_base_url` must be the Plus base URL **as the CPA container sees it** (Docker DNS, not a public hostname), for example `http://cpa-manager-plus:18317`. `plus_management_key` is the **Plus admin key** (`CPA_MANAGER_ADMIN_KEY`), used to read the price table and, for **Sync**, Plus `api-keys` and optional `api-key-aliases`. It is not the CPA `remote-management.secret-key`.

USD limits do not work until this is set and Plus has model prices. See [Prices](#prices).

### 4. Restart CPA

The plugins directory is often mounted read-only. Replacing the `.so` is not enough; restart the CPA process so it `dlopen`s the new file:

```bash
docker restart cli-proxy-api
```

Plus and any reverse proxy do not need a restart for a plugin-only update.

### 5. Verify

With the CPA management key:

```http
GET /v0/management/plugins
GET /v0/management/plugins/cpa-key-quota/status
```

Expect `cpa-key-quota` `registered: true`, `effective_enabled: true`, and `prices_available: true` once Plus returns a table. CPA logs should show `plugin loaded plugin_id=cpa-key-quota path=plugins/linux/<arch>/cpa-key-quota.so`.

The management UI is embedded at `/v0/resource/plugins/cpa-key-quota/index.html` (Plus panel menu **Key Quota**).

To ship a new build later: rebuild, overwrite the same `.so` path, restart CPA only.

## Prices

**USD billing depends on CPA-Manager-Plus.** This plugin does not ship, cache-edit, or serve a price table. Edit rates in Plus; the plugin only reads them.

| | |
|---|---|
| **Required service** | CPA-Manager-Plus (`seakee/cpa-manager-plus` in a typical compose) |
| **API** | `GET {plus_base_url}/v0/management/model-prices` with Bearer `plus_management_key` |
| **Fallback** | If that path is HTTP 404, `GET …/v0/management/billing/model-prices` (Home / older Plus) |
| **Without Plus** | Empty `plus_base_url`, or no table yet: USD gates stay off. RPM still works. |

Prices are cached for 30 seconds. A later fetch failure keeps the last successful table so USD limits do not fail open. There is no hardcoded model family (for example no special-case GPT-5/6 rates): a name is billed as soon as Plus lists it.

## Configure

See [`config.example.yaml`](config.example.yaml). Minimal `config.yaml` fragment:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    cpa-key-quota:
      enabled: true
      priority: 10
      state_file: "cpa-key-quota-state.json"
      plus_base_url: "http://cpa-manager-plus:18317"
      plus_management_key: "your-plus-admin-key"
```

`priority: 10` is sufficient when this is the only scheduler plugin; provider-only plugins do not compete. CPA calls **one** scheduler: the highest plugin priority, with plugin ID ordering breaking ties. If another scheduler is installed, make this plugin the highest. A scheduler returning `Handled:false` falls back to CPA's native selector, not the next plugin. **Home dispatch bypasses plugin schedulers**; keep Home disabled for these bindings. Neither a higher priority nor an observed pick count proves Home/host capability acceptance.

| Field | Purpose |
|---|---|
| `enabled` | Pause the plugin without unloading it |
| `state_file` | JSON file for bound policies and usage (created if missing; chmod 600) |
| `plus_base_url` | CPA-Manager-Plus base URL (Docker-internal recommended). See [Prices](#prices) |
| `plus_management_key` | Plus admin Bearer for the price API and **Sync** (`GET /v0/management/api-keys` and optional `GET /v0/management/api-key-aliases`) |
| `keys` | Optional seed list. After the state file exists, the file wins |

Usage is kept in memory and flushed to the state file about every 15s (atomic temp + rename).

## Bind and sync

**Bind** (management UI **Add**, or API): submit the existing Plus key **plaintext once**. The plugin stores `sha256:` + a truncated preview + CPA `caller_scope`. Plaintext is never written to disk or returned in list/status JSON.

```http
POST /v0/management/plugins/cpa-key-quota/keys
Authorization: Bearer <CPA remote-management secret-key>
Content-Type: application/json

{"id":"k-team","name":"team","key":"sk-...","daily_limit_usd":0.5,"weekly_limit_usd":0,"rpm":0}
```

`0` on a limit means unlimited. PATCH the same path to edit limits, rename, enable/disable, or rotate the key (new plaintext, hashed immediately).

**Sync from Plus** (**Sync**): `POST /v0/management/plugins/cpa-key-quota/keys/sync` fetches Plus `GET /v0/management/api-keys` and optional `GET /v0/management/api-key-aliases` with the same admin Bearer. Aliases are matched by lowercase SHA-256 hex of the plaintext key, without the `sha256:` prefix. New keys use the Plus alias when present; otherwise named entries keep their supplied name and string-only entries use a masked preview. New keys start enabled with unlimited USD/RPM. Bound plugin policies whose key hash is no longer present in Plus `api-keys` are pruned automatically (along with their RPM/usage state), while concurrent manual binds or rotations during the fetch are preserved.

An existing key is renamed only when its name still equals its masked `key_preview` and a Plus alias is available. Custom names, limits, enabled flags and Codex bindings are preserved. Alias removal does not reset a name. Identity still uses the key hash/caller scope; edits address the stable policy `id`, never the display name.

The response includes `added`, `skipped`, `renamed`, `removed`, `total`, and optional `added_ids` / `renamed_ids` / `removed_ids`. `skipped` still counts all already-bound keys, including those in `renamed`. An unavailable/older alias endpoint or invalid alias response does not fail sync: keys sync without aliases, and safe `warnings` plus a UI notice diagnose the degraded lookup without exposing upstream URLs, response bodies or plaintext keys. Malformed or empty `api-keys` responses fail safely without deleting existing policies.

Disable (`enabled: false`) pauses quota and Codex binding for **new** requests; the Plus key still works. **Remove plugin policy** (formerly **Unbind**) deletes that key's plugin quota/Codex policy, not its Plus API key. **Clear Codex binding** only clears the allocation and keeps the policy and limits. Existing admitted requests retain their signed allocation. Deleting the key from Plus `api-keys` is what produces 401.

**Inspect and reset:** `GET /v0/management/plugins/cpa-key-quota/keys/usage?id=<id>` returns one key's 24h/7d USD, call counts, window start/reset times, and the per-model breakdown the card shows. `POST /v0/management/plugins/cpa-key-quota/keys/reset-windows` with `{"ids":["k-a","k-b"]}` zeroes the rolling 24h/7d usage and the RPM minute bucket for those keys; limit numbers, names, and enabled flags are unchanged, and Plus usage is not touched. Unknown ids are reported in `failed`.

## Bind upstream Codex accounts

Edit a key to choose multiple accounts, search ID/email/label/status, enter AuthIDs manually, optionally filter a group, or explicitly allow fallback. The card shows its binding. Names are display-only: missing names use a masked key preview, and renaming does not lose the allocation. Do not paste downstream keys as AuthIDs; use the host auth record's `id`, not `auth_index`, email, or OAuth account ID.

The existing `/keys` GET/POST/PATCH API supports these per-key fields, also stored in state `keys[]`:

| Field | Behavior |
|---|---|
| `codex_auth_ids` | AuthID allowlist; trimmed, deduplicated, case-sensitive. Empty adds no ID filter. |
| `codex_group` | Optional `plan_type`, falling back to `tier` when absent. Trimmed/lowercased; AND with the ID filter. |
| `codex_fallback` | Default `false`: no matching account returns HTTP 503, code `codex_binding_unavailable`. Explicit `true` permits other available Codex accounts only when the binding has no match. No cross-provider fallback. |

Both IDs and group empty means unrestricted: `Handled:false` preserves CPA's native scheduling/session affinity. A binding never selects credentials outside the host's available candidates, including during cooldown, disablement, model mismatch, or credential retries. To clear it, PATCH an empty array/group and `false` explicitly; omitted fields stay unchanged:

```http
PATCH /v0/management/plugins/cpa-key-quota/keys
Authorization: Bearer <CPA remote-management secret-key>
Content-Type: application/json

{"id":"k-team","codex_auth_ids":["codex-auth-record-id"],"codex_group":"","codex_fallback":false}
```

**Session affinity:** a single configured account is selected directly. With multiple accounts, the same visible session stays on an allowed candidate, even if a higher-priority allowed account recovers. If it disappears from the current candidates, selection rebinds within the permitted set. Cold sessions and requests without a session round-robin in stable AuthID order within the highest permitted priority tier. The plugin declares `scheduler_across_priorities=true` so a lower-priority allowlisted account is not hidden by an unrelated account.

Session identity prefers host `Options.Metadata.canonical_session_id` (already derived from headers/body), then host-compatible session headers, then `execution_session_id`, `lcp_affinity_session_id`, and `derived_session_id`. Header extraction includes Claude/Codex session/agent/thread identities and generic session/affinity/slot/conversation/client-request headers. The scheduler ABI has no body, so body-only identity depends on host enrichment; it does not reparse interceptor bodies or reproduce the host's full LCP/fork-parent cache. Affinity stores only a SHA-256 session identity, isolated by key fingerprint, signed allocation, provider and model: at most 4096 entries, one-hour sliding TTL, lazy expiry/FIFO capacity eviction. New allocations get isolated affinity; old in-flight requests cannot overwrite their bindings. Round-robin pools are separately capped at 4096.

**Allocation changes:** every admission uses the latest published in-memory policy, with no long-lived policy cache or second lookup after quota checks. Only admitted requests receive `X-Cpa-Key-Quota-Binding`: a versioned, HMAC-SHA256 signed snapshot containing the irreversible key identity, allowed AuthIDs, group/fallback and restriction flag. It contains no downstream plaintext or display name. PATCH/reconfigure do not rotate the process signing key. Every pick, including a credential retry, uses that snapshot and never reads live policy; new requests see the change immediately while old requests finish under the old allocation. Client copies of the header are cleared/replaced; missing means native delegation, invalid signatures return `codex_binding_invalid`/403. `request.intercept_after` clears the internal header before execution. Process/plugin reload creates a new signing key and is not an in-flight continuation guarantee.

**Scheduler error bodies:** the ABI error message carries a complete OpenAI-style JSON body so CPA preserves `codex_binding_unavailable` / `server_error` (503) and `codex_binding_invalid` / `permission_error` (403), rather than replacing their codes. Non-streaming and pre-first-frame streaming failures retain the HTTP status. After SSE is committed, error events retain the error details but cannot change the already-sent HTTP status.

**Account directory:** `GET /v0/management/plugins/cpa-key-quota/codex-auths` returns `available`, `source`, `accounts`, and `diagnostics`. It uses `host.auth.list`, plus a bounded 1024-entry recent-candidate cache. Entries expose only `id/label/name/email/status/disabled/unavailable/priority/source`, not paths, tokens or raw credentials. Host failures produce `available:false`; recent observations are explicitly incomplete. When `host.auth.list` succeeds, removed file-backed OAuth accounts absent from the host directory are pruned rather than returned as ghosts, while active external `codex:apikey:*` entries remain selectable and are pruned automatically once they disappear from subsequent picks for models they previously served. The UI still retains any already-bound missing IDs as invalid (and surfaces them in batch remove mode) rather than silently clearing restrictions. Manual AuthIDs work without a directory; separate them with newlines, commas or semicolons (spaces inside IDs are preserved).

**Diagnostics:** the directory response exposes only observed `scheduler_pick_count` and optional UTC `last_scheduler_pick_at`. The management page shows the timestamp in the browser's local timezone and supports manual refresh. There are no unobservable host-state probes or repeated startup warnings. These counters do not prove routing effectiveness. Quota/RPM/free-model logic and `usage.handle` billing are unchanged; plugin unload/fuse or host bypass can still fall back to native scheduling.

Old version-1 state without the new fields stays unrestricted; the state version remains 1. Back up state before downgrading: an old binary can drop the new fields when saving.

### Atomic batch Codex binding

Select keys and choose **Bind Codex**. The dialog requests a server preview of each stable key ID's before/after accounts, group and fallback; only an explicit confirmation applies it. Editing the form invalidates the preview. This is not a reverse account-to-key view.

`POST /v0/management/plugins/cpa-key-quota/keys/codex-binding/batch` uses CPA management authentication:

```json
{"ids":["k-a","k-b"],"accounts_mode":"add","codex_auth_ids":["codex-b.json"],"dry_run":true}
```

Preview response (no state or disk changes):

```json
{"dry_run":true,"updated":0,"changes":[{"id":"k-a","before":{"codex_auth_ids":["codex-a.json"],"codex_group":"","codex_fallback":false},"after":{"codex_auth_ids":["codex-a.json","codex-b.json"],"codex_group":"","codex_fallback":false}},{"id":"k-b","before":{"codex_auth_ids":[],"codex_group":"","codex_fallback":false},"after":{"codex_auth_ids":["codex-b.json"],"codex_group":"","codex_fallback":false}}]}
```

To apply, send the same operation with `dry_run:false` and `expected:[{"id":...,"before":...}]` copied from every preview row. Success returns the same `changes` shape and `updated` equal to the selected count. Direct API clients may omit `expected`; the UI always uses it.

| Request field | Semantics |
|---|---|
| `ids` | Nonempty exact policy IDs; duplicates, blank IDs and unknown policies reject the entire batch |
| `accounts_mode` | `keep` (default), `set`, `add` (union), or `remove` (difference) |
| `codex_auth_ids` | Required for set/add/remove; set `[]` clears IDs only; add/remove need nonblank IDs; normalization matches single PATCH |
| `codex_group` | Omitted keeps each group; `""` clears it; otherwise trimmed/lowercased |
| `codex_fallback` | Omitted keeps each value; explicit `true`/`false` sets it |
| `clear:true` | Clears accounts, group and fallback; cannot combine with other binding operation fields |
| `dry_run:true` | Validates and previews the whole batch without writes |
| `expected` | Optional complete before-bindings for all selected IDs; stale values return 409 |

Malformed input/unknown fields return 400, unknown policies 404, stale previews 409, and persistence failures 500. Every failure leaves all bindings and the prior state file unchanged. A successful apply saves one staged state atomically before publishing the complete binding update. Names, hashes, enabled state, quota/RPM limits and usage are not modified. New requests use the new allocation; admitted requests and credential retries keep their signed snapshots.

Purely non-Codex routes return `Handled:false` before snapshot validation and retain native host scheduling, including for keys with a Codex binding. Codex-inclusive mixed routes retain the existing strict Codex binding behavior. Host OAuth model aliases and payload rules remain native host features.


## Rolling windows

Daily and weekly USD limits are **rolling**, not calendar days/weeks:

- Daily: 24 hours from that key’s first billed request in the window, then the bucket resets
- Weekly: 7×24 hours from first bill in the window, then the bucket resets

The next reset time is shown on each key card. Unused keys show “starts at first bill”. The list is ordered by last request (most recent first).

## Client errors

HTTP **429**, OpenAI-shaped `error` object:

| Gate | `error.type` / `error.code` | Notes |
|---|---|---|
| Daily or weekly USD | `insufficient_quota` | Message mentions daily vs weekly |
| RPM | `rate_limit_exceeded` | `Retry-After: 60` |

Unbound and disabled keys are not 429’d by this plugin.

## Free models

A model that bills nothing is exempt from the daily/weekly USD caps: a free
request cannot consume the budget, so reaching the cap must not block it.

A model counts as free when the price table lists it and **every** rate in the
matched rule is `0` (input, output, cache read, cache write, per request), or
when the table has **no rule for it at all** — an unlisted model is never
billed. A rule that is free for input but charges output is *not* free.

RPM still applies: it limits request rate, not spend. An empty price table does
not make everything free — with no rules the operator has expressed no intent,
so the gate behaves exactly as before.

Pricing uses the same matcher as billing (`MatchPlusPrice`), so the gate and the
bill never disagree about what a request costs.

## Request path

```
client key
  → Plus api-keys auth
  → request.intercept_before
       ├ not bound / policy disabled → no-op
       └ bound and enabled
            ├ over RPM / daily / weekly USD → Terminate 429
            └ else admit; usage.handle bills from Plus prices
```

## Privacy

- **Stored per key:** `sha256:` of the secret, truncated preview, `caller_scope`, limits, usage. Not the secret.
- **Management UI session:** CPA management key is kept in memory only (tab refresh logs you out). If the UI is iframed in the official panel with “remember password”, it may reuse the panel’s existing `localStorage` blob; this plugin never writes that key itself.
- **Plus sync/prices:** the Plus admin key in `plus_management_key` can list plaintext `api-keys`. Treat it as a host secret. The plugin hashes in memory and does not persist those strings. Prefer an internal HTTPS or Docker-network `plus_base_url` (loopback `http://` is typical in compose). A public cleartext URL would expose the admin key and every api-key on the wire.
- **State file:** any path the CPA process can write (operator-controlled). Mode 600. Do not commit it.
- **Management API:** mutating `/v0/management/plugins/cpa-key-quota/*` is authenticated by **CPA**, not by the plugin. Do not expose those routes without the host secret-key.
- **UI framing:** the embedded page sends `Content-Security-Policy: frame-ancestors 'self'` and only reuses the panel’s remembered key when the parent frame is same-origin.
- **Prices down:** a failed Plus fetch keeps the last successful price table so USD limits do not fail open. No table yet ⇒ USD gate off, RPM still on.

Accepted operator risk: Plus’s own `GET /v0/management/api-keys` returns plaintext. This plugin cannot change that API.

## Tests

```bash
make test-all    # Go tests + frontend tests (npm ci && npm test)
go test -race ./...            # what CI runs for Go
cd web && npm run typecheck    # tsc --noEmit
```

Docker stacks: `make e2e-docker` (Home prices) and `make e2e-plus` (CPA-Manager-Plus). Details: [e2e/README.md](e2e/README.md).
