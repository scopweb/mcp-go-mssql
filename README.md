# MCP Go MSSQL

Secure MCP server and CLI in Go for Microsoft SQL Server. It gives Claude Desktop, Claude Code, and other MCP clients a hardened stdio bridge to the database.

[![Go Version](https://img.shields.io/badge/Go-1.27.3+-00ADD8?logo=go)](https://go.dev/)
[![License](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Full documentation: [mcp-go-mssql.scopweb.com](https://mcp-go-mssql.scopweb.com)

## What it does

- Stdio MCP server with six tools in classic mode (`query_database`, `get_database_info`, `explore`, `inspect`, `execute_procedure`, `explain_query`).
- Optional dynamic mode for several related databases in one process, which adds five more (`dynamic_available`, `dynamic_connect`, `dynamic_disconnect`, `dynamic_list`, `confirm_operation`).
- Standalone CLI for terminal use (`examples/claude-code/db-connector.go`).

Built for environments where the security boundary matters: absolute read-only mode, a table whitelist only when writes are explicitly enabled, prepared statements, TLS fail-closed in production, and an explicit opt-in for SQL Server 2008/2012 (TLS 1.0).

These controls do not replace a least-privilege SQL login. They are an extra layer you can turn on quickly, without changing that database user.

Agent and harness contract: [docs/AGENT_CONTRACT.md](docs/AGENT_CONTRACT.md).

Protocol: legacy stdio clients use `initialize` (`2025-11-25`). Clients on MCP `2026-07-28` use `server/discover` and per-request `_meta`. See [docs/protocol-2026-07-28.md](docs/protocol-2026-07-28.md).

Corporate vault integration: [credential configuration guide](docs/corporate-vault.md) — load SQL passwords or connection strings from your private vault using application API keys and HTTPS.

<!-- BEGIN GENERATED TOOL CATALOG -->
<!-- Generated from tools/list by cmd/mcp-go-mssql/tools_docs_test.go. Do not edit by hand. -->
<!-- Regenerate: go test ./cmd/mcp-go-mssql -run TestToolCatalogDocumentation -update -->

| Tool | Parameters | Required | Mode | readOnly | destructive | idempotent |
| --- | --- | --- | --- | --- | --- | --- |
| `query_database` | `format:string`, `max_cell_bytes:integer`, `max_response_bytes:integer`, `query:string` | `query` | classic | no | yes | no |
| `get_database_info` | — | — | classic | yes | no | yes |
| `explore` | `filter:string`, `limit:integer`, `max_cell_bytes:integer`, `max_response_bytes:integer`, `pattern:string`, `schema:string`, `search_in:string`, `table:string`, `type:string` | — | classic | yes | no | yes |
| `inspect` | `detail:string`, `max_cell_bytes:integer`, `max_response_bytes:integer`, `schema:string`, `table_name:string` | `table_name` | classic | yes | no | yes |
| `execute_procedure` | `parameters:string`, `procedure_name:string` | `procedure_name` | classic | no | yes | no |
| `explain_query` | `query:string` | `query` | classic | yes | no | yes |
| `dynamic_available` | — | — | dynamic-only | yes | no | yes |
| `dynamic_connect` | `alias:string` | `alias` | dynamic-only | no | no | no |
| `dynamic_disconnect` | — | — | dynamic-only | yes | no | yes |
| `dynamic_list` | — | — | dynamic-only | yes | no | yes |
| `confirm_operation` | `approval_id:string`, `description:string`, `token:string` | `description` | dynamic-only | no | yes | no |

<!-- END GENERATED TOOL CATALOG -->

## Install

Download the [latest release](https://github.com/scopweb/mcp-go-mssql/releases/latest) or build:

```bash
go build -ldflags "-w -s" -o mcp-go-mssql ./cmd/mcp-go-mssql
```

Requires Go 1.27.3+ (also used by CI via `go.mod`).

## Claude Desktop

Point `command` at the binary. Do not commit real credentials.

```json
{
  "mcpServers": {
    "mssql": {
      "command": "/absolute/path/to/mcp-go-mssql",
      "args": [],
      "env": {
        "MSSQL_SERVER": "your-server.database.windows.net",
        "MSSQL_DATABASE": "YourDatabase",
        "MSSQL_USER": "ai_user",
        "MSSQL_PASSWORD": "your_password",
        "DEVELOPER_MODE": "false",
        "MSSQL_READ_ONLY": "true"
      }
    }
  }
}
```

With `MSSQL_READ_ONLY=true` the agent can only read and run explicitly allowed administrative introspection. No whitelist can enable writes in that mode. For controlled writes, set `MSSQL_READ_ONLY=false` and an explicit `MSSQL_WHITELIST_TABLES` list.

Classic mode also defaults to read-only when `MSSQL_READ_ONLY` is absent or empty. Invalid values abort startup; only an explicit `false` enables writes. This safe default and the mandatory result budgets are changes in agent contract v2.

| Variable | Description |
|----------|-------------|
| `MSSQL_SERVER` / `MSSQL_PORT` | Host and port (default 1433) |
| `MSSQL_DATABASE` | Database (optional with integrated auth) |
| `MSSQL_USER` / `MSSQL_PASSWORD` | SQL authentication credentials |
| `MSSQL_AUTH` | `sql` (default), `integrated` / `windows` (SSPI, no password) |
| `MSSQL_CONNECTION_STRING` | Full DSN; overrides the other `MSSQL_*` fields |
| `DEVELOPER_MODE` | `false` = production (strict TLS, generic errors) |
| `MSSQL_READ_ONLY` / `MSSQL_WHITELIST_TABLES` | Absolute read-only / write whitelist (whitelist applies only when `READ_ONLY=false`) |
| `MSSQL_WHITELIST_PROCEDURES` | Procedures `execute_procedure` may run |
| `MSSQL_ALLOW_INSECURE_TLS` | Allow insecure TLS in production (legacy servers only) |
| `MSSQL_USAGE_LOG` | `false` disables the per-call usage records on stderr (default: enabled) |
| `MSSQL_APPROVAL_TOKEN` | When set, `confirm_operation` requires this secret. Unset keeps the previous confirmation behavior. Never log the value. |
| `MSSQL_HIDE_CONFIRM_TOOL` | `true` omits `confirm_operation` from `tools/list`. It does not disable the call. The token is the barrier. |

Configuration templates are in [.env.example](.env.example). The full reference, including vault credentials, is in the [environment variable docs](https://mcp-go-mssql.scopweb.com/configuracion/variables-entorno).

## Credentials from a private vault

The MCP server can resolve SQL passwords or complete connection strings from the corporate vault API (`GET /api/secrets/{environment}`, `X-Api-Key`). This is a specific API contract, not a generic HashiCorp Vault client. The standalone CLI does not use it.

Put the following in the `.env` **next to the executable that your MCP client actually launches**, or supply it through the host environment. Replace the example API key locally; never commit it.

```dotenv
MSSQL_VAULT_URL=https://vault.example.com/vault/
MSSQL_VAULT_API_KEY=<application-api-key>
MSSQL_VAULT_ENVIRONMENT=prod
MSSQL_DYNAMIC_MODE=true
MSSQL_READ_ONLY=true
MSSQL_DYNAMIC_APP_MAIN_SERVER=sql01.example.com
MSSQL_DYNAMIC_APP_MAIN_DATABASE=AppDB
MSSQL_DYNAMIC_APP_MAIN_USER=ai_reader
MSSQL_DYNAMIC_APP_MAIN_READ_ONLY=true
MSSQL_DYNAMIC_APP_MAIN_PASSWORD_VAULT_SECRET=MainSqlPassword
```

Create `MainSqlPassword` in that vault application and environment. Remove the corresponding local `_PASSWORD` value. To store a full DSN instead, use `MSSQL_DYNAMIC_APP_MAIN_CONNECTION_STRING_VAULT_SECRET=MainSqlConnection`. Classic equivalents are `MSSQL_PASSWORD_VAULT_SECRET` and `MSSQL_CONNECTION_STRING_VAULT_SECRET`.

- Trusted **HTTPS is mandatory**, also in developer mode. A reverse proxy may serve the API under `/vault/`; the configured prefix is preserved. SQL TLS exceptions do not relax vault HTTPS.
- One request at startup, 10-second timeout, 1 MiB response limit. Missing secrets, ambiguous sources or a vault error stop startup before MCP initialization. No local credential fallback or periodic refresh; restart after rotation.
- Host environment values take precedence over `.env`. `MSSQL_IGNORE_LOCAL_ENV=true` skips the file entirely. A binary under `build/` loads `build/.env`, not the repository-root `.env`.
- Initial `disconnected` status is normal in dynamic mode: call `dynamic_available`, then `dynamic_connect` with an alias. Successful vault retrieval does not guarantee that SQL Server will accept the credentials.

Setup, IIS reverse proxy and diagnosis: [repository guide](docs/corporate-vault.md) · [website guide (EN)](https://mcp-go-mssql.scopweb.com/en/configuracion/vault-corporativo/).

## OpenCode

Add this to `opencode.json` in the project, or to `~/.config/opencode/opencode.json`. OpenCode uses `mcp`, not `mcpServers`. `command` is an array and variables go in `environment`.

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "mssql": {
      "type": "local",
      "command": ["/absolute/path/to/mcp-go-mssql"],
      "enabled": true,
      "timeout": 30000,
      "environment": {
        "MSSQL_SERVER": "your-server.database.windows.net",
        "MSSQL_DATABASE": "YourDatabase",
        "MSSQL_USER": "ai_user",
        "MSSQL_PASSWORD": "{env:MSSQL_PASSWORD}",
        "DEVELOPER_MODE": "false",
        "MSSQL_READ_ONLY": "true"
      }
    }
  }
}
```

On Windows, `command` is `["C:\\path\\to\\mcp-go-mssql.exe"]`. `{env:MSSQL_PASSWORD}` reads the password from the environment so it is not stored in the config file. `timeout` is milliseconds for the first tool listing; the default is 5000, which is often too short for a cold start. Check the server with `opencode mcp list`.

## Legacy SQL Server (2008/2012, TLS 1.0)

Current Go runtimes do not negotiate TLS 1.0. Use a URL-form connection string:

```ini
MSSQL_CONNECTION_STRING=sqlserver://user:password@legacy-server:1433?database=LegacyDB&encrypt=disable&trustservercertificate=true
```

In production (`DEVELOPER_MODE=false`) this refuses to start by design. Confirm it with `MSSQL_ALLOW_INSECURE_TLS=true`. Every affected connection then logs an auditable `WARN`.

## Dynamic mode

One process can reach several related databases. Each alias is read-only unless you say otherwise.

```ini
MSSQL_DYNAMIC_MODE=true
MSSQL_DYNAMIC_APP_MAIN_SERVER=sql01.local
MSSQL_DYNAMIC_APP_MAIN_DATABASE=AppDB
MSSQL_DYNAMIC_APP_MAIN_USER=ai_reader
MSSQL_DYNAMIC_APP_MAIN_PASSWORD=...
```

- Every alias defaults to `READ_ONLY=true`.
- A writable alias (`_READ_ONLY=false`) with no `_WHITELIST_TABLES` cannot modify anything.
- The whitelist applies only when `_READ_ONLY=false`. Modifications require `confirm_operation` first.
- Do not set a global `MSSQL_READ_ONLY=false` in dynamic mode.
- Run one stdio process per agent or session. The active alias belongs to the process and is not isolation between agents.
- A write on a writable alias returns `confirmation_required` with an `approval_id`, the exact SQL, the alias, and a 90-second expiry. Approve that id, then run the same statement again.

Guide: [dynamic mode](https://mcp-go-mssql.scopweb.com/guias/modo-dinamico-una-aplicacion-varias-bases).

## Write approval

The orchestrator is the MCP client. Agents do not call this server. A write on a writable dynamic alias is not executed until `confirm_operation` grants it.

1. `query_database` returns `CONFIRMATION REQUIRED` plus a structured payload: `approval_id`, `operation`, `tables`, `alias`, `query`, `query_hash`, `expires_at`.
2. The orchestrator decides. Denying means not calling the server again.
3. Approving is `confirm_operation(approval_id, description, token)` on the same process, then the same SQL again. The hash must match. The grant is single use, expires in 90 seconds, and is not valid on another alias.

`approval_id` selects one pending statement. It is not a secret: it is in the rejection. Two concurrent writes get two ids. Approving one does not consume or expire the other. Omitting `approval_id` keeps the previous behavior and confirms the latest pending request by description.

`MSSQL_APPROVAL_TOKEN`, when set, is the shared secret. `confirm_operation` then requires `token` to match. Put the variable only in the orchestrator's environment. An agent that sees the id and the SQL still cannot approve. If the variable is unset, confirmation works as before: the same caller can confirm, and that is an accidental-error reducer, not a barrier.

`MSSQL_HIDE_CONFIRM_TOOL=true` omits the tool from `tools/list`. The call still works. Hiding is not the barrier; the token is. Leave the tool visible for the orchestrator, which is the only stdio client.

## CLI

```bash
go run examples/claude-code/db-connector.go test
go run examples/claude-code/db-connector.go tables
go run examples/claude-code/db-connector.go describe MyTable
go run examples/claude-code/db-connector.go query "SELECT TOP 10 * FROM MyTable"
```

The CLI rejects writes unless an operator sets `MSSQL_CLI_ALLOW_WRITE=true`. Agents should use the MCP server and its whitelist policy.

The CLI uses the same production TLS validation as the MCP server, including custom DSNs and the explicit legacy opt-in.

## Troubleshooting

| Error | Cause | Fix |
|-------|-------|-----|
| `certificate signed by unknown authority` | Self-signed certificate | `DEVELOPER_MODE=true` (development only) |
| `protocol version 301` / TLS handshake | TLS 1.0 server (2008/2012) | URL connection string with `encrypt=disable` (see above) |
| `Refusing to start... MSSQL_ALLOW_INSECURE_TLS` | Insecure TLS in production | Fix encryption, or opt in with `MSSQL_ALLOW_INSECURE_TLS=true` |
| `Database not connected` | Missing variables | Check `.env` against `.env.example` |
| `read-only mode: only SELECT...` | Read-only is on | Run the SQL yourself. A whitelist does not enable writes while `READ_ONLY=true` |

Connection check without starting the server: `go run test/test-connection.go`.

## Formats

`query_database` can render the rows in two formats:

- `format="map"` (default): the shape of contract v1, one object per row, with the column name on every value.
- `format="columnar"`: the column names are paid once and every row is an array of values in that order. The truncation flags are the same.

```json
{"format": "columnar", "columns": ["id", "name"], "rows": [[1, "Acme"], [2, "Beta"]],
 "row_count": 2, "truncated": false, "rows_truncated": false,
 "cells_truncated": false, "response_truncated": false,
 "limits": {"max_rows": 500, "max_cell_bytes": 1048576, "max_response_bytes": 8388608},
 "stats": {"enabled": false, "messages": []}}
```

The columnar format needs unique column names: a result that repeats a column name is refused, because a row cannot carry it twice. With ten columns and two hundred rows the columnar form is around a third of the size of the map form, and the difference grows with the width of the table. Measured on a table of 38 columns and 100 rows, the whole answer went from 182 KB to 91 KB.

## The common envelope

Every tool response publishes the **common envelope** of 13 fields in `structuredContent`:

| Field | What it carries |
| --- | --- |
| `success` | whether the operation went through |
| `summary` | **one line**: the first thing the agent reads |
| `command` | the tool that ran |
| `path` | empty: this server has no path of its own |
| `exitCode` | `0`: there is no process to exit |
| `durationMs` | `0`: the server does not measure it |
| `timedOut` | whether the query hit the time limit |
| `truncated` | whether the answer was cut |
| `stdout` / `stderr` | the literal output of the tool |
| `data` | the native payload, whole (`row_count`, `rows`, `stats`, `limits`, …) |
| `errors` | coded failures: `[{code, message}]` |
| `requestId` | correlation with the server log (`req-<hex>`) |

Two invariants a client can rely on: `success=true` means `errors` is empty, and
`success=false` means there is at least one error with a `code` and a `message`.
A failure the agent cannot explain is a failure it cannot fix.

Error codes are stable: `db_not_connected`, `approval_required`, `query_timeout`,
`sql_error`, `invalid_arguments`, `tool_error`. The agent decides on the code, not
on the wording.

The native payload travels **inside `data`**: the envelope is added, not
substituted. The text of the response does not change, so nothing that reads it
today breaks.

The write approval is unaffected: the `approval_id`, the SQL, the alias and the
tables keep travelling in `data` (and in the text), and the code
`approval_required` reaches the client as the envelope error code.

## Response budgets

`query_database`, `explore` and `inspect` accept two optional budgets:

- `max_cell_bytes` (16..1048576): the cap of a single cell. Default and server ceiling: **1 MiB**. A longer value is shortened, keeps its beginning and is marked.
- `max_response_bytes` (512..8388608): an approximate cap for the result data. Default and server ceiling: **8 MiB**. The result stops there.

Callers may lower these budgets, but cannot disable or raise them. The server never rewrites your SQL to fit a budget. Every result reports `rows_truncated`, `cells_truncated` and `response_truncated` separately, plus a `limits` object with the budgets that were applied. The marker and MCP envelope add overhead to these data budgets.

These caps bound retained application results, not the driver's peak memory: go-mssqldb materializes individual cells before they can be shortened. For large LOBs, explicitly select bounded projections (for example `CAST(SUBSTRING(value, 1, 4000) AS nvarchar(4000))`) and enforce process memory limits in the deployment. Unbounded LOB materialization remains a resource-exhaustion risk.

```json
{"rows":[{"id":1,"notes":"<prefix> [truncated: 1048576 bytes total]"}],
 "row_count":1,"truncated":false,"rows_truncated":false,
 "cells_truncated":true,"response_truncated":false,
 "truncated_cells":[{"row":0,"column":"notes","original_bytes":1048576}],
 "limits":{"max_rows":500,"max_cell_bytes":4096,"max_response_bytes":8388608},
 "stats":{"enabled":false,"messages":[]}}
```

## Usage accounting

Every tool call is counted once and written to **stderr** as JSON with `component="usage"`: the tool, the elapsed time, the bytes on the wire, the bytes of text and of structured content, the rows delivered, the three truncation flags and the outcome (`success`, `tool_error`, `rpc_error`, `timeout`).

The records carry no SQL, no results and no credentials. They are not affected by the MCP `logging/setLevel` request. Security audit events are also independent of that request; only diagnostics follow the client's logging level. Set `MSSQL_USAGE_LOG=false` to disable the usage stream.

```json
{"level":"INFO","msg":"tool call","component":"usage","session_id":"573403616c10c8bd","call_id":1,"tool":"query_database","method":"tools/call","status":"success","elapsed_ms":42,"response_bytes":1234,"text_bytes":1000,"structured_bytes":234,"rows":500,"row_truncated":true,"cells_truncated":false,"response_truncated":false,"read_only":true}
```

This is what makes "bytes per task" and "calls per task" measurable instead of estimated. No tool result changes.

## Layout

```
cmd/mcp-go-mssql/       MCP server
docs/                   agent contract
examples/claude-code/   CLI
test/                   connection check and security tests
scripts/                build and diagnostic scripts
website/                documentation site (Astro Starlight)
config/                 MCP config templates
.env.example            environment template
```

## Security

The whitelist and read-only guard are defense in depth. The control you can rely on is a least-privilege SQL login. Do not commit `.env` or real credentials. Report vulnerabilities via [SECURITY.md](SECURITY.md).

## License

MIT. See [LICENSE](LICENSE).

## Español

Documentación en español: [mcp-go-mssql.scopweb.com](https://mcp-go-mssql.scopweb.com).

Servidor MCP y CLI en Go para Microsoft SQL Server. El modo por defecto es solo lectura absoluto: ninguna whitelist habilita escrituras mientras `MSSQL_READ_ONLY=true`. La instalación, las variables y el modo dinámico están en el sitio de documentación.
