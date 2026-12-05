# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

This is a **secure** Go-based solution that provides MSSQL database connectivity for critical data environments in two ways:

1. **MCP Server** (`cmd/mcp-go-mssql/`): For Claude Desktop integration via Model Context Protocol
2. **CLI Tool** (`examples/claude-code/db-connector.go`): For Claude Code direct database access

Both implementations serve as hardened bridges to Microsoft SQL Server databases, with comprehensive security features including TLS encryption, input validation, and connection pooling.

## Architecture

The codebase implements a security-first architecture with these key components:

- **SecurityLogger**: Dedicated security event logging with sanitization
- **MCPServer struct**: Handles secure server instances with input validation and SQL injection protection
- **Connection security**: TLS support and connection timeouts
- **Database security**: Encrypted connections, connection pooling, and prepared statement support

## Security Features

### Database Security
- **Encryption fail-closed in production**: TLS is mandatory in production (encrypt=true, trustservercertificate=false); insecure TLS aborts startup unless explicitly allowed via MSSQL_ALLOW_INSECURE_TLS=true (legacy servers)
- **Connection pooling**: Limited connection counts to prevent resource exhaustion
- **SQL Injection Protection**: Uses prepared statements exclusively - NO dynamic SQL
- **Stacked batches**: Restricted contexts reject concatenated statements with or without `;`
- **Secure error handling**: Generic error messages to clients, detailed logs internally

### Network Security
- **Database TLS encryption**: Enforced in production; relaxable in development mode (MSSQL_ENCRYPT=false) or via explicit opt-in for legacy SQL Server 2000/2008/2012
- **Connection timeouts**: Prevent hanging connections
- **Resource limits**: Connection pooling with limits

### Logging Security
- **Security event logging**: Dedicated security logger for all security events
- **Data sanitization**: Automatic removal of sensitive data from logs
- **Connection tracking**: Log all database connection attempts

## Development Commands

### Initial Setup
```bash
go mod init mcp-go-mssql
go mod tidy
```

### Environment Configuration
```bash
# Copy environment template and configure
cp .env.example .env
# Edit .env with your database credentials

# Load environment variables (Linux/Mac)
source .env

# Windows PowerShell
Get-Content .env | ForEach-Object { 
  $name, $value = $_ -split '=', 2
  [Environment]::SetEnvironmentVariable($name, $value) 
}
```

### Build
```bash
go build ./cmd/mcp-go-mssql
```

### Development Mode
```bash
# Development with detailed errors (env var; config.json no longer used)
DEVELOPER_MODE=true go run ./cmd/mcp-go-mssql

# Production mode (default)
DEVELOPER_MODE=false go run ./cmd/mcp-go-mssql
```

### Production Deployment
```bash
# Build for production
go build -ldflags "-w -s" -o mcp-go-mssql-secure ./cmd/mcp-go-mssql

# Run with production config
./mcp-go-mssql-secure
```

## Secure Configuration

### MCP Protocol Implementation
This server now implements the proper MCP (Model Context Protocol) using stdin/stdout JSON-RPC communication, compatible with Claude Desktop.

### For Claude Desktop Integration
1. Use `config/config.example.json` as template for Claude Desktop configuration
2. **NEVER commit sensitive credentials to version control**
3. Place the compiled `mcp-go-mssql.exe` in the same directory
4. Configuration uses environment variables passed through Claude Desktop MCP settings

### Environment Variables
The server reads database connection from these environment variables. See `.env.example` for complete configuration templates.

**Required Variables:**
- `MSSQL_SERVER`: SQL Server hostname/IP address
- `MSSQL_DATABASE`: Database name to connect to
- `MSSQL_USER`: Username for SQL Server authentication
- `MSSQL_PASSWORD`: Password for SQL Server authentication

**Optional Variables:**
- `MSSQL_PORT`: SQL Server port (defaults to 1433)
- `DEVELOPER_MODE`: Controls error verbosity and certificate validation
  - `"true"`: Development mode with detailed errors and relaxed TLS certificate validation
  - `"false"`: Production mode with generic errors and strict certificate validation
- `MSSQL_READ_ONLY`: Absolute read-only mode (security feature). Default is read-only when unset or empty. Invalid values abort startup
  - `"true"` or unset: Only reads and explicitly allowlisted administrative introspection; no whitelist can enable writes or procedure execution
  - `"false"`: Explicit opt-in for writes. Writes still require `MSSQL_WHITELIST_TABLES`; an empty whitelist permits no modifications in dynamic mode
- `MSSQL_ENCRYPT`: Override TLS encryption setting (only effective when `DEVELOPER_MODE=true`)
  - `"false"`: Disable encryption — **required for SQL Server 2008/2012** which don't support TLS 1.2
  - `"true"`: Force encryption even in dev mode
  - If not set: defaults to `"false"` in dev mode, always `"true"` in production mode
- `MSSQL_ALLOW_INSECURE_TLS`: Explicit escape hatch for insecure TLS **in production** (`DEVELOPER_MODE=false`)
  - By default, production **fails closed**: if a connection string (global `MSSQL_CONNECTION_STRING`, a per-alias `_CONNECTION_STRING`, or a per-alias `_ENCRYPT` override) would disable encryption (`encrypt=false`/`encrypt=disable`) or certificate validation (`trustservercertificate=true`), the server **refuses to start** instead of degrading TLS silently.
  - `"true"`: Intentionally allow those insecure settings in production. The connection proceeds and an auditable `WARN` is logged on every affected connection. This is the sanctioned way to keep **legacy SQL Server 2000/2008/2012** (TLS 1.0 only) working — the exception becomes conscious and greppable instead of accidental.
  - If not set: insecure TLS in production aborts startup.
- `MSSQL_WHITELIST_TABLES`: Comma-separated list of tables/views allowed for modification only when `MSSQL_READ_ONLY=false`
  - Example: `"temp_ai,v_temp_ia"`
  - Ignored as a write grant when `MSSQL_READ_ONLY=true`
  - Only these tables can be modified (INSERT/UPDATE/DELETE/CREATE/DROP) in an explicitly writable context
  - **Schema-qualified matching**: entries are compared schema-qualified. A bare name defaults to the `dbo` schema, so `temp_ai` matches `temp_ai` and `dbo.temp_ai` but **not** `otro_schema.temp_ai` or a database-qualified `otradb.dbo.temp_ai` (those are treated as different objects and blocked). To whitelist a non-`dbo` object, qualify it explicitly (e.g. `app.temp_ai`).
- `MSSQL_AUTH`: Authentication mode
  - `"sql"` (default): SQL Server authentication (requires `MSSQL_USER` + `MSSQL_PASSWORD` + `MSSQL_DATABASE`)
  - `"integrated"` / `"windows"`: Windows Integrated Auth (SSPI); no user/password needed, `MSSQL_DATABASE` optional
  - `"azure"`: not implemented — use `MSSQL_CONNECTION_STRING` instead
- `MSSQL_CONNECTION_STRING`: Full DSN override (URL or ADO form); takes precedence over the individual `MSSQL_*` fields. Required for legacy SQL Server 2000/2008/2012 (TLS 1.0) — use URL form with `encrypt=disable&trustservercertificate=true`. In production it is subject to the fail-closed TLS check (see `MSSQL_ALLOW_INSECURE_TLS`)
- `MSSQL_WHITELIST_PROCEDURES`: Comma-separated list of stored procedures the `execute_procedure` tool may run. If unset, `execute_procedure` is disabled entirely
- `MSSQL_MAX_QUERY_SIZE`: Maximum SQL input size in characters (default `1048576`)
- `MSSQL_DYNAMIC_MODE`: Explicitly enable (`"true"`) or disable (`"false"`) dynamic multi-connection mode. If unset: classic config (`MSSQL_SERVER`/`MSSQL_CONNECTION_STRING`/`MSSQL_DATABASE`) wins; otherwise any `MSSQL_DYNAMIC_*` var auto-enables dynamic mode
- `MSSQL_IGNORE_LOCAL_ENV`: `"true"` disables loading the `.env` file placed next to the executable (isolation for classic instances configured purely via MCP host env)

### Authorization model: where the real boundary lives

**The strongest write control must live in the database, not in this process.** The Go layer validates SQL with regular expressions, and regex cannot cover the whole T-SQL grammar. The whitelist check and the read-only guard are **defense in depth** — valuable, but best-effort by nature. The security boundary you can actually rely on is a **least-privilege SQL login**:

- Grant the login used by the MCP server `SELECT` broadly, and `INSERT`/`UPDATE`/`DELETE` **only** on the specific tables the AI is allowed to modify (ideally dedicated `temp_ai`-style tables).
- With that in place, even if the regex-based extractor is fooled by an exotic construct (`MERGE` variants, `OUTPUT ... INTO`, `SELECT ... INTO`, updatable views, triggers), the database engine itself rejects the write. This also neutralizes the schema/database confusion at the root.
- Treat `MSSQL_READ_ONLY=true` as an absolute process-level write deny. `MSSQL_WHITELIST_TABLES` only applies when read-only is off. Both are a second layer — not the sole line of defense.

**On `confirm_operation` (dynamic mode only — the tool is not exposed in classic mode):** without `MSSQL_APPROVAL_TOKEN`, confirmation is an **accidental-error reducer, not a security barrier.** The same caller that generates a modification can confirm it. When `MSSQL_APPROVAL_TOKEN` is set, and only then, confirmation is **external approval with a shared secret**: the call is rejected unless `token` matches, and the token must live only in the orchestrator's environment. `approval_id` is not that secret; it only stops concurrent writes from overwriting each other. A wrong token does not approve and does not consume the pending request. This still does not replace a least-privilege SQL login. `MSSQL_HIDE_CONFIRM_TOOL` only hides the tool from `tools/list`; it is not the barrier.

**Dynamic Connections (MSSQL_DYNAMIC_*)** — For accessing multiple related databases with a single MCP server load:

**Critical Security Rule**: When using dynamic mode, **never set global `MSSQL_READ_ONLY=false`**. This was the cause of a previous high-severity exposure.

Recommended secure pattern for "One Application + Multiple Related Databases":
- Define only the aliases that belong to that logical application (e.g. `APP_MAIN`, `APP_IDENTITY`, `APP_AUDIT`).
- Set `MSSQL_DYNAMIC_<ALIAS>_READ_ONLY=true` for all production/important databases.
- Use `_READ_ONLY=false` plus `MSSQL_DYNAMIC_<ALIAS>_WHITELIST_TABLES` only on a dedicated writable alias. A whitelist does nothing while `_READ_ONLY=true`.
- Create one dedicated "AI work" database/alias with very strict whitelist for any write operations the AI needs.

**Per-alias env vars** (all optional; secure defaults applied when omitted):
- `MSSQL_DYNAMIC_<ALIAS>_SERVER` — hostname/IP
- `MSSQL_DYNAMIC_<ALIAS>_PORT` — port (default `1433`)
- `MSSQL_DYNAMIC_<ALIAS>_DATABASE` — database name
- `MSSQL_DYNAMIC_<ALIAS>_USER` / `_PASSWORD` — credentials
- `MSSQL_DYNAMIC_<ALIAS>_ENCRYPT` — `true` / `false` / `disable` (overrides the per-alias default derived from global `DEVELOPER_MODE`)
- `MSSQL_DYNAMIC_<ALIAS>_CONNECTION_STRING` — full DSN override (URL or ADO form); takes precedence over the per-alias fields above. **Required for SQL Server 2000/2008/2012** instances that only negotiate TLS 1.0, since modern Go runtimes reject that protocol. The proven URL-form workaround is `sqlserver://USER:PASS@HOST:1433?database=DB&encrypt=disable&trustservercertificate=true`.
- `MSSQL_DYNAMIC_<ALIAS>_READ_ONLY` — `true` (default, safe) / `false`
- `MSSQL_DYNAMIC_<ALIAS>_WHITELIST_TABLES` — comma-separated allowlist of tables the alias may modify. Enforced **even when `_READ_ONLY=false`**: a writable alias without a whitelist allows no modifications at all (secure default); with a whitelist, modifications require `confirm_operation` first
- Extra guards: `execute_procedure` is **blocked whenever READ_ONLY=true** (classic or dynamic) and requires confirmation on writable dynamic aliases; a pending `confirm_operation` is bound to the alias **and the exact SQL hash**, expires in 90 seconds, and is one-shot. Concatenated batches (with or without `;`) are rejected in restricted contexts.

Full recommended configuration and best practices: see the guide  
`website/src/content/docs/guias/modo-dinamico-una-aplicacion-varias-bases.md` (and English version).

**Configuration Examples:**
```bash
# Production Azure SQL (RECOMMENDED for AI assistants)
MSSQL_SERVER=prod-server.database.windows.net
MSSQL_DATABASE=ProductionDB
MSSQL_USER=prod_user@prod-server
MSSQL_PASSWORD=your_password
DEVELOPER_MODE=false
MSSQL_READ_ONLY=true
# Absolute read-only: SELECT and schema introspection only. Whitelist cannot enable writes.

# Production with Full Read-Only (No modifications)
MSSQL_SERVER=prod-server.database.windows.net
MSSQL_DATABASE=ProductionDB
MSSQL_USER=prod_user@prod-server
MSSQL_PASSWORD=your_password
DEVELOPER_MODE=false
MSSQL_READ_ONLY=true
# Absolute read-only. Do not add a whitelist expecting it to allow writes.

# Local Development (Full Access)
MSSQL_SERVER=localhost
MSSQL_DATABASE=DevDB
MSSQL_USER=dev_user
MSSQL_PASSWORD=dev_password
DEVELOPER_MODE=true
MSSQL_READ_ONLY=false
# Full access for development

# Legacy SQL Server 2008/2012 with Windows Integrated Auth
MSSQL_SERVER=legacy-server
MSSQL_DATABASE=LegacyDB
MSSQL_AUTH=integrated
DEVELOPER_MODE=true
MSSQL_ENCRYPT=false
# No user/password needed — uses Windows credentials
# MSSQL_ENCRYPT=false is required because SQL 2008 doesn't support TLS 1.2

# Secure Dynamic Mode - One Application, Multiple Related Databases (RECOMMENDED pattern)
MSSQL_DYNAMIC_MODE=true
DEVELOPER_MODE=false

# All real production/important DBs → read only
MSSQL_DYNAMIC_APP_MAIN_READ_ONLY=true
MSSQL_DYNAMIC_APP_IDENTITY_READ_ONLY=true
MSSQL_DYNAMIC_APP_AUDIT_READ_ONLY=true

# Only one controlled alias for AI write operations (with strict whitelist)
MSSQL_DYNAMIC_APP_AIWORK_SERVER=devsql01.local
MSSQL_DYNAMIC_APP_AIWORK_DATABASE=AI_WorkArea
MSSQL_DYNAMIC_APP_AIWORK_USER=ai_limited_writer
MSSQL_DYNAMIC_APP_AIWORK_PASSWORD=...
MSSQL_DYNAMIC_APP_AIWORK_READ_ONLY=false
MSSQL_DYNAMIC_APP_AIWORK_WHITELIST_TABLES=ai_temp_tasks,ai_results,ai_audit

# Legacy SQL Server 2000/2008/2012 in dynamic mode
# These servers only negotiate TLS 1.0, which modern Go refuses. Use the
# _CONNECTION_STRING override in URL form (encrypt=disable) for each affected alias.
# In production (DEVELOPER_MODE=false) the insecure TLS now fails closed, so you
# must explicitly opt in with MSSQL_ALLOW_INSECURE_TLS=true to allow it.
MSSQL_ALLOW_INSECURE_TLS=true
MSSQL_DYNAMIC_LEGACY_READ_ONLY=true
MSSQL_DYNAMIC_LEGACY_CONNECTION_STRING=sqlserver://USER:PASS@legacy-sql2000.local:1433?database=LegacyDB&encrypt=disable&trustservercertificate=true
```

### TLS Certificate Handling
- **Production Mode** (`DEVELOPER_MODE=false`): Requires valid, trusted TLS certificates; insecure TLS settings fail closed at startup unless `MSSQL_ALLOW_INSECURE_TLS=true` is set
- **Development Mode** (`DEVELOPER_MODE=true`): Allows self-signed or untrusted certificates and defaults to `encrypt=false` for local/legacy instances (override with `MSSQL_ENCRYPT=true`)
- **Legacy servers (2000/2008/2012, TLS 1.0 only)**: use `MSSQL_CONNECTION_STRING` / per-alias `_CONNECTION_STRING` with `encrypt=disable` — in production this requires the explicit `MSSQL_ALLOW_INSECURE_TLS=true` opt-in

### Claude Desktop Configuration Example:
```json
{
  "mcpServers": {
    "production-db-ai-safe": {
      "command": "mcp-go-mssql.exe",
      "args": [],
      "env": {
        "MSSQL_SERVER": "your-server.database.windows.net",
        "MSSQL_DATABASE": "YourDatabase",
        "MSSQL_USER": "your_user",
        "MSSQL_PASSWORD": "your_password",
        "MSSQL_PORT": "1433",
        "DEVELOPER_MODE": "false",
        "MSSQL_READ_ONLY": "true",
        "MSSQL_WHITELIST_TABLES": "temp_ai,v_temp_ia"
      }
    },
    "production-db-readonly": {
      "command": "mcp-go-mssql.exe",
      "args": [],
      "env": {
        "MSSQL_SERVER": "your-server.database.windows.net",
        "MSSQL_DATABASE": "YourDatabase",
        "MSSQL_USER": "readonly_user",
        "MSSQL_PASSWORD": "readonly_password",
        "MSSQL_PORT": "1433",
        "DEVELOPER_MODE": "false",
        "MSSQL_READ_ONLY": "true"
      }
    },
    "dev-db": {
      "command": "mcp-go-mssql.exe",
      "args": [],
      "env": {
        "MSSQL_SERVER": "dev-server.local",
        "MSSQL_DATABASE": "DevDatabase",
        "MSSQL_USER": "dev_user",
        "MSSQL_PASSWORD": "dev_password",
        "MSSQL_PORT": "1433",
        "DEVELOPER_MODE": "true",
        "MSSQL_READ_ONLY": "false"
      }
    }
  }
}
```

### Diagnostic wrappers in read-only mode

When `MSSQL_READ_ONLY=true`, the **only** multi-statement pattern the
`query_database` tool accepts is `SET STATISTICS (TIME|IO) (ON|OFF); <single read-only statement>; [SET STATISTICS (TIME|IO) (ON|OFF);]`. This is a strict regular-language match (`statistics_wrapper.go`):

- The wrapper can have at most one leading and one trailing
  `SET STATISTICS TIME/IO ON/OFF` token of each kind.
- The base statement must itself be a single statement (no internal
  `;` separators).
- The base statement is recursively validated against the existing
  read-only + whitelist checks, so a wrapper around a `DELETE` is
  still rejected.
- Empty statements between the wrapper tokens (`SET ... ON; ; SET ... OFF;`)
  are rejected.
- Any other multi-statement form (`SELECT 1; DELETE FROM prod`,
  `PRINT 'x'; SELECT 1`, `EXEC sp_x; SELECT 1`) is still rejected
  by the `hasMultipleStatements` check.

Captured informational messages (e.g. `SQL Server Execution Times: CPU time = X ms, elapsed time = Y ms.`) are delivered via `sqlexp.ReturnMessage` and surfaced in the response under a structured `stats` object (`enabled`, `time_on`, `io_on`, `messages`, `parsed.cpu_time_ms`, `parsed.elapsed_time_ms`, `parsed.logical_reads`, `parsed.physical_reads`, plus per-table breakdown). The connection layer was refactored from `sql.Open("sqlserver", dsn)` to `sql.OpenDB(mssql.NewConnector(dsn))` for this. The CLI (`examples/claude-code/db-connector.go`) is unaffected — wrappers are an MCP-tool concern only.

### Critical Security Parameters:
- `DEVELOPER_MODE`:
  - `"false"` for production: Strict TLS certificate validation, generic error messages
  - `"true"` for development: Allows untrusted certificates, detailed error messages
- **Database Encryption**: TLS enforced in production (`encrypt=true`); development mode defaults to `encrypt=false` (needed for local and legacy SQL Server 2008/2012 instances)
- **Certificate Validation**:
  - Production: `trustservercertificate=false` (requires valid certificates)
  - Development: `trustservercertificate=true` (allows self-signed certificates)
- `MSSQL_READ_ONLY` with `MSSQL_WHITELIST_TABLES`: Granular Permission Control
  - **How it works**: When enabled, the server validates ALL tables referenced in modification queries
  - **Example**: `DELETE temp_ai FROM temp_ai JOIN users` → BLOCKED (users not whitelisted)
  - **Protection against**:
    - Accidental data deletion in production tables
    - SQL injection via JOIN/subquery to non-whitelisted tables
    - Unauthorized data exfiltration through INSERT...SELECT
  - **Recommended setup**: Create dedicated temp tables for AI operations

## Security Best Practices

### Configuration Security
1. **Environment Variables**: Use environment variables for sensitive data (never hardcode credentials)
2. **File Permissions**: 
   - **`.env` files**: Set restrictive permissions (600 on Unix, equivalent on Windows)
   - **Windows**: `icacls .env /inheritance:r /grant:r "%USERNAME%:R"`
   - **Linux/Unix**: `chmod 600 .env`
3. **Git Security**: 
   - ✅ `.env` files are in `.gitignore` 
   - ❌ **NEVER** commit `.env` or `config.json` with real credentials
    - ✅ Only commit `.env.example` and `config/config.example.json` templates
4. **Credential Rotation**: Regularly rotate database passwords
5. **Network Isolation**: Deploy in secure network segments

### Database Security
1. **Least Privilege**: Use database users with minimal required permissions
2. **Connection Limits**: Set appropriate connection pool limits
3. **Audit Logging**: Enable database audit logs
4. **SSL/TLS**: Always use encrypted database connections

### Deployment Security
1. **Binary Security**: Use stripped binaries (`-ldflags "-w -s"`)
2. **Container Security**: Run in non-root containers when containerized
3. **Network Security**: Use firewalls and network segmentation
4. **Monitoring**: Implement security monitoring and alerting

## Dependencies

- `github.com/microsoft/go-mssqldb`: Microsoft SQL Server driver with TLS support
- Go standard library: crypto/tls, context, regexp for security features

## IMPORTANT SECURITY NOTES

⚠️  **This application handles critical database data. Always:**
1. Use TLS for all connections (both client and database)
2. Implement proper firewall rules
3. Monitor security logs regularly
4. Keep dependencies updated
5. Test security configurations before production deployment
6. Use strong authentication credentials
7. Implement network segmentation

## Troubleshooting

### TLS Certificate Issues
If you see errors like "certificate signed by unknown authority":

1. **For Development**: Set `DEVELOPER_MODE=true` to allow self-signed certificates
2. **For Production**: 
   - Install proper SSL certificates on your SQL Server
   - Or configure your certificate authority in the client system
   - Never use `DEVELOPER_MODE=true` in production

### Connection Testing
Use the included test utility:
```bash
cd test
go run test-connection.go
```

### Common Issues
- **"Database not connected"**: Check if environment variables are set correctly
- **TLS handshake failed**: Use `DEVELOPER_MODE=true` for self-signed certificates
- **Login failed**: Verify username/password and SQL Server authentication mode
- **Network error**: Check firewall rules and SQL Server port (default 1433)

## Important Claude Code Instructions

### When a modification is blocked by read-only mode
If an INSERT/UPDATE/DELETE/CREATE/ALTER/DROP is rejected because the active connection (or dynamic alias) is read-only:

1. **DO NOT try to bypass the restriction.** Do not attempt `execute_procedure`, alternative tools, `SET` tricks, or re-framing the statement to slip past the validator. Read-only mode is a deliberate security boundary.
2. **DO NOT suggest elevating permissions** (changing `MSSQL_READ_ONLY`, widening `MSSQL_WHITELIST_TABLES`) unless the user explicitly asks for it.
3. **Instead, present the SQL to the user for manual execution.** Output the complete, ready-to-run statement(s) in a ```sql code block, briefly state that the connection is read-only, and let the user run it themselves in their own client (SSMS, sqlcmd, Azure Data Studio, etc.).

Expected behavior template:
> "Esta conexión está en modo solo lectura, así que no puedo ejecutar la modificación. Aquí tienes el SQL para ejecutarlo manualmente:" followed by the ```sql block.

### Environment Setup for Database Operations
When Claude Code needs to connect to the database:

1. **Check if environment variables are set:**
   ```bash
   echo "Server: $MSSQL_SERVER"
   echo "Database: $MSSQL_DATABASE" 
   echo "User: $MSSQL_USER"
   echo "Password: ${MSSQL_PASSWORD:+***SET***}"
   ```

2. **If not set, guide user to configure `.env`:**
   ```bash
   # Copy template and edit
   cp .env.example .env
   # User should edit .env with their credentials
   source .env  # Load variables
   ```

3. **Use the appropriate tool:**
   - **Connection testing**: `go run test/test-connection.go`
   - **Claude Code operations**: `go run examples/claude-code/db-connector.go [command]`

### Available Claude Code Database Commands
- `go run examples/claude-code/db-connector.go test` - Test connection
- `go run examples/claude-code/db-connector.go info` - Database information  
- `go run examples/claude-code/db-connector.go tables` - List all tables
- `go run examples/claude-code/db-connector.go describe TABLE_NAME` - Table structure
- `go run examples/claude-code/db-connector.go query "SQL_STATEMENT"` - Execute queries
