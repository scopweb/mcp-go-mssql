package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"time"
)

// Requirements matrix for the stdio transport. Spec revision 2025-11-25.
// This process does not claim full MCP conformance. A documented applicable
// MUST that is still open stays open.
//
//	ID   Requirement                                              Level    stdio  Status
//	L1   initialize is the client's first request                 MUST     yes    server policy rejects other requests before the initialize response; the spec does not require that rejection
//	L2   supported version is echoed; unknown valid date is negotiated MUST yes  initialize advertises only 2025-11-25; 2026-07-28 is server/discover
//	L3   malformed initialize params are rejected                 MUST     yes    -32602
//	L4   do not advertise an old version without a compatibility check policy yes 2024-11-05 and 2025-06-18 are not advertised
//	L5   repeated initialize                                      unspecified yes before operational: answered again; after: refused, SQL state is not reset
//	J1   missing id is a notification; id null is invalid         MUST     yes    tested on the wire
//	J2   string and integer ids are preserved exactly             MUST     yes    raw token copied into the response
//	J3   invalid JSON is -32700; valid JSON with a bad shape is -32600 MUST yes
//	J4   2025-11-25 does not allow batching                       MUST     yes    arrays rejected; no historical batch path because those versions are not spoken
//	J5   a frame over 4MB is not truncated, desynced, or a silent close policy yes discard through newline, -32600, keep reading
//	C1   ping and cancellation are not stuck behind a tool        SHOULD   yes    answered on the reader
//	C2   one execution at a time; a timeout does not free the slot policy  yes    next call waits until the handler returns
//	C3   cancellation does not retry; a cancelled write is uncertain policy yes
//	S1   EOF or a write failure stops admission, cancels, waits, then closes SHOULD yes
//	E1   error table: unknown method, unknown tool, invalid params, execution failure MUST yes
//	Sch1 published schema subset is valid                        MUST     yes    type/properties/required only; not a general validator
//	Sch2 outputSchema results match the schema                  conditional n/a  not published; publishing the key fails the catalog check
//
// Error table:
//	invalid JSON                         -32700   id null
//	invalid request, batch, bad id       -32600   id if it was readable, otherwise null
//	unknown method                       -32601
//	unknown tool, malformed params       -32602   unknown tool is invalid params, not an execution result
//	tool argument subset mismatch        tool isError, not a protocol error
//	tool execution failure               tool isError, not a protocol error
//	timeout, full queue, internal        -32603   implementation limit; never retried
//	cancelled                            no response
//
// Studio failure this matrix reproduces: a tool that does not return used to
// occupy the only stdio read, so ping and cancellation never ran, and the
// deadline then answered while the handler kept running. The next call could
// change the active alias or consume an approval underneath that query.

const (
	maxPendingRequests  = 8
	defaultShutdownWait = 5 * time.Second
)

type sessionState int

const (
	stateUninitialized sessionState = iota
	statePendingInitialized
	stateOperational
	stateClosing
)

type stdioSession struct {
	server          *MCPMSSQLServer
	usage           *UsageLogger
	handle          func(MCPRequest) *MCPResponse
	onStopAdmission func()
	logf            func(string, ...any)

	maxFrameBytes   int
	maxPending      int
	requestDeadline time.Duration
	shutdownWait    time.Duration

	mu     sync.Mutex
	state  sessionState
	seenID map[string]struct{}
	active map[string]*inflight

	writeMu   sync.Mutex
	out       io.Writer
	outFailed bool

	root       context.Context
	rootCancel context.CancelFunc
	input      io.Closer
	closeInput sync.Once
	closeOnce  sync.Once
}

type inflight struct {
	method    string
	cancel    context.CancelFunc
	ctx       context.Context
	wake      chan struct{}
	once      sync.Once
	mu        sync.Mutex
	done      bool
	cancelled bool
}

type sessionJob struct {
	req    MCPRequest
	idRaw  json.RawMessage
	idKey  string
	flight *inflight
}

func newStdioSession(server *MCPMSSQLServer, usage *UsageLogger) *stdioSession {
	return &stdioSession{
		server: server,
		usage:  usage,
		seenID: map[string]struct{}{},
		active: map[string]*inflight{},
	}
}

func serveStdio(ctx context.Context, server *MCPMSSQLServer, in io.Reader, out io.Writer, usage *UsageLogger, onStopAdmission func()) error {
	sess := newStdioSession(server, usage)
	sess.onStopAdmission = onStopAdmission
	return sess.serve(ctx, in, out)
}

func (sess *stdioSession) serve(ctx context.Context, in io.Reader, out io.Writer) error {
	if sess.maxFrameBytes == 0 {
		sess.maxFrameBytes = maxFrameBytes
	}
	if sess.maxPending == 0 {
		sess.maxPending = maxPendingRequests
	}
	if sess.requestDeadline == 0 {
		sess.requestDeadline = requestDeadline
	}
	if sess.shutdownWait == 0 {
		sess.shutdownWait = defaultShutdownWait
	}
	if sess.handle == nil && sess.server != nil {
		sess.handle = sess.server.handleRequest
	}
	if sess.logf == nil {
		sess.logf = func(string, ...any) {}
		if sess.server != nil && sess.server.secLogger != nil {
			sess.logf = sess.server.secLogger.Printf
		}
	}
	sess.out = out
	if c, ok := in.(io.Closer); ok {
		sess.input = c
	}
	ctx, cancel := context.WithCancel(ctx)
	sess.root = ctx
	sess.rootCancel = cancel

	jobs := make(chan *sessionJob, sess.maxPending)
	var worker sync.WaitGroup
	worker.Add(1)
	go func() {
		defer worker.Done()
		for job := range jobs {
			sess.runJob(job)
		}
	}()

	err := sess.readLoop(in, jobs)
	sess.beginClose()
	close(jobs)
	finished := make(chan struct{})
	go func() {
		worker.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(sess.shutdownWait):
		sess.logf("shutdown wait elapsed; an in-flight SQL call may still be finishing and its result is uncertain")
	}
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return nil
	}
	return err
}

func (sess *stdioSession) readLoop(in io.Reader, jobs chan<- *sessionJob) error {
	reader := bufioReader(in)
	for {
		line, tooBig, err := readFrame(reader, sess.maxFrameBytes)
		if tooBig {
			sess.logf("rejected oversized stdio frame; discarded through newline and kept the session open")
			if werr := sess.writeError(nil, -32600, "Invalid Request: message exceeds maximum size"); werr != nil {
				sess.failWrite()
				return werr
			}
			if err != nil {
				return err
			}
			continue
		}
		if err != nil {
			if err == io.ErrUnexpectedEOF {
				sess.logf("incomplete stdio frame at EOF; closing without a parse response")
			}
			return err
		}
		if len(line) == 0 {
			continue
		}
		frame := classifyFrame(line)
		switch frame.kind {
		case frameSkip:
			continue
		case frameError:
			if werr := sess.writeError(frame.idRaw, frame.code, frame.msg); werr != nil {
				sess.failWrite()
				return werr
			}
		case frameNotification:
			sess.onNotification(frame)
		case frameRequest:
			if werr := sess.onRequest(frame, jobs); werr != nil {
				sess.failWrite()
				return werr
			}
		}
	}
}

func bufioReader(in io.Reader) *bufio.Reader {
	if r, ok := in.(*bufio.Reader); ok {
		return r
	}
	return bufio.NewReaderSize(in, 64*1024)
}

func (sess *stdioSession) onNotification(frame classifiedFrame) {
	switch frame.req.Method {
	case "notifications/initialized":
		sess.mu.Lock()
		if sess.state == statePendingInitialized {
			sess.state = stateOperational
		}
		sess.mu.Unlock()
	case "notifications/cancelled":
		sess.deliverCancel(frame.req.Params)
	default:
		// Unknown notifications are ignored. They have no id, so there is no response.
	}
}

func (sess *stdioSession) onRequest(frame classifiedFrame, jobs chan<- *sessionJob) error {
	if sess.stateNow() == stateClosing {
		return sess.writeError(frame.idRaw, -32603, "Internal error: server is shutting down")
	}
	if !sess.claimID(frame.idKey) {
		return sess.writeError(frame.idRaw, -32600, "Invalid Request: request id has already been used")
	}
	if frame.req.Method == "ping" {
		era := assessProtocol(frame.req)
		if era.err != nil {
			return sess.writeMCPError(frame.idRaw, era.err)
		}
		result := interface{}(map[string]interface{}{})
		if era.modern {
			result = decorateModernResult("ping", result)
		}
		return sess.writeResult(frame.idRaw, result)
	}
	state := sess.stateNow()
	if state == stateUninitialized && frame.req.Method != "initialize" && !admitsBeforeInitialize(frame.req) {
		// Server policy for legacy clients, not a spec MUST. Modern discover and
		// requests that carry _meta are admitted so a 2026-07-28 client is not
		// forced through initialize. A legacy tool still cannot run first.
		return sess.writeError(frame.idRaw, -32600, "Invalid Request: server is not initialized")
	}
	if frame.req.Method == "initialize" {
		return sess.handleInitialize(frame)
	}
	return sess.enqueue(frame, jobs)
}

func (sess *stdioSession) handleInitialize(frame classifiedFrame) error {
	sess.mu.Lock()
	state := sess.state
	sess.mu.Unlock()
	if state == stateOperational || state == stateClosing {
		// Server policy. The spec does not forbid a second initialize. Refusing
		// it avoids treating a new handshake as a reset of the alias or approval.
		return sess.writeError(frame.idRaw, -32600, "Invalid Request: session already initialized")
	}
	resp := sess.handle(frame.req)
	if resp != nil && resp.Error == nil {
		sess.mu.Lock()
		if sess.state == stateUninitialized || sess.state == statePendingInitialized {
			sess.state = statePendingInitialized
		}
		sess.mu.Unlock()
	}
	return sess.writeResponse(frame.idRaw, resp)
}

func (sess *stdioSession) enqueue(frame classifiedFrame, jobs chan<- *sessionJob) error {
	job := sess.newJob(frame)
	select {
	case jobs <- job:
		return nil
	default:
		sess.untrack(job.idKey)
		job.flight.cancel()
		return sess.writeError(frame.idRaw, -32603, "Internal error: request queue is full")
	}
}

func (sess *stdioSession) newJob(frame classifiedFrame) *sessionJob {
	ctx, cancel := context.WithCancel(sess.root)
	flight := &inflight{
		method: frame.req.Method,
		cancel: cancel,
		ctx:    ctx,
		wake:   make(chan struct{}),
	}
	sess.mu.Lock()
	sess.active[frame.idKey] = flight
	sess.mu.Unlock()
	return &sessionJob{req: frame.req, idRaw: frame.idRaw, idKey: frame.idKey, flight: flight}
}

func (sess *stdioSession) runJob(job *sessionJob) {
	defer sess.untrack(job.idKey)
	defer job.flight.cancel()
	if job.flight.wasCancelled() || sess.stateNow() == stateClosing {
		return
	}
	started := time.Now()
	if sess.server != nil {
		sess.server.bindRequestContext(job.flight.ctx)
		defer sess.server.clearRequestContext()
	}
	done := make(chan *MCPResponse, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				sess.logf("handler panic: method=%s", job.req.Method)
				done <- &MCPResponse{JSONRPC: "2.0", ID: job.req.ID, Error: &MCPError{Code: -32603, Message: "Internal error"}}
			}
		}()
		done <- sess.handle(job.req)
	}()

	select {
	case resp := <-done:
		if !job.flight.tryRespond() {
			return
		}
		if err := sess.writeHandled(job, resp, started, false); err != nil {
			sess.failWrite()
		}
	case <-time.After(sess.requestDeadline):
		// The timeout response does not free this slot. The handler may still be
		// inside SQL. Cancelling the context asks it to stop; it does not undo a
		// write that has already reached SQL Server, and the call is not retried.
		if job.flight.tryRespond() {
			resp := &MCPResponse{JSONRPC: "2.0", ID: job.req.ID, Error: &MCPError{Code: -32603, Message: "Internal error: request exceeded deadline and was not retried"}}
			if err := sess.writeHandled(job, resp, started, true); err != nil {
				sess.failWrite()
			}
		}
		job.flight.cancel()
		<-done
	case <-job.flight.wake:
		job.flight.cancel()
		<-done
	case <-sess.root.Done():
		job.flight.cancel()
		<-done
	}
}

func (sess *stdioSession) deliverCancel(params interface{}) {
	key, reason, ok := cancelTarget(params)
	if !ok {
		return
	}
	sess.mu.Lock()
	flight := sess.active[key]
	sess.mu.Unlock()
	if flight == nil || flight.method == "initialize" {
		return
	}
	if reason != "" {
		if len(reason) > 200 {
			reason = reason[:200]
		}
		sess.logf("request cancelled: %s", reason)
	}
	flight.signalCancel()
}

func cancelTarget(params interface{}) (key, reason string, ok bool) {
	m, isMap := params.(map[string]interface{})
	if !isMap {
		return "", "", false
	}
	key, ok = idKeyFromValue(m["requestId"])
	reason, _ = m["reason"].(string)
	return key, reason, ok
}

func idKeyFromValue(v interface{}) (string, bool) {
	switch n := v.(type) {
	case string:
		raw, err := json.Marshal(n)
		if err != nil {
			return "", false
		}
		return string(raw), true
	case json.Number:
		if !isJSONInteger([]byte(n)) {
			return "", false
		}
		return n.String(), true
	default:
		return "", false
	}
}

func (f *inflight) signalCancel() {
	f.mu.Lock()
	f.cancelled = true
	f.mu.Unlock()
	if f.cancel != nil {
		f.cancel()
	}
	f.once.Do(func() { close(f.wake) })
}

func (f *inflight) wasCancelled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cancelled
}

func (f *inflight) tryRespond() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancelled || f.done {
		return false
	}
	f.done = true
	return true
}

func (sess *stdioSession) claimID(key string) bool {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if _, ok := sess.seenID[key]; ok {
		return false
	}
	sess.seenID[key] = struct{}{}
	return true
}

func (sess *stdioSession) untrack(key string) {
	sess.mu.Lock()
	delete(sess.active, key)
	sess.mu.Unlock()
}

func (sess *stdioSession) stateNow() sessionState {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return sess.state
}

func (sess *stdioSession) beginClose() {
	sess.closeOnce.Do(func() {
		sess.mu.Lock()
		sess.state = stateClosing
		flights := make([]*inflight, 0, len(sess.active))
		for _, flight := range sess.active {
			flights = append(flights, flight)
		}
		sess.mu.Unlock()
		for _, flight := range flights {
			if flight.method != "initialize" {
				flight.signalCancel()
			}
		}
		if sess.onStopAdmission != nil {
			sess.onStopAdmission()
		}
		if sess.rootCancel != nil {
			sess.rootCancel()
		}
	})
}

func (sess *stdioSession) failWrite() {
	sess.writeMu.Lock()
	sess.outFailed = true
	sess.writeMu.Unlock()
	sess.beginClose()
	sess.closeInput.Do(func() {
		if sess.input != nil {
			_ = sess.input.Close()
		}
	})
}

func (sess *stdioSession) writeHandled(job *sessionJob, resp *MCPResponse, started time.Time, timedOut bool) error {
	payload, err := sess.encodeResponse(job.idRaw, resp)
	if err != nil {
		return err
	}
	if err := sess.writePayload(payload); err != nil {
		return err
	}
	sess.noteUsage(job.req, resp, len(payload), started, timedOut)
	return nil
}

func (sess *stdioSession) writeResult(idRaw json.RawMessage, result interface{}) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return sess.writeError(idRaw, -32603, "Internal error")
	}
	payload, err := json.Marshal(wireMessage{JSONRPC: "2.0", ID: normalizeID(idRaw), Result: raw})
	if err != nil {
		return err
	}
	return sess.writePayload(payload)
}

func (sess *stdioSession) writeResponse(idRaw json.RawMessage, resp *MCPResponse) error {
	payload, err := sess.encodeResponse(idRaw, resp)
	if err != nil {
		return err
	}
	return sess.writePayload(payload)
}

func (sess *stdioSession) writeMCPError(idRaw json.RawMessage, mcpErr *MCPError) error {
	if mcpErr == nil {
		return sess.writeError(idRaw, -32603, "Internal error")
	}
	payload, err := json.Marshal(wireMessage{
		JSONRPC: "2.0",
		ID:      normalizeID(idRaw),
		Error:   mcpErr,
	})
	if err != nil {
		return err
	}
	return sess.writePayload(payload)
}

func (sess *stdioSession) writeError(idRaw json.RawMessage, code int, msg string) error {
	payload, err := json.Marshal(wireMessage{
		JSONRPC: "2.0",
		ID:      normalizeID(idRaw),
		Error:   &MCPError{Code: code, Message: msg},
	})
	if err != nil {
		return err
	}
	return sess.writePayload(payload)
}

func (sess *stdioSession) encodeResponse(idRaw json.RawMessage, resp *MCPResponse) ([]byte, error) {
	if resp == nil {
		return json.Marshal(wireMessage{JSONRPC: "2.0", ID: normalizeID(idRaw), Result: json.RawMessage("{}")})
	}
	if resp.Error != nil {
		return json.Marshal(wireMessage{JSONRPC: "2.0", ID: normalizeID(idRaw), Error: resp.Error})
	}
	raw, err := json.Marshal(resp.Result)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	return json.Marshal(wireMessage{JSONRPC: "2.0", ID: normalizeID(idRaw), Result: raw})
}

func normalizeID(idRaw json.RawMessage) json.RawMessage {
	if len(idRaw) == 0 {
		return json.RawMessage("null")
	}
	return idRaw
}

func (sess *stdioSession) writePayload(payload []byte) error {
	sess.writeMu.Lock()
	defer sess.writeMu.Unlock()
	if sess.outFailed {
		return io.ErrClosedPipe
	}
	if _, err := sess.out.Write(payload); err != nil {
		sess.outFailed = true
		return err
	}
	if _, err := sess.out.Write([]byte{'\n'}); err != nil {
		sess.outFailed = true
		return err
	}
	if f, ok := sess.out.(interface{ Flush() error }); ok {
		if err := f.Flush(); err != nil {
			sess.outFailed = true
			return err
		}
	}
	return nil
}

func (sess *stdioSession) noteUsage(req MCPRequest, resp *MCPResponse, n int, started time.Time, timedOut bool) {
	if sess.usage == nil || !sess.usage.enabled || sess.server == nil {
		return
	}
	tool := toolNameFromParams(req.Method, req.Params)
	if tool == "" {
		return
	}
	rows, truncated, cells, responseTruncated, textBytes, structuredBytes, isToolError := usageFromResponse(resp)
	alias, readOnly := sess.server.usageContext()
	sess.usage.LogCall(UsageRecord{
		CallID:            sess.usage.NextCallID(),
		Tool:              tool,
		Method:            req.Method,
		Status:            usageStatus(resp, timedOut, isToolError),
		ElapsedMS:         time.Since(started).Milliseconds(),
		ResponseBytes:     n,
		TextBytes:         textBytes,
		StructuredBytes:   structuredBytes,
		Rows:              rows,
		RowTruncated:      truncated,
		CellsTruncated:    cells,
		ResponseTruncated: responseTruncated,
		Alias:             alias,
		ReadOnly:          readOnly,
	})
}

func waitGroupWithLimit(wg *sync.WaitGroup, limit time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(limit):
		return false
	}
}
