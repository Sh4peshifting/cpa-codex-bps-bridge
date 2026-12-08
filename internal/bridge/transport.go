package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	maxEventBytes  = 1 << 20
	maxStreamBytes = 16 << 20
)

type executorRequest struct {
	pluginapi.ExecutorRequest
	StreamID   string `json:"stream_id"`
	CallbackID string `json:"host_callback_id"`
}

type streamMessage struct {
	StreamID string           `json:"stream_id"`
	Payload  []byte           `json:"payload,omitempty"`
	Error    *pluginabi.Error `json:"error_detail,omitempty"`
}

type generation struct {
	ctx            context.Context
	cancel         context.CancelFunc
	conn           *websocket.Conn
	tools          toolPlan
	rememberOpaque func([sha256.Size]byte)
	structured     *structuredOutput
}

func (cfg *settings) proxyForAccount(accountProxy string) string {
	if accountProxy != "" {
		return accountProxy
	}
	return cfg.fallbackProxy
}

func upstreamClient(proxy, caFile string) (*http.Client, error) {
	if !validProxy(proxy) {
		return nil, errors.New("invalid approved upstream proxy")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if proxy == "direct" {
		transport.Proxy = nil
	} else if proxy != "" {
		parsed, err := url.Parse(proxy)
		if err != nil {
			return nil, err
		}
		transport.Proxy = http.ProxyURL(parsed)
	}
	if caFile != "" {
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, errors.New("upstream certificate trust store unavailable")
		}
		certificates, err := os.ReadFile(caFile)
		if err != nil || !roots.AppendCertsFromPEM(certificates) {
			return nil, errors.New("invalid approved upstream CA certificate bundle")
		}
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		transport.TLSClientConfig.RootCAs = roots
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}, nil
}

func executorError(status int, code, message string) []byte {
	b, _ := json.Marshal(struct {
		OK    bool             `json:"ok"`
		Error *pluginabi.Error `json:"error"`
	}{Error: &pluginabi.Error{HTTPStatus: status, Code: code, Message: message}})
	return b
}

func (p *Plugin) executeStream(req executorRequest) []byte {
	if req.StreamID == "" {
		return executorError(500, "bps_host_incompatible", "CPA did not allocate a streaming handle")
	}
	run, failure := p.beginGeneration(req)
	if failure != nil {
		return executorError(failure.HTTPStatus, failure.Code, failure.Message)
	}
	go func() {
		defer run.cancel()
		defer run.conn.CloseNow()
		_, problem := run.read(func(payload []byte) error {
			frame := append(append([]byte("data: "), payload...), '\n', '\n')
			_, err := hostResult[struct{}](p, pluginabi.MethodHostStreamEmit, streamMessage{StreamID: req.StreamID, Payload: frame})
			return err
		})
		if run.ctx.Err() != context.Canceled {
			_, _ = hostResult[struct{}](p, pluginabi.MethodHostStreamClose, streamMessage{StreamID: req.StreamID, Error: problem})
		}
	}()
	return success(map[string]any{"headers": http.Header{"Content-Type": {"text/event-stream"}}})
}

func (p *Plugin) execute(req executorRequest) []byte {
	run, failure := p.beginGeneration(req)
	if failure != nil {
		return executorError(failure.HTTPStatus, failure.Code, failure.Message)
	}
	defer run.cancel()
	defer run.conn.CloseNow()
	response, failure := run.read(func([]byte) error { return nil })
	if failure != nil {
		return executorError(failure.HTTPStatus, failure.Code, failure.Message)
	}
	if req.SourceFormat == chat {
		response, _ = json.Marshal(map[string]any{"type": "response.completed", "response": json.RawMessage(response)})
	}
	return success(pluginapi.ExecutorResponse{Payload: response, Headers: http.Header{"Content-Type": {"application/json"}}})
}

func (p *Plugin) beginGeneration(req executorRequest) (*generation, *pluginabi.Error) {
	failure := func(status int, code, message string) (*generation, *pluginabi.Error) {
		return nil, &pluginabi.Error{Code: code, Message: message, HTTPStatus: status}
	}
	cfg := p.settings.Load()
	if !cfg.authenticated(req.Metadata) || req.AuthProvider != provider || !cfg.enabled {
		return failure(403, "bps_route_isolated", "BPS requires an authorized caller and an independent BPS credential")
	}
	model, ok := strings.CutPrefix(req.Model, providerPrefix)
	if !ok {
		model = req.Model
	}
	if (req.SourceFormat != responses && req.SourceFormat != chat) || !modelName.MatchString(model) || req.Alt != "" {
		return failure(400, "bps_unsupported", "this BPS model or operation is unavailable")
	}
	requestID, _ := req.Metadata["request_id"].(string)
	if req.CallbackID == "" || requestID == "" {
		return failure(500, "bps_host_incompatible", "CPA did not provide request lifecycle and cancellation")
	}
	cred, ok := parseCredential(req.StorageJSON)
	if !ok || cred.Disabled || !cred.matchesSettings(cfg) || !cred.Expires.After(time.Now()) {
		return failure(401, "bps_reauthorization_required", "BPS authorization has expired or is unavailable")
	}
	if !slices.ContainsFunc(cred.availableModels(cfg), func(candidate discoveredModel) bool { return candidate.ID == model }) {
		return failure(400, "bps_model_unavailable", "the selected Codex account does not list this BPS model candidate")
	}
	id, proxy, err := p.codexIdentity(cred.BoundIndex)
	if err != nil || id != cred.Identity {
		return failure(403, "bps_binding_invalid", "the linked Codex account identity is unavailable or changed")
	}
	raw := req.OriginalRequest
	if len(raw) == 0 {
		raw = req.Payload
	}
	if req.SourceFormat == chat {
		raw, err = chatToResponses(raw)
		if err != nil {
			return failure(400, "bps_unsupported_request", err.Error())
		}
	}
	frame, err := prepareMappedFrame(raw, model, cfg, cfg.callerKey(req.Metadata)+"/"+cred.BoundIndex)
	if err != nil {
		return failure(400, "bps_unsupported_request", err.Error())
	}
	session, _ := req.Metadata["execution_session_id"].(string)
	challenge := req.Headers.Get("Sec-WebSocket-Key")
	if session != "" || websocketUpgrade(req.Headers) {
		switch p.sockets.bind(challenge, cfg.callerKey(req.Metadata), session, cred, frame.opaque, time.Now()) {
		case socketInvalid:
			return failure(403, "bps_websocket_session_invalid", "BPS WebSocket session expired or the caller key changed")
		case socketOpaqueHistory:
			return failure(400, "bps_websocket_history_unavailable", "resend the full conversation without account-bound encrypted items")
		}
	}
	if _, exists := p.dispatched.Load(requestID); exists {
		return failure(409, "bps_replay_blocked", "this BPS request has already been dispatched")
	}
	select {
	case p.active <- struct{}{}:
	default:
		return failure(503, "bps_capacity", "BPS request capacity reached")
	}
	ctx, end := context.WithTimeout(context.Background(), time.Duration(cfg.timeoutSeconds)*time.Second)
	cancel := func() { end(); <-p.active }
	go p.watchCancellation(ctx, end, req.CallbackID)
	client, err := upstreamClient(cfg.proxyForAccount(proxy), cfg.caFile)
	if err != nil {
		cancel()
		return failure(400, "bps_proxy", "invalid BPS proxy or TLS configuration")
	}
	defer client.CloseIdleConnections()
	headers := http.Header{
		"Authorization":      {"Bearer " + cred.Token},
		"Chatgpt-Account-Id": {cred.Identity.Account},
		"User-Agent":         {"CPA-Codex-BPS-Bridge/" + p.version},
	}
	conn, status, err := p.dialGeneration(ctx, cfg.websocket, &websocket.DialOptions{
		HTTPClient: client, HTTPHeader: headers, Subprotocols: []string{"responses"},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		httpStatus := 502
		if status != nil {
			switch status.StatusCode {
			case 400, 401, 403, 404, 408, 409, 429, 500, 502, 503, 504:
				httpStatus = status.StatusCode
			}
		}
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded {
			httpStatus = 504
		}
		cancel()
		return failure(httpStatus, "bps_upstream_refused", "BPS WebSocket connection failed")
	}
	conn.SetReadLimit(maxEventBytes)
	timer := time.AfterFunc(15*time.Minute, func() { p.dispatched.Delete(requestID) })
	if _, exists := p.dispatched.LoadOrStore(requestID, timer); exists {
		timer.Stop()
		conn.CloseNow()
		cancel()
		return failure(409, "bps_replay_blocked", "this BPS request has already been dispatched")
	}
	if err := conn.Write(ctx, websocket.MessageText, frame.payload); err != nil {
		conn.CloseNow()
		cancel()
		return failure(502, "bps_send_failed", "BPS request delivery failed")
	}
	run := &generation{ctx: ctx, cancel: cancel, conn: conn, tools: frame.tools, structured: frame.structured}
	if session != "" {
		owner := socketOwner{cred.BoundIndex, cred.Identity}
		run.rememberOpaque = func(digest [sha256.Size]byte) { p.sockets.remember(challenge, session, owner, digest) }
	}
	return run, nil
}

func (p *Plugin) dialGeneration(ctx context.Context, address string, opts *websocket.DialOptions) (*websocket.Conn, *http.Response, error) {
	var status *http.Response
	delays := [...]time.Duration{150 * time.Millisecond, 400 * time.Millisecond}
	for attempt := 0; ; attempt++ {
		if err := p.starts.Wait(ctx); err != nil {
			if ctx.Err() == nil {
				err = context.DeadlineExceeded
			}
			return nil, status, err
		}
		conn, reply, err := websocket.Dial(ctx, address, opts)
		if err == nil || attempt == len(delays) || !retryHandshake(reply, err) {
			return conn, reply, err
		}
		status = reply
		timer := time.NewTimer(delays[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, status, ctx.Err()
		case <-timer.C:
		}
	}
}

func retryHandshake(reply *http.Response, err error) bool {
	if reply != nil {
		return reply.StatusCode == 502 || reply.StatusCode == 503 || reply.StatusCode == 504
	}
	var network net.Error
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		(errors.As(err, &network) && network.Timeout())
}

func (p *Plugin) clearDispatch(requestID string) {
	if timer, ok := p.dispatched.LoadAndDelete(requestID); ok {
		timer.(*time.Timer).Stop()
	}
}

func (p *Plugin) watchCancellation(ctx context.Context, cancel context.CancelFunc, callbackID string) {
	for ctx.Err() == nil {
		out, err := hostResult[pluginapi.HostContextWaitResponse](p, pluginabi.MethodHostContextWait,
			pluginapi.HostContextWaitRequest{HostCallbackID: callbackID, TimeoutMS: 750})
		if err != nil || out.Done || !out.TimedOut {
			cancel()
			return
		}
	}
}

func (g *generation) read(emit func([]byte) error) ([]byte, *pluginabi.Error) {
	fail := func(status int, code, message string) ([]byte, *pluginabi.Error) {
		return nil, &pluginabi.Error{HTTPStatus: status, Code: code, Message: message}
	}
	total, sequence := 0, 0
	relay := functionRelay{allowed: g.tools.allowed, required: g.tools.required}
	deliver := emit
	var buffered [][]byte
	if g.structured != nil {
		emit = func(payload []byte) error {
			buffered = append(buffered, bytes.Clone(payload))
			return nil
		}
	}
	errDelivery := errors.New("BPS event could not be delivered")
	send := func(event map[string]any) error {
		event["sequence_number"] = sequence
		sequence++
		data, err := json.Marshal(event)
		if err != nil || emit(data) != nil {
			return errDelivery
		}
		return nil
	}
	invalidFunction := func() ([]byte, *pluginabi.Error) {
		return fail(502, "bps_unsupported_output", errFunction.Error())
	}
	for {
		kind, payload, err := g.conn.Read(g.ctx)
		if err != nil {
			if g.ctx.Err() == context.DeadlineExceeded {
				return fail(504, "bps_timeout", "BPS generation exceeded its deadline")
			}
			return fail(502, pluginabi.ErrorCodeStreamTruncated, "BPS closed without a terminal event")
		}
		total += len(payload)
		if kind != websocket.MessageText || total > maxStreamBytes {
			return fail(502, "bps_invalid_event", "BPS event stream exceeded the accepted format or size")
		}
		var event struct {
			Type        string          `json:"type"`
			Response    json.RawMessage `json:"response"`
			Item        json.RawMessage `json:"item"`
			ItemID      string          `json:"item_id"`
			OutputIndex *int            `json:"output_index"`
			Part        json.RawMessage `json:"part"`
			Status      json.RawMessage `json:"status"`
		}
		if json.Unmarshal(payload, &event) != nil {
			return fail(502, "bps_invalid_event", "BPS returned an invalid event")
		}
		switch event.Type {
		case "basispoints.response.metadata", "basispoints.response.heartbeat", "basispoints.response.upstream_sent", "basispoints.response.resume_token":
			continue
		case "response.failed", "response.incomplete", "error":
			code := 502
			if parsed, err := strconv.Atoi(string(event.Status)); err == nil && parsed >= 400 && parsed <= 599 {
				code = parsed
			}
			return fail(code, "bps_generation_failed", "BPS returned a terminal generation error")
		case "response.completed":
			response, err := relay.complete(event.Response, send)
			if err != nil {
				if errors.Is(err, errFunction) {
					return invalidFunction()
				}
				if errors.Is(err, errDelivery) {
					return fail(502, "bps_stream_delivery", errDelivery.Error())
				}
				return fail(502, "bps_invalid_terminal", errTerminal.Error())
			}
			event.Response = response
			if g.structured != nil && !g.structured.validate(response, buffered) {
				return fail(502, "bps_invalid_structured_output", "BPS completion did not match the requested JSON format")
			}
		case "response.created", "response.in_progress":
			var initial struct {
				Output []json.RawMessage `json:"output"`
			}
			if json.Unmarshal(event.Response, &initial) != nil || !textOutputItems(initial.Output) {
				return fail(502, "bps_unsupported_output", "BPS did not return a supported text response")
			}
		case "response.output_item.added", "response.output_item.done":
			var native functionCall
			if json.Unmarshal(event.Item, &native) == nil && native.Type == "function_call" {
				if event.OutputIndex == nil {
					return invalidFunction()
				}
				if event.Type == "response.output_item.added" {
					err = relay.start(native, *event.OutputIndex)
				} else if relay.started.ID == "" {
					err = relay.start(native, *event.OutputIndex)
				} else if native.ID != relay.started.ID || *event.OutputIndex != relay.index {
					err = errFunction
				}
				if err != nil {
					if errors.Is(err, errDelivery) {
						return fail(502, "bps_stream_delivery", errDelivery.Error())
					}
					return invalidFunction()
				}
				continue
			}
			if !textOutputItems([]json.RawMessage{event.Item}) {
				return fail(502, "bps_unsupported_output", "BPS returned unsupported content")
			}
		case "response.function_call_arguments.delta", "response.function_call_arguments.done":
			// Wait for the complete native item before exposing validated client arguments.
			if relay.started.ID == "" || relay.completed.ID != "" || event.ItemID != relay.started.ID ||
				event.OutputIndex == nil || *event.OutputIndex != relay.index {
				return invalidFunction()
			}
			continue
		case "response.content_part.added", "response.content_part.done":
			if !isTextPart(event.Part) {
				return fail(502, "bps_unsupported_output", "BPS returned unsupported content")
			}
		case "response.output_text.delta", "response.output_text.done",
			"response.refusal.delta", "response.refusal.done", "response.reasoning_summary_part.added", "response.reasoning_summary_part.done",
			"response.reasoning_summary_text.delta", "response.reasoning_summary_text.done":
		default:
			return fail(502, "bps_unsupported_event", "BPS returned an unsupported event")
		}
		// Cursor and resume fields are internal to the upstream transport.
		if len(relay.allowed) > 0 || len(event.Response) != 0 || bytes.Contains(payload, []byte("basispoints_")) {
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(payload, &fields)
			delete(fields, "basispoints_replay_cursor")
			delete(fields, "basispoints_resume_token")
			if len(relay.allowed) > 0 {
				fields["sequence_number"] = strconv.AppendInt(nil, int64(sequence), 10)
				sequence++
			}
			if len(event.Response) != 0 {
				var response map[string]json.RawMessage
				if json.Unmarshal(event.Response, &response) == nil && response != nil {
					response["parallel_tool_calls"] = json.RawMessage("false")
					event.Response, _ = json.Marshal(response)
					fields["response"] = event.Response
				}
			}
			payload, _ = json.Marshal(fields)
		}
		// Compact so a single upstream event always occupies one SSE data line.
		var compact bytes.Buffer
		if err := json.Compact(&compact, payload); err != nil || emit(compact.Bytes()) != nil {
			return fail(502, "bps_stream_delivery", "BPS event could not be delivered")
		}
		if event.Type == "response.completed" {
			if g.rememberOpaque != nil {
				var terminal struct {
					Output []json.RawMessage `json:"output"`
				}
				_ = json.Unmarshal(event.Response, &terminal)
				for _, item := range terminal.Output {
					var output struct {
						Encrypted string `json:"encrypted_content"`
					}
					if json.Unmarshal(item, &output) == nil && output.Encrypted != "" {
						g.rememberOpaque(sha256.Sum256([]byte(output.Encrypted)))
					}
				}
			}
			for _, payload := range buffered {
				if deliver(payload) != nil {
					return fail(502, "bps_stream_delivery", errDelivery.Error())
				}
			}
			return event.Response, nil
		}
	}
}

func textOutputItems(output []json.RawMessage) bool {
	for _, raw := range output {
		var item struct {
			Type    string            `json:"type"`
			Content []json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw, &item) != nil || (item.Type != "message" && item.Type != "reasoning" && item.Type != "compaction") {
			return false
		}
		for _, part := range item.Content {
			if !isTextPart(part) {
				return false
			}
		}
	}
	return true
}

func isTextPart(raw json.RawMessage) bool {
	var part struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &part) == nil &&
		(part.Type == "output_text" || part.Type == "refusal" || part.Type == "summary_text")
}
