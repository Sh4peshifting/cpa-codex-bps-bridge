package bridge

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"
)

func TestStructuredOutputValidatesLocalReferencesAndEveryTextRepresentation(t *testing.T) {
	config := []byte(`{"format":{"type":"json_schema","name":"result","schema":{"$defs":{"value":{"type":"boolean"}},"type":"object","properties":{"ok":{"$ref":"#/$defs/value"}},"required":["ok"]}}}`)
	format, _, err := prepareStructured(config)
	if err != nil {
		t.Fatal(err)
	}
	terminal := []byte(`{"output":[{"type":"message","id":"msg_1","content":[{"type":"output_text","text":"{\"ok\":true}"}]}]}`)
	part := func(kind, fields string) []byte {
		return fmt.Appendf(nil, `{"type":%q,"item_id":"msg_1","output_index":0,"content_index":0,%s}`, kind, fields)
	}
	matching := [][]byte{
		part("response.output_text.delta", `"delta":"{\"ok\":"`),
		part("response.output_text.delta", `"delta":"true}"`),
		part("response.output_text.done", `"text":"{\"ok\":true}"`),
	}
	if !format.validate(terminal, matching) {
		t.Fatal("valid structured JSON and deltas rejected")
	}
	for _, mismatch := range [][]byte{
		part("response.content_part.done", `"part":{"type":"output_text","text":"wrong"}`),
		part("response.output_text.done", `"text":"wrong"`),
		[]byte(`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","content":[{"type":"output_text","text":"wrong"}]}}`),
	} {
		if format.validate(terminal, append(matching, mismatch)) {
			t.Fatalf("conflicting text representation accepted: %s", mismatch)
		}
	}
	if _, _, err := prepareStructured([]byte(`{"format":{"type":"json_schema","name":"result","schema":{"$ref":"https://other.invalid/schema"}}}`)); err == nil {
		t.Fatal("external JSON Schema reference accepted")
	}
}

func TestCompatibilityRejectsUnsupportedInputBeforeDispatch(t *testing.T) {
	for _, input := range []string{
		`[{"type":"item_reference","id":"remote_item"}]`,
		`[{"type":"reasoning","id":"from-another-api","summary":[]}]`,
		`[{"role":"user","content":[{"type":"input_image","image_url":"http://images.example/file.png"}]}]`,
		`[{"role":"user","content":[{"type":"input_image","image_url":"https://127.0.0.1/admin"}]}]`,
		`[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,data"}]}]`,
		`[{"type":"custom_tool_call","call_id":"call_1","name":"one","input":"x"},{"type":"function_call","call_id":"call_2","name":"two","arguments":"{}"}]`,
	} {
		if _, err := prepareFrame(fmt.Appendf(nil, `{"model":"fixture","input":%s}`, input), "fixture"); err == nil {
			t.Fatalf("unsupported input was accepted: %s", input)
		}
	}
	for _, option := range []string{`"n":2`, `"temperature":0.7`} {
		raw := fmt.Appendf(nil, `{"model":"fixture","messages":[{"role":"user","content":"hello"}],%s}`, option)
		converted, err := chatToResponses(raw)
		if err == nil {
			_, err = prepareFrame(converted, "fixture")
		}
		if err == nil {
			t.Fatalf("unsupported Chat option was accepted: %s", option)
		}
	}
}

func TestGenerationHandshakeRetriesOnlyBeforeDispatch(t *testing.T) {
	for _, mode := range []struct {
		name   string
		status int
		dials  int32
	}{
		{"bad gateway", http.StatusBadGateway, 2},
		{"unavailable", http.StatusServiceUnavailable, 2},
		{"gateway timeout", http.StatusGatewayTimeout, 2},
		{"upstream rate limit", http.StatusTooManyRequests, 1},
		{"unauthorized", http.StatusUnauthorized, 1},
	} {
		t.Run(mode.name, func(t *testing.T) {
			var dials, frames atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if dials.Add(1) == 1 {
					w.WriteHeader(mode.status)
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				if _, _, err := conn.Read(r.Context()); err == nil {
					frames.Add(1)
					_ = conn.Write(r.Context(), websocket.MessageText, []byte("ok"))
				}
			}))
			defer server.Close()
			p := New("test", nil)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			conn, reply, err := p.dialGeneration(ctx, "wss"+strings.TrimPrefix(server.URL, "https"),
				&websocket.DialOptions{HTTPClient: server.Client()})
			if mode.dials == 1 {
				if err == nil || reply == nil || reply.StatusCode != mode.status || frames.Load() != 0 {
					t.Fatalf("unexpected result for permanent failure: %v %v, %d frames", reply, err, frames.Load())
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer conn.CloseNow()
				if err := conn.Write(ctx, websocket.MessageText, []byte("test frame")); err != nil {
					t.Fatal(err)
				}
				if _, _, err := conn.Read(ctx); err != nil || frames.Load() != 1 {
					t.Fatalf("expected one frame after retry: %v, %d frames", err, frames.Load())
				}
			}
			if got := dials.Load(); got != mode.dials {
				t.Fatalf("got %d handshakes, want %d", got, mode.dials)
			}
		})
	}
}

func TestGenerationStartLimiterRespectsRequestDeadline(t *testing.T) {
	p := New("test", nil)
	p.starts = rate.NewLimiter(rate.Every(time.Hour), 1)
	if !p.starts.Allow() {
		t.Fatal("could not exhaust initial burst")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, reply, err := p.dialGeneration(ctx, "wss://127.0.0.1:1", &websocket.DialOptions{})
	if !errors.Is(err, context.DeadlineExceeded) || reply != nil {
		t.Fatalf("expected local start limit to stop before dialing, got %v %v", reply, err)
	}
}

func TestResponsesWebSocketFollowsHostAccountForPortableHistory(t *testing.T) {
	var sessions socketSessions
	now := time.Now()
	const challenge = "MDEyMzQ1Njc4OWFiY2RlZg=="
	first := credential{BoundIndex: "one", Identity: accountIdentity{Account: "first"}}
	other := credential{BoundIndex: "two", Identity: accountIdentity{Account: "second"}}
	if status := sessions.open(challenge, "key digest", now); status != 0 {
		t.Fatalf("upgrade failed with status %d", status)
	}
	if got := sessions.bind(challenge, "key digest", "host socket", first, nil, now); got != socketAccepted {
		t.Fatal("could not bind the first WebSocket turn")
	}
	digest := sha256.Sum256([]byte("opaque reasoning"))
	sessions.remember(challenge, "host socket", socketOwner{first.BoundIndex, first.Identity}, digest)
	history := [][sha256.Size]byte{digest}
	if got := sessions.bind(challenge, "key digest", "host socket", first, history, now); got != socketAccepted {
		t.Fatal("the original account could not use its opaque history")
	}
	if got := sessions.bind(challenge, "key digest", "host socket", other, history, now); got != socketOpaqueHistory {
		t.Fatal("opaque history could be sent to a different account")
	}
	if got := sessions.bind(challenge, "key digest", "host socket", other, nil, now); got != socketAccepted {
		t.Fatal("portable full history could not follow the host's new account")
	}
	if got := sessions.bind(challenge, "key digest", "different connection", first, nil, now); got != socketInvalid {
		t.Fatal("different host connection could claim the same session")
	}
	now = now.Add(socketIdleTimeout)
	if got := sessions.bind(challenge, "key digest", "host socket", first, nil, now); got != socketInvalid {
		t.Fatal("expired WebSocket session could bind again without an upgrade")
	}
}
