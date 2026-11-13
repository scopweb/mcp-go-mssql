# Plan de Mejoras: mcp-go-mssql
## Para implementación con MiniMax M3.1-flash

**Proyecto:** https://github.com/scopweb/mcp-go-mssql  
**Fecha del plan:** 2026-11-13  
**Objetivo:** Alinear el servidor con la spec MCP 2026-07-28, cerrar deuda de seguridad y mejorar robustez sin romper el contrato actual.

---

## 1. Contexto del estado actual

El proyecto es un servidor MCP en Go para Microsoft SQL Server con:

- Modo **read-only absoluto** por defecto (ninguna whitelist habilita writes si `MSSQL_READ_ONLY=true`).
- Modo dinámico multi-DB + integración con vault corporativo.
- Budgets de respuesta (`max_cell_bytes`, `max_response_bytes`), formato columnar, usage accounting en stderr.
- Validación fuerte de SQL (lexer + prepared statements), TLS fail-closed, soporte SQL Server 2008/2012.
- Go 1.27.3 + `github.com/microsoft/go-mssqldb` v1.11.2.
- Spec MCP usada actualmente: era 2025 (handshake `initialize`).

**PR abierto importante:**
- #16 Dependabot: bump `undici` 8.12.1 → 8.12.3 en `website/` (cierra varios CVEs high/medium). Merge prioritario.

**Spec relevante (2026-07-28):**
- Núcleo **stateless** (sin `initialize`/`initialized` ni `Mcp-Session-Id`).
- Cada request lleva `_meta` con protocolVersion, clientInfo y clientCapabilities.
- Nuevo RPC `server/discover`.
- Multi Round-Trip Requests (MRTR).
- SDK oficial Go: `github.com/modelcontextprotocol/go-sdk` v1.7+.
- Roots / sampling / logging deprecados.

---

## 2. Prioridades (orden recomendado)

| Prioridad | Tarea | Riesgo | Esfuerzo estimado |
|-----------|-------|--------|-------------------|
| P0 | Merge PR #16 (undici) | Bajo | Muy bajo |
| P1 | Soporte MCP 2026-07-28 + SDK oficial | Medio | Alto |
| P2 | Cancelación de queries + límites de memoria | Bajo | Medio |
| P3 | Auth Azure AD / Entra (opcional) | Medio | Medio |
| P4 | Validación AST adicional + docs | Bajo | Bajo-Medio |
| P5 | Features de usabilidad (CTEs, profiling) | Bajo | Medio |

---

## 3. Plan detallado por fases

### Fase 0 – Cerrar Dependabot (inmediato)

1. Revisar el diff del PR #16:
   ```bash
   gh pr view 16 --repo scopweb/mcp-go-mssql
   gh pr diff 16 --repo scopweb/mcp-go-mssql
   ```
2. Verificar que solo toca `website/package-lock.json`.
3. Mergear:
   ```bash
   gh pr merge 16 --repo scopweb/mcp-go-mssql --squash --delete-branch
   ```
4. Hacer `git pull` local y confirmar que el sitio sigue compilando (`npm ci && npm run build` en `website/`).

### Fase 1 – Migración a MCP 2026-07-28 (core)

**Objetivo:** Soportar la spec nueva manteniendo compatibilidad con clientes 2025 (stdio actual).

1. **Añadir dependencia del SDK oficial**
   ```bash
   go get github.com/modelcontextprotocol/go-sdk@v1.7.0
   go mod tidy
   ```
   - Revisar el changelog y docs: https://github.com/modelcontextprotocol/go-sdk

2. **Diseño de compatibilidad**
   - Mantener el transport stdio actual como camino principal (clientes Claude Desktop, OpenCode, etc.).
   - Implementar `server/discover` y manejo de `_meta` para clientes 2026-07-28.
   - Negociar versión: si el cliente no envía `_meta` o usa initialize, caer a modo legacy.
   - Opcional: añadir transport HTTP streamable con `Stateless=true` (útil para futuro remoto).

3. **Cambios mínimos en el servidor**
   - En el handler principal (`cmd/mcp-go-mssql/`), detectar protocol version.
   - Registrar handler de `server/discover` que devuelva:
     - protocolVersions soportadas
     - capabilities (tools, etc.)
     - serverInfo
   - Asegurar que todas las respuestas incluyen `serverInfo` cuando sea requerido.
   - No romper el contrato de tools existente (nombres, parámetros, structuredContent).

4. **Tests**
   - Añadir tests de protocolo que cubran:
     - Cliente legacy (initialize)
     - Cliente 2026-07-28 (discover + _meta)
   - Reutilizar los tests existentes de seguridad y permisos.

5. **Documentación**
   - Actualizar README y `docs/AGENT_CONTRACT.md` indicando versiones de spec soportadas.
   - Añadir nota de migración.

### Fase 2 – Cancelación de queries y control de recursos

1. **Cancelación**
   - Cuando el cliente cancela el tool call (context cancelado), propagar cancelación a la query SQL (`context.WithCancel` + `QueryContext` / `ExecContext`).
   - Verificar que go-mssqldb respeta el context.

2. **Límites de memoria / LOBs**
   - Documentar claramente el riesgo de LOBs grandes (el driver materializa celdas).
   - Añadir opción de configuración para `max_memory_mb` o advertencia en logs.
   - Mejorar el mensaje cuando se trunca una celda grande.

3. **Timeouts**
   - Revisar y unificar timeouts de query (ya existen algunos; asegurar que se aplican consistentemente).

### Fase 3 – Autenticación Azure AD / Entra (opcional pero valioso)

1. Investigar soporte actual en `github.com/microsoft/go-mssqldb` para:
   - Azure AD access token
   - Managed Identity
   - Service Principal
2. Añadir variables de entorno:
   - `MSSQL_AUTH=azure-default|azure-service-principal|azure-access-token`
   - Parámetros necesarios (client_id, tenant, etc.)
3. Forzar `encrypt=true` y `trustservercertificate=false` cuando se use token.
4. Tests con mocks o documentación clara de configuración.

### Fase 4 – Mejoras de validación y usabilidad

1. **Validación AST (defensa en profundidad)**
   - Evaluar uso de un parser SQL ligero (o mejorar el lexer actual) para rechazar más constructos peligrosos antes de enviarlos al servidor.
   - Mantener el enfoque actual de fail-closed.

2. **Soporte CTEs**
   - Revisar si `WITH ... SELECT` se acepta correctamente en modo read-only.
   - Añadir tests específicos.

3. **Documentación y catálogo**
   - Regenerar el catálogo de tools si cambia algo.
   - Actualizar website (Astro) con las nuevas capacidades.

### Fase 5 – Limpieza y release

1. Actualizar `CHANGELOG.md`.
2. Bump de versión (semver).
3. Crear release en GitHub.
4. Verificar CI (`.github/workflows/`).

---

## 4. Criterios de aceptación

- [ ] PR #16 mergeado y sitio web sin vulnerabilidades conocidas de undici.
- [ ] Servidor responde correctamente a clientes 2025 (initialize) y 2026-07-28 (discover + _meta).
- [ ] Ningún test de seguridad existente falla.
- [ ] Cancelación de query funciona cuando el cliente aborta.
- [ ] Documentación actualizada (README + AGENT_CONTRACT).
- [ ] `go test ./...` pasa.
- [ ] Modo read-only sigue siendo absoluto.

---

## 5. Riesgos y mitigaciones

| Riesgo | Mitigación |
|--------|------------|
| Romper clientes existentes (Claude Desktop, OpenCode) | Mantener path stdio legacy intacto. Tests de compatibilidad. |
| Complejidad del SDK oficial | Empezar solo con stdio + discover. HTTP stateless como fase posterior. |
| Cambios en contrato de tools | No modificar nombres ni parámetros existentes. Solo añadir. |
| Dependencias nuevas | Pin exacto de versión del SDK. Revisar go.mod. |

---

## 6. Recursos útiles

- Spec MCP 2026-07-28: https://blog.modelcontextprotocol.io/posts/2026-07-28/
- Go SDK oficial: https://github.com/modelcontextprotocol/go-sdk
- go-mssqldb: https://github.com/microsoft/go-mssqldb
- Repo: https://github.com/scopweb/mcp-go-mssql

---

**Notas para MiniMax:**
- Trabaja siempre en una rama feature (`feat/mcp-2026-07-28`, etc.).
- Haz commits pequeños y descriptivos.
- Ejecuta `go test ./cmd/mcp-go-mssql/...` después de cada cambio importante.
- No modifiques el comportamiento de seguridad (read-only, whitelist, prepared statements) sin tests explícitos.
- Si algo no está claro, prioriza compatibilidad hacia atrás y fail-closed.

Fin del plan.
