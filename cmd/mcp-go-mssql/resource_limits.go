package main

import (
	"fmt"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// Timeouts are named in one place so a query timeout stays below the stdio
// deadline. requestDeadline (90s) must remain strictly above queryTimeout.
const (
	queryTimeout       = 30 * time.Second
	schemaTimeout      = 15 * time.Second
	connectTimeout     = 15 * time.Second
	startupPingTimeout = 30 * time.Second
)

// parseSoftMemoryLimitMB reads MSSQL_MAX_MEMORY_MB.
// An empty value means "do not set a limit". A set value must be a whole
// number of mebibytes in [64, 1048576].
func parseSoftMemoryLimitMB(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 64 || n > 1<<20 {
		return 0, fmt.Errorf("MSSQL_MAX_MEMORY_MB must be an integer between 64 and 1048576")
	}
	return n, nil
}

// configureSoftMemoryLimit logs the LOB residual risk and, when configured,
// sets the Go soft memory limit. The limit is a GC target: one cell the
// driver has already materialized can still exceed it. It is not a substitute
// for a bounded SQL projection.
func configureSoftMemoryLimit(raw string, logf func(string, ...any)) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	logf("LOB note: the SQL driver materializes each cell before the application budget shortens it. A large LOB can use memory beyond max_cell_bytes. Project with SUBSTRING or CAST. Set MSSQL_MAX_MEMORY_MB for a soft Go limit.")
	mb, err := parseSoftMemoryLimitMB(raw)
	if err != nil {
		return err
	}
	if mb == 0 {
		return nil
	}
	debug.SetMemoryLimit(mb << 20)
	logf("soft memory limit set to %d MiB (Go GC target; a single allocation can still exceed it)", mb)
	return nil
}
