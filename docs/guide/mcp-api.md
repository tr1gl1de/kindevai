# MCP tokens — HTTP API contract (KIN-644)

The panel's screen uses these endpoints. They need a signed-in session (cookie), like the rest of `/api/`; an MCP
token does **not** open `/api/`, and a session does not open `/mcp`. Errors have the usual shape
`{"error": "<code>", "message": "<text>", "field": "<name, only for validation>"}`. Field names are camelCase and
times are RFC 3339 UTC, as in the rest of the API. A user sees and manages only their own tokens (the Owner too).

## Token object

```json
{
  "id": "MT7Q…",
  "name": "laptop claude",
  "mode": "read",
  "allProjects": false,
  "projects": [{ "id": "P1", "name": "Shop" }],
  "createdAt": "2026-12-25T10:00:00Z",
  "lastUsedAt": null,
  "expiresAt": "2027-03-25T10:00:00Z",
  "hint": "x4Qa",
  "status": "active"
}
```

- `mode`: `"read"` (read only) or `"act"` (read and actions).
- `allProjects: true` — every project the owner can see now or later; `projects` is then `[]`. Otherwise
  `projects` lists the selected projects the owner can still see (it may become empty; the token then sees nothing).
- `lastUsedAt`: `null` until first use (updated at most once a minute). `expiresAt`: `null` = never expires.
- `hint`: the last 4 characters of the value. `status`: `"active"` or `"expired"`. Revoked tokens are not listed.

## `GET /api/mcp/tokens`

`200`, newest first:

```json
{ "serverUrl": "https://kindevai.example.com/mcp", "tokens": [ /* token objects */ ] }
```

`serverUrl` is the MCP server address of this installation: the first `--public-url` origin plus `/mcp`; without
`--public-url`, the origin of the request plus `/mcp`.

## `POST /api/mcp/tokens`

`Content-Type: application/json`:

```json
{ "name": "laptop claude", "mode": "read", "allProjects": false, "projectIds": ["P1"], "expiresInDays": 90 }
```

- `name`: required, 1–64 characters after trimming, no control characters.
- `mode`: required, `"read"` or `"act"`.
- `allProjects`: boolean. `true` — omit `projectIds` (or `[]`). `false` — `projectIds` has 1–50 ids of projects the
  caller can see.
- `expiresInDays`: omitted → 90; `0` → never expires; otherwise 1–365.

`201`:

```json
{ "token": { /* token object */ }, "value": "kmcp_…", "serverUrl": "https://kindevai.example.com/mcp" }
```

`value` (`kmcp_` + 43 characters) is returned **only here**: the server keeps its hash. Clients send it as
`Authorization: Bearer <value>`.

Creating a token needs a step-up confirmation (scope `mcp_token:create`): without one the answer is the usual
`403 step_up_required` with `scope`, `tier`, `family` and `methods`; confirm and repeat the request.

| Status | `error` | When |
|---|---|---|
| 401 | `unauthenticated` | no session |
| 403 | `step_up_required` | confirm first (see above) |
| 400 / 415 / 413 | `invalid_json` / `unsupported_media_type` / `body_too_large` | malformed request |
| 422 | `validation` | `field`: `name`, `mode`, `projectIds` or `expiresInDays`; `message` is a code: `required`, `too_long`, `invalid`, `unknown_project`, `out_of_range` |
| 409 | `token_limit` | the caller already has 20 tokens: revoke one |

## `DELETE /api/mcp/tokens/{id}`

Revokes at once. `204`; `404 not_found` for an unknown, already revoked or another user's token. No step-up.

## Connecting a client (for the screen's copy-paste variants)

The server speaks MCP Streamable HTTP at `serverUrl`; the only credential is the `Authorization` header.

```sh
claude mcp add --transport http kindevai https://kindevai.example.com/mcp --header "Authorization: Bearer kmcp_…"
```

Codex (`~/.codex/config.toml`; the token stays in an environment variable):

```toml
[mcp_servers.kindevai]
url = "https://kindevai.example.com/mcp"
bearer_token_env_var = "KINDEVAI_MCP_TOKEN"
```

Generic MCP client:

```json
{ "mcpServers": { "kindevai": { "type": "http", "url": "https://kindevai.example.com/mcp",
  "headers": { "Authorization": "Bearer kmcp_…" } } } }
```
