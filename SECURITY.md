# Security Policy

## Supported Versions

| Version | Supported          |
|---------|--------------------|
| 1.x.x   | :white_check_mark: |

## Reporting a Vulnerability

If you discover a security vulnerability in this project, please report it responsibly.

**Do NOT open a public GitHub issue for security vulnerabilities.**

### How to Report

1. **GitHub Private Vulnerability Reporting** (preferred):
   - Go to [Security Advisories](https://github.com/scopweb/mcp-go-mssql/security/advisories/new)
   - Fill in the vulnerability details

2. **Email**: If private reporting is not available, contact the maintainer through their GitHub profile.

### What to Include

- Description of the vulnerability
- Steps to reproduce
- Potential impact
- Suggested fix (if any)

### Response Timeline

- **Acknowledgment**: Within 48 hours
- **Initial assessment**: Within 7 days
- **Fix or mitigation**: Depends on severity, typically within 30 days

### Scope

The following are in scope:

- SQL injection or stacked-statement bypasses
- Authorization flaws (`READ_ONLY`, whitelist, `confirm_operation`)
- TLS/encryption weaknesses
- Connection string or credential exposure in logs or tool results
- Input validation bypasses
- Dependency vulnerabilities

### Security Features

- Prepared statements (no string-concatenated SQL)
- TLS fail-closed in production unless `MSSQL_ALLOW_INSECURE_TLS=true`
- Absolute read-only mode: a table whitelist cannot enable writes while `READ_ONLY=true`
- Whitelist writes only in an explicitly writable context, with schema-qualified matching
- Stacked batches rejected in restricted contexts, with or without `;`
- Administrative procedures limited to `sys`/`dbo` read-only forms
- Security event logging with credential sanitization
- CLI read-only by default (`MSSQL_CLI_ALLOW_WRITE` is operator-only)
- Classic MCP mode read-only by default; invalid `MSSQL_READ_ONLY` values abort startup
- Client-independent security audit logging; DSNs and raw request bodies are not logged
- Shared production TLS validation in MCP and CLI
- Mandatory application result budgets (1 MiB per cell, 8 MiB per result data set)

Result budgets apply after the SQL driver has materialized a cell. They are not
a hard process-memory bound: unbounded LOB values remain a resource-exhaustion
risk. Use bounded SQL projections and process memory limits in deployments.

## Write approval

`confirm_operation` is not, by itself, a security barrier. The same caller that asks for a write can also confirm it. That remains true when `MSSQL_APPROVAL_TOKEN` is unset: an existing installation does not change behavior, and it does not become safe by accident.

When `MSSQL_APPROVAL_TOKEN` is set, `confirm_operation` rejects the call unless the `token` argument matches. The token is a shared secret that belongs in the orchestrator's environment and nowhere else. An agent that can see the tool, the `approval_id`, and the SQL still cannot approve the write, because it does not have the token. A wrong or missing token does not approve the request and does not consume it. The comparison does not leak the token length, and the token is never written to the audit log.

This is external approval with a shared secret, not a human-in-the-loop implementation. The process checks a secret. It does not know which person decided. Put the token only in the process that is allowed to decide. Do not put it in an agent's environment, a prompt, a tool result, or a log.

`approval_id` is not the secret. It is an unguessable id for one pending statement, so concurrent writes do not overwrite each other. The rejection includes the id, the exact SQL, the alias, the tables, the statement hash, and the expiry (90 seconds), both in the text and in `structuredContent`. Approving one id does not approve, consume, or expire another. The approval is still bound to that alias and that exact statement, is single use, and is not an approval until `confirm_operation` grants it. Closing an alias, or switching away from it, drops only that alias's pending requests.

`MSSQL_HIDE_CONFIRM_TOOL=true` removes the tool from `tools/list`. The call still works. Hiding is not the barrier. The stdio process has one client; in the intended deployment that client is the orchestrator, so the tool stays visible unless the flag is set.

The token does not replace a least-privilege SQL login. The Go checks, including this one, are still defense in depth.

The Go validators are defense in depth. The real write boundary is a least-privilege SQL login.

Details: [docs/AGENT_CONTRACT.md](docs/AGENT_CONTRACT.md) and [security docs](https://mcp-go-mssql.scopweb.com/seguridad/resumen/).
