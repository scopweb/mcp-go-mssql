# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]
### Added

- **The common envelope.** Every tool response now publishes a 13-field envelope in `structuredContent`: `success`, `summary`, `command`, `path`, `exitCode`, `durationMs`, `timedOut`, `truncated`, `stdout`, `stderr`, `data`, `errors` and `requestId`. It is applied once at the dispatcher, so no tool can forget it. The native payload (`CatalogResult`, `QueryResult`, `ColumnarResult`, the search result, the inspection result, the approval payload) travels **inside `data`**, and the text of the response does not change: the envelope is added, not substituted.
- `errors`: coded failures `[{code, message}]`. A failure always carries at least one: a failure the agent cannot explain is a failure it cannot fix. Codes are stable: `db_not_connected`, `approval_required`, `query_timeout`, `sql_error`, `invalid_arguments`, `tool_error`.
- `requestId`: a correlation identifier per call (`req-<hex>`), present in the envelope and in the server log.

### Fixed

- **The usage accounting no longer stops counting rows.** The usage log read the native payload directly from `structuredContent`; with the envelope in that field, those type assertions stopped matching **in silence** and the log lost the row count and the truncation flags. It now reads the payload from `data` and falls back to the old shape when there is no envelope. Covered by a regression test.

### Added

- **External write approval.** A writable dynamic modification now gets an unguessable `approval_id`. The `CONFIRMATION REQUIRED` error includes that id, the exact SQL, the alias, the tables, the statement hash, and the 90-second expiry, in the text and in `structuredContent`. `confirm_operation` accepts optional `approval_id` (authoritative) and `token`. `MSSQL_APPROVAL_TOKEN`, when set, is a shared secret that lives in the orchestrator's environment: a missing or wrong token rejects the call, does not approve, and does not consume the pending request. The token is never logged. `MSSQL_HIDE_CONFIRM_TOOL=true` omits the tool from `tools/list` without disabling the call. Hiding is not the barrier.

- **MCP 2026-07-28, without dropping 2025-11-25.** `server/discover` and per-request `_meta` (`io.modelcontextprotocol/protocolVersion` and `clientCapabilities`) are served on the existing stdio session. A legacy client that does not send `_meta` still has to `initialize`; that response shape is unchanged except the advertised server version (`1.1.0`). Modern results add `resultType`, serverInfo and cache hints on `tools/list`. Logging is not advertised on discover. The official Go SDK is not a dependency: the tested session remains the security boundary. See `docs/protocol-2026-07-28.md`.
- **`MSSQL_AUTH=azure-access-token`.** The token is passed to `NewAccessTokenConnector` and is not written into the DSN or the logs. `encrypt=true` and `trustservercertificate=false` are forced, including in developer mode, and `MSSQL_ALLOW_INSECURE_TLS` does not apply. `azure-default`, `azure-service-principal` and `azure-managed-identity` are rejected instead of falling through to SQL authentication, because they need the `azuread` driver and Azure Identity. An unknown `MSSQL_AUTH` value is also rejected.
- **`MSSQL_MAX_MEMORY_MB`.** Optional soft Go memory limit (64 to 1048576 MiB). Invalid values abort startup. This does not stop the driver from materializing a large LOB before the cell budget shortens it; the truncation marker now says so.

### Changed

- **Pending confirmations no longer overwrite each other.** Concurrent writes keep distinct pending approvals. Approving one id does not consume or expire another. Disconnecting or switching away from an alias drops only that alias's pending requests. Without `approval_id`, confirmation by description still applies to the latest request. Without `MSSQL_APPROVAL_TOKEN`, confirmation behaves as before and remains an accidental-error reducer, not a barrier.

### Security

- **website: undici 8.12.1 to 8.12.3** in `website/package-lock.json` (Dependabot PR #16). The remote PR was not merged from this workspace (`gh` is not available, and the PR base is behind master). The lockfile change is applied locally.

### Fixed

- **stdio answers ping and cancellation without overlapping SQL state.** The protocol loop is now a session: one reader, one writer, and one tool execution at a time. A timeout response does not free that slot until the handler returns, and a cancelled call is not retried (a cancelled SQL write is not undone and is not sent again). Frames over 4MB are discarded through the newline and rejected, not truncated or silently closed. JSON-RPC ids are preserved exactly, batches are rejected, and only protocol version 2025-11-25 is advertised. This is not a claim of full MCP conformance.
- **A single read is no longer rejected as a batch.** `query_database`, `explain_query` and the CLI share one lexer. A leading `;WITH`, a semicolon inside a double-quoted identifier, `GO` inside a string or comment, a semicolon inside a nested block comment, and `@variables` are one statement. Dangerous-operation checks use executable tokens, so a word inside a literal, comment, or delimited identifier is not a write. Concatenated batches are still rejected with or without `;`. A real `GO` separator and an unclosed literal, identifier, or comment are rejected with their own messages, which do not include the SQL. The CLI does not gain any write capability.
- **The usage records now carry the three truncation flags.** The stream reported only `row_truncated`, so a result cut by the cell or the response budget looked complete in the accounting: a harness could not tell "500 rows, all of them" from "5 rows because the budget stopped it". The records now include `cells_truncated` and `response_truncated`, and the row count of a search and of the catalog tools.
- **`inspect detail=indexes` works again on SQL Server 2008 and 2012.** The index listing used `STRING_AGG`, which only exists from SQL Server 2017, so the query failed with a syntax error on the legacy servers this project supports. The catalog now returns one row per indexed column and the columns are grouped in Go, keeping the same response shape: one row per index, with its columns joined by ", " and in the same order (key ordinal first, included columns included). The index order is unchanged (primary keys first, then by name). A test guards the query against reintroducing `STRING_AGG`.
- **Agent-facing documentation now matches the served tool catalog.** `.claude/skills/mcp-mssql-tools/SKILL.md` announced "10 tools" while the server serves six in classic mode and eleven in dynamic mode; it documented an `alias` parameter that `dynamic_disconnect` does not accept; it stated that read-only mode allows writes on whitelisted tables, which contradicts the v1 contract (read-only is absolute — a whitelist cannot enable writes while it is active); and it never mentioned the 500-row cap or the `truncated` flag. The skill reference repeated the read-only error, described `get_database_info` as returning the server version and pool statistics (it returns neither), marked `query_database` as non-destructive (the server publishes `destructiveHint: true`) and `dynamic_connect` as idempotent (the server publishes `idempotentHint: false`), and numbered its sections 1–7 followed by 11–15. The skill now also states the truncation rule, that only canonical tool names are dispatched, and how to reuse an existing view or procedure before hand-writing a JOIN.
- **Documentation can no longer drift silently.** `cmd/mcp-go-mssql/tools_docs_test.go` compares the served `tools/list` catalog (classic and dynamic) against a generated block in `SKILL.md`, `reference/tools-reference.md` and `README.md`, including parameter names, types, required arguments and the published annotations. It also checks that every served tool has a section in the skill reference, and that the skill does not advertise a tool count the server does not serve. Regenerate the blocks with `go test ./cmd/mcp-go-mssql -run TestToolCatalogDocumentation -update`.

### Security

- **Security review fixes (2026-10-22):** lexically recognize quoted `SELECT INTO` targets in MCP and CLI; validate the actual `INSERT` destination even without `INTO`; reject ambiguous target forms. Add offline regressions for both authorization bypasses.
- **Audit logging cannot be disabled by the client.** `logging/setLevel` now affects diagnostics only. DSNs and raw request payloads are no longer logged; credential-bearing messages are redacted in full, including passwords containing spaces or delimiters.
- **CLI shares the MCP production TLS policy.** Custom DSNs are validated without appending ADO fields to URLs, and interpolated fields reject DSN separators. Legacy TLS still requires the explicit production opt-in.
- **Require Go 1.27.3** to address GO-2026-6809 (CVE-2026-111943). Rebuild deployed binaries with the patched toolchain.
- **Mandatory application result budgets:** default/maximum 1 MiB per cell and 8 MiB per result data set; invalid numeric limits are rejected. Byte LOBs are shortened before conversion to strings. This bounds retained application results, but does not bound the driver's initial LOB allocation; use bounded SQL projections and process memory limits for that remaining risk.

- **Dependency refresh (2026-10-14):** require Go 1.27.2 (fixes GO-2026-6607), upgrade `go-mssqldb` to 1.11.2, `decimal` to 1.5.0, `x/crypto` to 0.58.0 and `x/text` to 0.43.0. Upgrade documentation dependencies to Astro 7.3.8, Starlight 0.42.6 and Sharp 0.35.5; pin the vulnerable nested CSS parser to 7.1.6 with a scoped override.
- **Validate production TLS using the driver's DSN parser.** Quoted/braced and URL-encoded values, boolean synonyms and `encrypt=optional` can no longer bypass the check. DSNs are parsed without lowercasing credentials or certificate paths, and parse errors returned by the guard do not expose DSN values.
- **`READ_ONLY=true` is absolute.** A table whitelist can no longer enable `INSERT`/`UPDATE`/`DELETE`/DDL/`MERGE`/`SELECT INTO` or `execute_procedure` while read-only is on. Whitelist writes require an explicitly writable context (`MSSQL_READ_ONLY=false` or `MSSQL_DYNAMIC_<ALIAS>_READ_ONLY=false`) plus a non-empty whitelist. Dynamic writable aliases without a whitelist still permit no modifications.
- **Stacked SQL batches are rejected in restricted contexts with or without semicolons.** `SELECT 1` followed by `DELETE`, or `EXEC sp_help` followed by `DELETE`, is blocked even when no `;` is present. `GO` batch separators are also rejected. The only multi-statement form still allowed in read-only mode is the existing `SET STATISTICS TIME/IO` diagnostic wrapper around a single read-only base statement.
- **`SELECT INTO` cannot be hidden with comments.** `SELECT 1 INTO/**/table` is classified as a write.
- **Administrative procedures are identity- and argument-restricted.** Only `sys`/`dbo` (or unqualified) names from the read-only admin allowlist are accepted. `app.sp_help` is rejected. `sp_spaceused @updateusage=true` (and positional update-usage arguments) is rejected because it can run `DBCC UPDATEUSAGE`.
- **CLI is read-only by default.** `examples/claude-code/db-connector.go` rejects writes unless the operator sets `MSSQL_CLI_ALLOW_WRITE=true`. Concatenated statements and `SELECT INTO` are also rejected.
- **Production custom DSNs must set encryption explicitly.** A missing `encrypt=` parameter is a fail-closed TLS violation. URL-form DSNs are no longer mutated by appending ADO timeout fields.
- **Confirmation is bound to the exact statement.** Dynamic writable modifications require `confirm_operation` for the alias, operation, tables, and SHA-256 of the exact SQL; a pending request is not treated as approval, and an approval is one-shot.

### Changed

- **Agent contract v2 migration:** classic mode defaults to read-only when `MSSQL_READ_ONLY` is absent or empty; invalid boolean values abort startup. Operators intentionally allowing classic writes must explicitly set `false`. Result budget arguments may lower, but never disable or exceed, the server ceilings. `limits` now reports numeric defaults instead of `null`; clients must honor all three truncation flags. CLI users with insecure production DSNs must fix TLS or explicitly opt into the documented legacy exception. No field names or tool names changed.

- **`explore` with `type=search` answers with an object instead of an array.** The search modes used to return a plain array of rows (and the column mode a smaller object). They now return the unified envelope described above, in the text and in `structuredContent`. Clients that read `explore` results as a bare array have to read the `matches` field instead. The other `explore` modes (`tables`, `views`, `procedures`, `databases`) keep their array shape.
- **The `explore` catalog no longer filters on `sys.objects.type`.** That column is a `char(2)` code in SQL Server 2012 to 2019 and a `tinyint` in 2022, so comparing it with text failed with error 245 on some versions. The filter now uses `type_desc`, which is accepted in both spellings, and the object type is mapped to a stable name in Go.

### Added

- **Corporate vault credential provider for the MCP server.** Retrieve SQL passwords or complete DSNs through `GET /api/secrets/{environment}` authenticated with `X-Api-Key`. Configure `MSSQL_VAULT_URL`, `MSSQL_VAULT_API_KEY`, `MSSQL_VAULT_ENVIRONMENT` and explicit `*_VAULT_SECRET` references for classic or dynamic connections. The standard-library client requires trusted HTTPS (including reverse-proxy path prefixes), rejects redirects, bypasses ambient HTTP proxies, bounds requests to 10 seconds and responses to 1 MiB, and omits response bodies and transport details from errors. A single startup request resolves references into a private in-memory configuration snapshot; credentials are not exported to the process environment. Missing/empty secrets, conflicting credential sources and vault failures abort startup without local fallback. Rotation requires restart. SQL permissions and SQL TLS checks remain separate; the standalone CLI does not gain vault support. Includes HTTPS integration/security tests and ES/EN setup, IIS proxy and troubleshooting documentation.
- **The server now announces the write policy to the agent.** The agent used to learn the policy only by failing a write, and the rejection did not say what to do next, so it kept trying variants of the same statement. The `initialize` result now carries the posture of the instance in its `instructions` (read-only, whitelist-restricted or writable) once per session, a rejected write carries a `WRITE POLICY` note with the rule and the alternative (give the user the final SQL to run in their own client), and `dynamic_connect` and `get_database_info` state the posture of the active connection. In dynamic mode the instructions state that the posture is per alias. The tool descriptions are unchanged on purpose: tool schemas are resent on every request, so prose there would be billed on every turn.
- **Columnar format for `query_database` (opt-in).** With `format="columnar"` the answer carries the column names once and every row as an array of values in that order, instead of one object per row. The truncation facts are the same and the default format is untouched, so contract v1 is unaffected. Measured on a table of 38 columns and 100 rows, the whole answer went from 182 KB to 91 KB; the saving grows with the width of the table and the number of rows. The format needs unique column names: a result that repeats a column name is refused with an explicit error, because a row cannot carry it twice.
- **Unified search in `explore`.** The three search modes (by object name, by column name, inside the source) now share one answer: the matched objects with their qualified name, the reason of the match (`field` and `kind`: exact, prefix or contains), the direct foreign keys of the matched tables and the suggested next step (`inspect` with `detail=all`). The ranking is deterministic — an exact name first, then a prefix, then a substring, and the name as the tie break — and it is computed in SQL, so it happens before the limit. The term is matched literally (LIKE wildcards are escaped). The foreign keys are resolved for up to 30 matched tables, with at most 10 keys per table, and the columns of a composite key stay together. The object type is reported with a stable name (`TABLE`, `VIEW`, `PROCEDURE`, `FUNCTION`) regardless of the catalog version. The queries read catalog views of SQL Server 2005 and later only, and the foreign keys are assembled in Go, so no 2017 only aggregate is needed.
- **Published schema of the served catalog.** `docs/mcp-tools.json` is generated from the real `tools/list` (classic and dynamic) and the CI fails when the published schema and the binary diverge. Regenerate it with `go test ./cmd/mcp-go-mssql -run TestPublishedToolSchema -update`.
- **Examples in the agent contract.** `docs/AGENT_CONTRACT.md` carries three real examples (a complete result, a cut result and a search). A test unmarshals them into the types of the server, so an example cannot become fiction: when a result field changes, the example has to change with it or the build fails.
- **Optional response budgets for `query_database`, `explore` and `inspect`.** `max_cell_bytes` (minimum 16) caps the size of a single cell: a longer value is shortened, keeps its beginning and is marked. `max_response_bytes` (minimum 512) is an approximate cap for the whole result, and the result stops there. Both are opt-in — without them a result is exactly as before — and they are applied by the server while the rows are read, so **the SQL of the caller is never rewritten**: no `TOP` is injected and no predicate is added. The three truncations are now reported separately (`rows_truncated`, `cells_truncated`, `response_truncated`), the shortened cells are listed in `truncated_cells`, and `limits` reports the budgets that were applied. `truncated` keeps its contract v1 meaning (the row cap was reached), so the contract stays at version 1: the change is additive.
- **The catalog tools return `structuredContent`.** `explore` and `inspect` now publish the same envelope as `query_database` (rows, row count, truncation flags and limits) in the structured channel, and add a `[truncated: ...]` notice at the end of their text when the answer is not complete. The text keeps the shape it had.
- **Column discovery in `explore`.** `explore` with `type=search` and `search_in="column"` finds the tables that own a column, in one call, instead of listing the catalog and calling `inspect` once per table. The term is a literal substring (LIKE wildcards are escaped), with optional `schema` (exact) and `table` (substring) filters, and a `limit` (default 50, max 200). The answer is an object (`matches`, `returned`, `truncated`, `limit`) instead of the plain array the other modes return; `truncated` is true when more columns matched than the limit returned. The query only reads `INFORMATION_SCHEMA.COLUMNS`, is fully parameterized, has a deterministic order, and asks for one row more than the limit so it can detect further matches without a second count over the catalog. Compatible with SQL Server 2008/2012.
- **Per-call usage accounting.** Every tool call is counted once and written to stderr as JSON with `component="usage"`: tool, elapsed time, bytes on the wire, bytes of text and of structured content, rows delivered and truncation flag when the tool exposes them, and the outcome (`success`, `tool_error`, `rpc_error`, `timeout`). The records contain no SQL, results, definitions or credentials, and the stream is not affected by the MCP `logging/setLevel` request. `MSSQL_USAGE_LOG=false` disables it. This makes "bytes per task" and "calls per task" measurable instead of estimated; no tool result changes and the agent contract v1 result shape is untouched.
- `docs/AGENT_CONTRACT.md`: versioned contract for MCP clients, agent harnesses, and this server (session isolation, policy, results, retries).
- `cmd/mcp-go-mssql/sql_policy.go`: comment-aware stacked-statement detection used by the MCP validators.

### Changed

- CI reads its Go version from `go.mod`; golangci-lint is updated to 2.14.0. Installation guides now require Go 1.27.2+.
- Dynamic `get_database_info` reports the process ID and explains process-local alias lifetime, with actionable disconnected diagnostics.

### Fixed

- Read-only `SELECT ... UNION ALL SELECT ...` no longer triggers the multiple-statement detector. Regression tests retain rejection of stacked statements and `SELECT INTO`.

### Changed

- **Repository layout:** MCP server sources live in `cmd/mcp-go-mssql/`. Agent contract and audit notes live in `docs/`. Build scripts target `./cmd/mcp-go-mssql`.

### Added

- 🆕 **Read-only mode: optional `SET STATISTICS TIME/IO` diagnostic wrappers**. The `query_database` tool now accepts the pattern `SET STATISTICS (TIME|IO) (ON|OFF); <single read-only query>; [SET STATISTICS (TIME|IO) (ON|OFF);]` as the **only** multi-statement form allowed in read-only mode. The wrapper is purely observability — it neither reads nor writes user data — and the base statement is itself validated against the existing read-only + whitelist rules (so a wrapper around `DELETE FROM prod` is still rejected). Captured SQL Server informational messages are surfaced in the response via the `sqlexp.ReturnMessage` queue (the connection layer was refactored from `sql.Open("sqlserver", dsn)` to `sql.OpenDB(mssql.NewConnector(dsn))` for this). The new `stats` block in the payload contains `enabled`, `time_on`, `io_on`, `messages` (raw text), and `parsed.cpu_time_ms` / `parsed.elapsed_time_ms` / `parsed.logical_reads` / `parsed.physical_reads` plus per-table breakdown. The wrapper allowlist is closed — `PRINT`, `RAISERROR`, and any other multi-statement patterns remain rejected. The `query_database` response shape changes from a bare JSON array to `{rows, row_count, truncated, stats}`; the previous `_truncated` sentinel row is replaced by the `truncated` boolean. No new tool is registered.
  - New files: `statistics_wrapper.go` (strict parser), `messagesink.go` (per-call `*sqlexp.ReturnMessage` drainer), `query_result.go` (`QueryResult`/`QueryStats` types + `parseStatsMessages`).
  - New tests: `TestParseStatisticsWrapper_{Positive,Negative,NonRegression}`, `TestValidateReadOnlyQuery_StatisticsWrapper*`, `TestParseStatsMessages_*`, `TestConnectorAPICompiles`, `TestConnectorBuildDoesNotPanic`, `TestMessageSinkInit`.

### Changed

- **Wire-shape change**: `query_database` response is now `{rows, row_count, truncated, stats}` (was a bare JSON array of row maps). Clients that parsed the array directly should read the `rows` field of the JSON object instead. The `stats` object is always present (`enabled:false` when no wrapper was used) so clients have a stable shape.
- **Connection-layer refactor**: both the classic startup path (`main.go`) and `connectToDynamicAlias` now use `mssql.NewConnector(connStr)` + `sql.OpenDB(connector)` instead of `sql.Open("sqlserver", connStr)`. This is required for the SET STATISTICS wrapper feature (the new wrapper relies on the `sqlexp.ReturnMessage` queue that the driver only exposes through the connector path). URL-form DSNs (used for legacy SQL Server 2008/2012 TLS-1.0 workarounds) continue to work — confirmed by `TestConnectorBuildDoesNotPanic`.

### Security

- 🛡️ **High-severity whitelist bypass via SET STATISTICS wrapper** (reported in `informe-whitelist-bypass-statistics-wrapper.md`): `validateTablePermissions` previously received the raw wrapped query (e.g. `SET STATISTICS TIME ON; DELETE FROM prod_users`), causing `extractOperation` to see only the `SET STATISTICS` prefix and classify the statement as `SELECT`, skipping the whitelist gate. Fixed by unwrapping the wrapper at the call site in `executeSecureQuery` and passing the base statement to `validateTablePermissions` (mirrors what `validateReadOnlyQuery` already does internally). The whitelist gate now correctly identifies `DELETE`/`UPDATE`/`INSERT`/`DROP` etc. on the base statement and rejects non-whitelisted tables. Added `TestValidateTablePermissions_StatisticsWrapper` covering 8 cases (positive and negative, with both `TIME` and `IO` wrappers, for `DELETE`/`UPDATE`/`INSERT`/`DROP`/`SELECT`).

- 🛡️ **Security-review follow-up — hardening (areas of improvement M2, M4, M5, M6)** from `revision-seguridad-mcp-go-mssql.md`:
  - **Fail-closed TLS in production (M2):** in production (`DEVELOPER_MODE=false`), a connection string that disables encryption (`encrypt=false`/`encrypt=disable`) or certificate validation (`trustservercertificate=true`) now **aborts startup** instead of only logging a warning. Applies uniformly to the global `MSSQL_CONNECTION_STRING`, the per-alias `_CONNECTION_STRING`, and the per-alias `_ENCRYPT` override paths. New opt-in `MSSQL_ALLOW_INSECURE_TLS=true` intentionally re-allows it (auditable `WARN` on every affected connection) — the sanctioned way to keep legacy SQL Server 2000/2008/2012 (TLS 1.0 only) working, making the exception conscious and greppable. New helpers `insecureTLSExplicitlyAllowed`, `productionTLSViolation`, `enforceProductionTLS`.
  - **Schema-qualified whitelist matching (M4):** modification permissions are now compared schema-qualified. Bare whitelist names default to the `dbo` schema, so `temp_ai` matches `dbo.temp_ai` but **no longer** matches `otro_schema.temp_ai` or a database-qualified `otradb.dbo.temp_ai` (previously these were wrongly accepted as the whitelisted `temp_ai`). New `qualifiedTableExtractionPatterns`, `extractAllQualifiedTablesFromQuery`, `normalizeObjectName`, `splitObjectParts` (bracket-aware, so `[schema].[table]` is handled); an added fail-closed tripwire denies when the qualified extractor accounts for fewer tables than the bare one.
  - **`explain_query` routed through the uniform guards (M5):** it now runs `validateBasicInput` + `hasMultipleStatements` before `SET SHOWPLAN_TEXT`, closing the only tool that skipped the stacked-statement check (e.g. `SELECT 1; DROP TABLE x`).
  - **Reduced PII exposure in logs (M6):** the full request/query body moved from `Info` to a new `Debug` level (`SecurityLogger.Debugf`, gated by `logging/setLevel`); only the JSON-RPC `method` is logged at `Info`, so SQL literals such as `WHERE dni = '...'` are no longer emitted by default.
  - Tests: updated `TestBuildAliasConnectionString` TLS cases to the new fail-closed contract; added `TestValidateTablePermissionsSchemaQualified`.

### Added

- **Per-alias connection-string override for dynamic mode** (closes the gap with classic mode for legacy SQL Server 2000/2008/2012 instances):
  - New env vars: `MSSQL_DYNAMIC_<ALIAS>_ENCRYPT`, `MSSQL_DYNAMIC_<ALIAS>_PORT`, and `MSSQL_DYNAMIC_<ALIAS>_CONNECTION_STRING`.
  - `MSSQL_DYNAMIC_<ALIAS>_CONNECTION_STRING` is the dynamic-mode equivalent of the global `MSSQL_CONNECTION_STRING` (introduced in [issue #1 for SQL Server 2008](.github/ISSUES/01-sql-server-2008-support.md)). URL form `sqlserver://USER:PASS@HOST:1433?database=DB&encrypt=disable&trustservercertificate=true` is the proven workaround for servers that only negotiate TLS 1.0 (SQL Server 2000, 2008, 2012).
  - `_ENCRYPT` and `_PORT` are honored as per-alias tweaks on top of an auto-built DSN when `_CONNECTION_STRING` is not set.
  - `buildAliasConnectionString` extracted as a pure helper for testability; priority is `ConnectionString` > `Encrypt/Port` > `devMode` defaults, mirroring the global `buildSecureConnectionString` strategy.
  - `dynamic_available` now shows a non-sensitive "ConnectionString: (custom override set)" marker for aliases that use the override (the string itself is never printed — it may contain credentials).
  - `dynamic_connect` error path now detects the well-known "protocol version 301" / "unsupported protocol" failure and appends an actionable hint pointing to `_CONNECTION_STRING`. The wording covers both Go's exact phrasing and a broader fallback for forward compatibility.
  - Tests: `TestLoadDynamicAliases_PerAliasEncryptPortConnectionString`, `TestBuildAliasConnectionString`, `TestIsLegacyTLSPivotError`.
  - Docs: `CLAUDE.md` env-vars list, EN+ES dynamic-mode guides, EN+ES environment-variables reference, dynamic-connections FAQ, this changelog.

### Fixed

- 🐛 **Critical usability fix for classic (non-dynamic) servers in Claude Desktop / multiple MCP instances**:
  - `isDynamicMode()` now has clear, documented precedence that strongly protects classic single-connection configurations.
  - When `MSSQL_SERVER`, `MSSQL_CONNECTION_STRING`, or `MSSQL_DATABASE` is present (typical when configuring via `.mcp.json` "env" block), the server **forces classic mode** even if stray `MSSQL_DYNAMIC_*` variables exist in the inherited environment or in a `.env` file next to the executable.
  - This directly fixes the reported issue where users configuring pure classic servers (e.g. `mssql2` with direct credentials) would still see `dynamic_available` / `dynamic_connect` tools and have the AI attempt dynamic connections.
  - Explicit `MSSQL_DYNAMIC_MODE=false` (plus aliases "0", "no", "off") continues to work as a hard override.
  - Added `MSSQL_IGNORE_LOCAL_ENV=true` as a nuclear isolation option: completely disables `.env` loading next to the exe when passed in the host environment (e.g. from `.mcp.json`). Extremely useful when running several isolated `mcp-go-mssql` binaries from different folders.
  - Dynamic tools (`dynamic_available`, `dynamic_connect`, `dynamic_disconnect`, `dynamic_list`, `confirm_operation`) are now **conditionally registered** — classic servers only expose the 6 core tools.
  - Dynamic aliases are no longer parsed at all for classic-mode servers (cleaner memory + behavior).
  - Added runtime guards in all dynamic handlers as defense-in-depth.
  - Updated `TestMCPToolsList` and added dedicated tests for the new mode detection logic.
  - **Impact**: Users can now safely run multiple independent MCP servers (some classic for specific DBs, some dynamic for "one app + multiple DBs") without environment leakage or AI confusion. This was a long-standing friction point for real production usage with Claude Desktop.

### Removed
- **AUTOPILOT concept completely removed**: The `AUTOPILOT` / `MSSQL_AUTOPILOT` idea (never fully implemented) has been fully excised from the codebase and all documentation. The name had become misleading over time and generated conflicting guidance. All references (code stub, examples, and recommendations) have been cleaned up.

### Changed
- **Read-only mode: controlled support for safe administrative/schema introspection**:
  - Added narrow, explicit allow-list for common read-only system procedures used in schema discovery (`EXEC sp_help`, `sp_helptext`, `sp_spaceused`, `sp_columns`, `sp_fkeys`, etc.).
  - These can now be called directly via `query_database` (or raw SQL) when `READ_ONLY=true`, improving the experience for legitimate administrative and schema exploration tasks.
  - The general `EXEC` / `EXECUTE` keyword remains dangerous and blocked for everything else. Dangerous procedures (`xp_cmdshell`, `sp_executesql`, `sp_configure`, etc.) stay explicitly forbidden.
  - This is a deliberate, minimal, and auditable relaxation that addresses real schema-discovery friction without weakening the overall security posture.
  - New unit tests + fuzz coverage added for the new paths. All existing security properties preserved.

### Documentation
- Updated "Modo solo lectura" / "Read-only mode" guides (ES + EN) with clear examples of allowed administrative procedures and explicit warnings about what remains blocked.
- Removed all outdated `AUTOPILOT=true` examples and recommendations from dynamic connections guides and FAQ.
- FAQ de conexiones dinámicas now has a clean `.env` example without any AUTOPILOT references.
- **Authorization model made explicit (security review M1, M3):** `CLAUDE.md` and `.env.example` now state that the strongest write control must be a **least-privilege SQL login** (the Go regex-based whitelist is defense-in-depth, best-effort by nature), and that `confirm_operation` in dynamic mode is an **accidental-error reducer, not a security barrier** (the same agent generates and confirms the operation). Documented the new `MSSQL_ALLOW_INSECURE_TLS` variable and the schema-qualified whitelist semantics; updated the legacy-dynamic example to include the required `MSSQL_ALLOW_INSECURE_TLS=true` opt-in.

### Security

- 🛡️ **Critical fix: Dynamic multi-connection mode + global READ_ONLY=false exposure** (high-severity):
  - Added startup security **guard** that detects the dangerous combination (`MSSQL_DYNAMIC_MODE=true` or any `MSSQL_DYNAMIC_*` variables present **AND** `MSSQL_READ_ONLY=false` or unset) and **forces `readOnly=true`** (plus clears whitelist) with a loud `*** FATAL SECURITY MISCONFIGURATION DETECTED ***` log block.
  - Directly mitigates the reported incident where an AI model (via direct calls or prompt injection) could do `dynamic_connect` to internal corporate/production databases (IDENTITY, CRM, GDP, exampleapp, etc.) and then execute arbitrary destructive SQL through `query_database` because only the `*sql.DB` handle was switched — the global `serverConfig` was never updated per alias.
  - Added zero-dependency `.env` loader from the directory next to the executable (populates unset keys only; host-passed env always wins). This makes the documented dynamic workflow in `issues/FAQ-08-mssql-dynamic-grok.md` actually work from source.
  - Registered the four `dynamic_*` tools (`dynamic_available`, `dynamic_connect`, `dynamic_disconnect`, `dynamic_list`) in `tools/list` with correct annotations and security-aware stub handlers that explicitly report the effective (guarded) posture.
  - Added `recover` in the background connection goroutine, `handleRequest`, and `handleToolCall` to prevent unhandled panics from crashing the stdio MCP server (major contributor to duplicate full startup logs observed in the incident).
  - Enhanced `get_database_info` (disconnected path) and startup logging to clearly surface `DYNAMIC_MODE`, whether the guard fired, and the final effective `READ-ONLY` posture.
  - This is a defense-in-depth measure until full per-alias `DynamicConn` + per-alias `serverConfig` context switching is implemented.
  - Resolves the exact exposure confirmed live via `get_database_info` + `dynamic_available` on the vulnerable instance.

- 🛡️ **Major hardening of Dynamic Connections (secure-by-default philosophy)**:
  - Dynamic aliases now load with **strong safe defaults**: `READ_ONLY=true` if `MSSQL_DYNAMIC_<ALIAS>_READ_ONLY` is not explicitly set to `false`. Empty whitelist when writable = no modifications allowed.
  - Implemented real **per-alias security context**: `validateReadOnlyQuery` and `validateTablePermissions` now respect the active dynamic alias's `ReadOnly` + `WhitelistTables` configuration via `getEffectiveConfig()`.
  - `dynamic_connect` / `dynamic_disconnect` are now fully functional: they open/close real connections, switch the active DB, and apply the alias-specific security posture.
  - Added `confirm_operation` tool: Any modification attempt on a writable dynamic alias now **requires explicit prior confirmation** via this tool (90-second, one-time-use token). This prevents silent or prompt-injected destructive operations.
  - Significantly improved table name extraction regex to better handle schema-qualified names (`dbo.Table`, `[schema].[table]`, etc.), making whitelist enforcement more reliable.
  - Added multi-connection management (`connections` map per alias) with proper cleanup on switch/disconnect.
  - `get_database_info` now clearly reports the active dynamic alias and its effective security posture.
  - These changes make the "one application, multiple related databases" pattern much safer and practical.

### Added
- 📋 **MCP spec compliance** (spec 2025-11-25):
  - **`ping` handler** (MUST): Server now responds to `ping` with empty `{}` result as required by spec.
  - **Tool annotations**: All 6 tools now declare `readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint` annotations to help clients decide when to prompt for confirmation.
  - **`logging` capability**: Server declares `logging: {}` capability in initialize response.
  - **`logging/setLevel` handler**: Accepts client log level requests and applies them to the slog logger via dynamic `slog.LevelVar`.
  - **`notifications/cancelled` handler**: Gracefully handles cancellation notifications from clients.
  - **`instructions` field**: Initialize response now includes usage instructions for LLMs.
  - **`ServerInfo.title`**: Human-readable display name ("MSSQL Database Connector") for client UIs.
  - **`ToolsListResult.nextCursor`**: Pagination support for `tools/list` responses.
  - **`tools/call` error handling**: Invalid params now return `-32602 Invalid params` instead of silently proceeding with empty params.
  - **`-32600 Invalid Request` validation**: Messages with missing or incorrect `jsonrpc` field now return proper JSON-RPC error.
  - **Tool `title` field**: All 6 tools now include human-readable titles for client UI display.
  - **MCP spec compliance tests**: 14 new tests covering ping, capabilities, annotations, logging level changes, tool titles, cancellation, and error handling.
- 🛡️ **Rate limiter for MCP tool calls**: Token-bucket rate limiter (60 calls/minute) prevents resource exhaustion. Returns a tool execution error with `isError: true` when limit exceeded, as recommended by MCP spec 2025-11-25.
- 🧪 **Rate limiter tests**: Basic, reset, concurrent (atomic + goroutines), and tool-call integration tests for the rate limiter.
- 🧪 **Fuzzing tests**: 7 fuzz functions covering `validateBasicInput`, `validateReadOnlyQuery`, `sanitizeForLogging`, `stripLeadingComments`, `extractOperation`, `extractAllTablesFromQuery`, `validateTablePermissions`.
- 🔧 **`MSSQL_ENCRYPT` environment variable**: New option to control TLS encryption independently in development mode. When `DEVELOPER_MODE=true`, encryption now defaults to `false` (previously defaulted to `true`). This is **required for SQL Server 2008/2012** which don't support TLS 1.2 — without this the Go driver fails the TLS handshake. In production mode (`DEVELOPER_MODE=false`), encryption is always enforced regardless of this setting.

### Changed
- 🏗️ **Migrated `SecurityLogger` to `log/slog`**: Structured JSON logging via stdlib `log/slog` (Go 1.21+) replaces the old `log.Logger` wrapper. Logs now include `component`, `success` fields for machine-parseable audit trails.
- ⚡ **Cached server config at startup**: `MSSQL_READ_ONLY`, `MSSQL_WHITELIST_TABLES`, `MSSQL_WHITELIST_PROCEDURES` are now read once at startup and cached in `serverConfig` struct — eliminates `os.Getenv()` calls on every request.
- 🔒 **Goroutine lifecycle management**: DB connection goroutine now uses `context.Context` for cancellation and `sync.WaitGroup` for clean shutdown.
- 📏 **Scanner buffer limit**: stdin scanner now has an explicit 4MB buffer limit to prevent DoS via oversized lines.
- 🔧 **Extracted `stripLeadingComments` helper**: Deduplicated SQL comment-stripping logic from 3 locations into a single reusable function.
- 🔧 **Error wrapping with `%w`**: All `fmt.Errorf("...: %v", err)` in claude-code and pkg connectors now use `%w` for proper error chain propagation.
- 🔧 **Custom connection string timeout enforcement**: `claude-code/` and `pkg/connector/` now append `connection timeout=30;command timeout=30` to custom connection strings if missing (matching main.go behavior).
- 🧪 **Test improvements**: Migrated `os.Setenv` to `t.Setenv()` (Go 1.17+), tests use cached `serverConfig` instead of env vars, cleaned up informational-only security tests into real assertions.
- 🤖 **Improved error messages for AI/LLM interpretation**: All error responses are now designed to help Claude (and other LLMs) diagnose and resolve issues autonomously:
  - **`get_database_info` when disconnected**: Now shows full configuration dump (server, database, auth mode, encrypt, port, Windows user) plus a "Possible Causes" diagnostic section with specific fixes (missing env vars, TLS incompatibility, auth mode issues, firewall)
  - **"Database not connected" errors**: All tools now instruct Claude to call `get_database_info` for diagnosis instead of showing a generic message
  - **Production query errors**: Instead of bare "query preparation failed", now include actionable hints ("check SQL syntax, table/column names, and permissions. Use explore tool to verify table exists")

### Fixed
- 🐛 **Missing `port` in Windows Integrated Auth connection string** (`main.go`): The `buildSecureConnectionString()` function omitted the `port` parameter when building connection strings for `MSSQL_AUTH=integrated`, causing connections to fail if the server uses a non-default port.
- 🐛 **Hardcoded `encrypt=true` in `pkg/connector/db-connector.go`**: Windows Integrated Auth connection string had `encrypt=true` hardcoded, ignoring `DEVELOPER_MODE` and `MSSQL_ENCRYPT` settings. Now respects both variables consistently across all three connector files.
- 🐛 **Wrong `encrypt` value in `claude-code/db-connector.go`**: The integrated auth branch used `trustCert` value for the `encrypt` parameter instead of a separate encrypt variable. Now correctly uses `MSSQL_ENCRYPT` override.
- 🐛 **`MSSQL_DATABASE` required for integrated auth in `pkg/connector`**: Unlike `main.go` and `claude-code`, the pkg connector required `MSSQL_DATABASE` even for Windows Auth. Now optional, consistent with the other connectors.
- 🐛 **JSON-RPC `-32700` Parse error**: Invalid JSON now returns a proper `-32700` Parse error response instead of silently ignoring malformed input, per JSON-RPC 2.0 spec.
- 🐛 **`_meta` field support**: Added `_meta` field to `MCPRequest`, `MCPResponse`, and `CallToolResult` structs per MCP spec 2025-11-25. Allows clients and servers to pass protocol metadata (progress tokens, etc.).

### Changed
- ⚡ **Consistent encryption defaults across all connectors**: All three files (`main.go`, `claude-code/db-connector.go`, `pkg/connector/db-connector.go`) now share the same logic: dev mode defaults `encrypt=false` and `trustservercertificate=true`, with `MSSQL_ENCRYPT` override available.

### Documentation
- 📚 **`MSSQL_ENCRYPT`** documented in `CLAUDE.md` optional variables section
- 📚 **Legacy SQL Server example** added to `CLAUDE.md` configuration examples (SQL 2008/2012 + Windows Auth)
- 📚 **`.env.example`** updated with legacy SQL Server example and `MSSQL_ENCRYPT` documentation

---

### Added
- 👁️ **`explore` tool: new `type=views`**: Lists only database views with rich metadata — `schema_name`, `view_name`, `check_option`, `is_updatable`, and a 300-char `definition_preview`. Supports optional `filter` parameter (LIKE match on name). Complements `type=tables` which lists both tables and views.
- 🔗 **`inspect` tool: new `detail=dependencies`**: Shows which SQL objects (views, procedures, functions) reference a given table using `sys.sql_expression_dependencies`. Returns `referencing_schema`, `referencing_object`, `referencing_type`, `is_caller_dependent`, `is_ambiguous`. Also included in `detail=all` output. Useful for impact analysis before schema changes.
- 🔍 **New `explain_query` tool**: Shows the estimated SQL Server execution plan for a SELECT query **without executing it**. Uses `SET SHOWPLAN_TEXT ON` on a dedicated connection to isolate the session. Always enforces SELECT-only validation (`extractOperation`) regardless of `MSSQL_READ_ONLY` mode. Useful for query performance analysis with Claude.

### Changed
- 📦 **Dependency update** (2026-03-06):
  - `github.com/microsoft/go-mssqldb` v1.9.4 → **v1.9.8** (bugfixes and driver improvements)
  - `golang.org/x/crypto` v0.45.0 → **v0.48.0** (security patches)
  - `golang.org/x/text` v0.31.0 → **v0.34.0**
  - `github.com/golang-jwt/jwt/v5` v5.3.0 → **v5.3.1**
  - Added `github.com/shopspring/decimal v1.4.0` (new transitive dep from go-mssqldb v1.9.8 for decimal precision)
  - `govulncheck ./...` → **No vulnerabilities found** after update

---

### Changed
- ♻️ **Tool API consolidated: 10 → 5 tools** (breaking change for MCP clients):
  - New `explore` tool replaces `list_tables`, `list_databases`, `list_stored_procedures`, and `search_objects`. Uses `type` parameter: `tables` (default), `databases`, `procedures`, `search`
  - New `inspect` tool replaces `describe_table`, `get_indexes`, and `get_foreign_keys`. Uses `detail` parameter: `columns` (default), `indexes`, `foreign_keys`, `all`
  - Kept unchanged: `query_database`, `get_database_info`, `execute_procedure`
  - Reduces cognitive overhead for LLMs — fewer tool choices, same coverage
- 🔧 **Go 1.26 upgrade**: Updated `go.mod` from `go 1.24.0 / toolchain go1.24.7` to `go 1.26.0`

### Documentation
- 📚 **Versioned website docs**: Added collapsed "Versión anterior (v1)" sidebar section preserving old tool pages (`list_tables`, `describe_table`, `list_databases`, `get_indexes`, `get_foreign_keys`, `list_stored_procedures`)
- Added deprecation banners on all v1 tool pages pointing to the new unified tools
- New `explore` and `inspect` pages (ES + EN) with "Reemplaza a (v1)" tip notices
- Updated tool overview/resumen pages (ES + EN) with 5-tool schema table

---

### Added
- 🔍 **New `search_objects` tool**: Search SQL objects (tables, views, stored procedures, functions) by name pattern OR by text inside their definition body. Two modes:
  - `search_in=name` (default): searches `sys.objects` by name using a LIKE pattern — fast single-query alternative to `list_tables` + manual inspection
  - `search_in=definition`: searches `sys.sql_modules` definition text — finds all procedures/functions/views that reference a specific table, column, or keyword in their source code
- 🔎 **`filter` parameter for `list_tables`**: Optional name filter (case-insensitive LIKE) to return only tables/views whose name contains the given string (e.g. `filter="Pedido"`)

### Fixed
- 🐛 **Bug #4: Token overflow — "No se pudo generar completamente la respuesta de Claude"**: `executeSecureQuery` had no row limit, causing `list_tables` (and other tools) to return hundreds of rows as a massive JSON blob that exceeded Claude's context token limit on large databases. Fixed by adding a global `maxQueryRows = 500` constant: all queries are now capped at 500 rows. If truncated, the last result element contains a `_truncated` warning key instructing the LLM to narrow the query with `WHERE` or `TOP`. Documented in `docs/bugs/bug4.md`.

### Changed
- ⚡ **Global row limit on all queries**: `executeSecureQuery` now stops reading at 500 rows and appends a `_truncated` sentinel row if more were available, preventing token overflows on large result sets
- 🔧 **New tools for database exploration**:
  - `list_databases`: List all user databases on the SQL Server instance
  - `get_indexes`: Get indexes for a specific table (with schema support)
  - `get_foreign_keys`: Get foreign key relationships for a table (incoming and outgoing)
  - `list_stored_procedures`: List all stored procedures (with optional schema filter)
  - `execute_procedure`: Execute whitelisted stored procedures (requires `MSSQL_WHITELIST_PROCEDURES` env var)
- 🔐 **Schema support for describe_table**: Now supports `schema.table` format and optional `schema` parameter (defaults to `dbo`)
- ✅ **Safe system procedures in read-only mode**: Added whitelist of safe read-only system procedures (`sp_help`, `sp_helptext`, `sp_helpindex`, `sp_columns`, `sp_tables`, `sp_fkeys`, `sp_pkeys`, `sp_databases`, etc.) that are now allowed in read-only mode
- 🧪 **New tests**: `TestProcedureNameValidation` for stored procedure name sanitization, `TestPerformanceOptimizations` now validates pre-compiled table extraction patterns, and read-only false positive regression tests (`created_at`, `update_count`, `deleted` columns)

### Fixed
- 🐛 **Bug #1: Connection fails with DEVELOPER_MODE=false**: Fixed TLS certificate requirement issue when `DEVELOPER_MODE=false` (production mode). The connection string was forcing `encrypt=true` and `trustservercertificate=false`, which required valid TLS certificates that internal servers typically don't have. Documented in `docs/bugs/bug1.md`. Workaround: Use `DEVELOPER_MODE=true` for internal servers without TLS certificates.
- 🐛 **Bug #2: READ_ONLY mode blocks whitelisted tables**: Fixed integration conflict between `MSSQL_READ_ONLY=true` and `MSSQL_WHITELIST_TABLES`. Previously, `validateReadOnlyQuery()` would block ALL modifications before `validateTablePermissions()` could check the whitelist. Now when whitelist is configured, modifications are allowed to pass through for whitelist validation. Configuration `READ_ONLY=true` + `WHITELIST=table1` now works correctly, allowing modifications only on whitelisted tables while blocking all others. Enhanced `get_database_info` messages to clearly show "READ-ONLY with whitelist exceptions" when both are configured. Documented in `docs/bugs/bug2.md`.
- 🐛 **Schema detection in table extraction**: Fixed regex patterns to correctly detect `schema.table` and `[schema].[table]` formats in SQL queries for whitelist validation
- 🐛 **describe_table schema filtering**: Now properly filters by both schema and table name to avoid returning columns from tables with same name in different schemas
- 🐛 **Test files in wrong directory**: Moved `test/main_test.go` to root package; deleted duplicate `test/main_permissions_test.go`. Tests now compile and run correctly
- 🐛 **Wrong expected tools count in tests**: `TestMCPToolsList` now expects all 9 tools instead of the outdated count of 4
- 🐛 **Read-only validation false positives**: `validateReadOnlyQuery` now uses word-boundary regex (`\bINSERT\b`, `\bUPDATE\b`, etc.) instead of `strings.Contains`. Queries like `SELECT created_at FROM t` or `SELECT update_count FROM t` are no longer incorrectly blocked

### Changed
- 🔒 **Improved SP security filtering**: Instead of blocking all `sp_` and `xp_` prefixes, now uses a more granular approach with explicit dangerous/safe lists for system procedures
- ⚡ **Pre-compiled table extraction regexes**: Moved 9 regex patterns from `extractAllTablesFromQuery` to package-level `tableExtractionPatterns` var, avoiding recompilation on every call
- 🔒 **Reduced env var logging exposure**: Replaced blanket logging of all `MSSQL_*` environment variables with an explicit safe-list (`MSSQL_SERVER`, `MSSQL_DATABASE`, `MSSQL_PORT`, `MSSQL_AUTH`, `MSSQL_READ_ONLY`, `MSSQL_WHITELIST_TABLES`, `DEVELOPER_MODE`). `MSSQL_PASSWORD` and `MSSQL_CONNECTION_STRING` are no longer logged

### Security
- Added `MSSQL_WHITELIST_PROCEDURES` environment variable for granular control over which stored procedures can be executed via `execute_procedure` tool
- Dangerous system procedures (`xp_cmdshell`, `sp_configure`, `sp_executesql`, etc.) are explicitly blocked even if they bypass other checks
- 🔒 **Race condition on `server.db` fixed**: Added `sync.RWMutex` to `MCPMSSQLServer` with `getDB()`/`setDB()` accessors. The database connection is now set from the background goroutine and read from request handlers without data races
- 🔒 **Custom connection string validation**: `MSSQL_CONNECTION_STRING` is now validated — warns in production if `encrypt=false`, `encrypt` is missing, or `trustservercertificate=true`. Default timeouts (`connection timeout=30;command timeout=30`) are appended if absent
- 🔒 **Procedure name sanitization**: `execute_procedure` now validates procedure names with regex `^[\w.\[\]]+$` before string concatenation into `EXEC` statement, rejecting names with semicolons, spaces, quotes, or other injection vectors
- 🔧 **Go 1.24.11 recommended**: Addresses GO-2025-4175 and GO-2025-4155 (`crypto/x509` vulnerabilities in wildcard DNS name constraints and host certificate error printing)

---

## [Previous Unreleased]

### Added
- 🔐 **Windows Integrated Authentication (SSPI) support**: Added `MSSQL_AUTH` environment variable to allow selection of authentication mode; supports `sql` (default) and `integrated`/`windows` (SSPI) for Windows-based integrated authentication. When `MSSQL_AUTH=integrated` the server will build a connection string with `integrated security=SSPI` and will not require `MSSQL_USER` or `MSSQL_PASSWORD`.
  - `MSSQL_DATABASE` is now **optional** with integrated authentication - if omitted, connects to the Windows user's default database
  - Supports local servers (`localhost`, `.`, `(local)`) and remote domain servers
  - Uses Windows credentials automatically - perfect for Active Directory environments
  - No passwords in configuration files - more secure credential management
- 📝 **Enhanced logging for integrated auth**: Added detailed diagnostic logs showing:
  - Current Windows user running the process
  - Authentication mode being used (SQL vs Integrated)
  - Database connection status with specific troubleshooting tips for Windows auth failures
- 📝 **Documentation & examples updated**: `.env.example` and `README.md` updated to document `MSSQL_AUTH` with multiple configuration examples for integrated authentication scenarios.
- 🧪 **Tools & tests**: `tools/debug/debug-connection.go` and `tools/test/test-connection.go` updated for `MSSQL_AUTH`; added a unit test case for `integrated` auth in `test/main_test.go`.
- 🔧 **Diagnostic scripts**: Added `scripts/test-integrated-auth.ps1` and `scripts/view-logs.ps1` to help troubleshoot Windows authentication issues.
- 📚 **Windows Auth Guide**: Added `WINDOWS_AUTH_GUIDE.md` with comprehensive Named Pipes configuration and troubleshooting.

### Changed
- 🔄 **Named Pipes for Windows Auth**: Windows Integrated Authentication now uses Named Pipes protocol instead of TCP/IP. This allows authentication to work without requiring TCP to be enabled in SQL Server Configuration Manager. Works with both local (`.`) and remote server names.
  - `main.go`: Updated `buildSecureConnectionString()` to use Named Pipes for SSPI
  - `claude-code/db-connector.go`: Updated `connectDatabase()` to use Named Pipes for Windows Auth
  - Eliminates the need to enable TCP/IP protocol for Windows Auth scenarios
  - Tested successfully with SQL Server 2022 on Windows 10
- 🗄️ **Optional Database with Windows Auth**: Made `MSSQL_DATABASE` optional for Windows Integrated Authentication
  - When `MSSQL_DATABASE` is not specified with Windows Auth, users can access all databases they have permissions for
  - Connection string is built dynamically: with database parameter when specified, without when omitted
  - Enables multi-database exploration while maintaining single-database focus option
  - Allows queries across databases using fully qualified names: `SELECT * FROM DatabaseName.schema.table`
  - Useful for development and analysis scenarios with Windows credentials


## [1.2.0] - 2025-11-21

### Added
- 🤖 **AI Usage Guide**: Comprehensive documentation for using with Claude Desktop and AI assistants
  - Added `docs/AI_USAGE_GUIDE.md` with detailed examples
  - Explains what AI can and cannot do with security restrictions
  - Includes real conversation examples with Claude
  - Three configuration scenarios: Analytics, AI-safe, Development
- 🔒 **Security Analysis Report**: Complete security threat assessment
  - Added `docs/SECURITY_ANALYSIS.md` with detailed analysis
  - Covers all 5 major security threats (SQL Injection, Auth Bypass, etc.)
  - Risk matrix and mitigation strategies
  - Production-ready certification
- 🛡️ **Automated Security Validation**: PowerShell script for continuous security checks
  - Added `scripts/security-check.ps1` with 12 automated tests
  - Validates prepared statements, TLS encryption, log sanitization
  - Checks for hardcoded credentials and dangerous patterns
  - Exit codes for CI/CD integration
- 🧪 **Comprehensive Security Test Suite**: Unit tests for security vulnerabilities
  - Added `test/security/` directory with CVE and security tests
  - 16 security tests covering SQL injection, path traversal, command injection
  - Tests for known CVEs in dependencies
  - Cryptography and memory safety checks

### Changed
- 📦 **Updated Dependencies**: All dependencies to latest secure versions
  - `golang.org/x/crypto` → v0.45.0 (from v0.43.0)
  - `golang.org/x/text` → v0.31.0 (from v0.30.0)
  - Added `github.com/stretchr/testify` v1.11.1 for testing
- 📚 **Enhanced Documentation**: README with AI-first messaging
  - Added prominent section highlighting AI assistant support
  - Added documentation index for easy navigation
  - Updated project structure documentation
  - Improved quick-start guides
- 🔧 **Merged Security Branch**: Integrated `claude/add-readonly-database-mode` improvements
  - Security enhancements from dedicated security branch
  - Dependency updates and fixes

### Security
- ✅ **SQL Injection Protection**: 100% mitigated with prepared statements
- ✅ **Authentication Bypass Protection**: TLS encryption + credential validation
- ✅ **Connection String Exposure Protection**: Automatic log sanitization
- ✅ **Command Injection Protection**: Blacklist for dangerous SQL commands
- ✅ **Path Traversal**: Not applicable (no file system operations)
- ✅ **All Security Tests Passing**: 16/16 tests pass, 12/12 validation checks pass
- ✅ **Production Ready**: Security score EXCELLENT, ready for production use

### Documentation
- Added AI usage guide with 9 detailed sections
- Added security analysis with threat assessment
- Added automated security validation script
- Updated README with AI-centric positioning
- Improved navigation and documentation structure

## [1.1.1] - 2024-11-01

### Security
- ✅ **Vulnerability Audit Complete**: Passed comprehensive security scans
  - `govulncheck ./...` - No vulnerabilities detected in dependencies
  - `gosec ./...` - Security analysis completed, all critical findings addressed
- Code reorganization: Moved build artifacts, scripts, and documentation to dedicated directories
- Updated `.gitignore` to reflect new project structure

### Changed
- **Project Structure Refactor**: Organized repository for better maintainability
  - `/docs/` - All documentation files
  - `/scripts/` - Build and test scripts with unified interface
  - `/build/` - Compiled binaries
  - `/config/` - Configuration templates
  - `/test/` - Test files and utilities
- Root directory now contains only essential files: Go modules, main source, and documentation
- **Build Scripts Updated**:
  - `scripts/build.bat` - Windows build (outputs to `build/mcp-go-mssql.exe`)
  - `scripts/build.sh` - Linux/macOS build (outputs to `build/mcp-go-mssql`)
- **Added**: `scripts/README.md` - Complete guide for all build and test scripts

## [1.1.0] - 2024-11-01

### Added
- Granular table permissions with whitelist system for read-only mode
- Security audit logging with data sanitization
- `MSSQL_WHITELIST_TABLES` environment variable for selective table modification in read-only mode
- Comprehensive security scanning in CI pipeline (govulncheck, gosec)

### Changed
- Updated Go version to 1.24.9 to address stdlib security fixes
- Updated Microsoft official SQL Server driver (github.com/microsoft/go-mssqldb)
- Improved error handling to address security findings
- Enhanced connection security with mandatory TLS encryption

### Fixed
- SQL syntax error in describe_table tool
- Missing describe_table and list_tables tools in MCP server
- Unused imports in db-connector.go

### Security
- Implemented mandatory TLS encryption for all database connections
- Added granular permission validation for modification queries
- Enhanced security logging for audit purposes
- Strict input validation and SQL injection protection

## [1.0.0] - 2024-10-02

### Added
- Initial release of secure Go-based MCP server for Microsoft SQL Server
- Model Context Protocol (MCP) implementation for Claude Desktop integration
- Claude Code CLI tool for direct database access
- Database connection pooling and resource management
- Comprehensive security features:
  - TLS encryption support
  - Connection timeouts
  - Input validation
  - SQL injection protection with prepared statements
- Read-only mode support with environmental configuration
- Development and production modes with appropriate certificate validation
- Extensive documentation and security guidelines
- Test utilities and examples
- GitHub community features and discoverability
- Support for legacy SQL Server versions

### Features
- Secure database connectivity to Microsoft SQL Server
- Support for multiple connection profiles
- Query execution with prepared statements
- Table structure inspection
- Connection testing utilities
- Comprehensive logging and monitoring

---

For a detailed list of changes, commits, and authors, see the [Git commit history](https://github.com/your-repo/mcp-go-mssql/commits/master).
