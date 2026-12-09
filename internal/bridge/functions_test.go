package bridge

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestFunctionHistoryRequiresTextResultAndMatchingCall(t *testing.T) {
	const call = `{"type":"function_call","id":"fc_one","name":"lookup","arguments":"{\"value\":1}","call_id":"call_one"}`
	for _, tc := range []struct {
		history string
		valid   bool
	}{
		{call, false},
		{`{"type":"function_call_output","call_id":"call_one","output":"orphan"}`, false},
		{call + `,{"type":"function_call_output","call_id":"call_two","output":"mismatch"}`, false},
		{call + `,{"type":"function_call_output","call_id":"call_one","output":[{"type":"input_image","image_url":"https://example.test"}]}`, false},
		{call + `,{"type":"function_call_output","call_id":"call_one","output":[{"type":"input_text","text":"done"}]}`, true},
	} {
		_, err := prepareFrame([]byte(`{"model":"fixture","input":[`+tc.history+`]}`), "fixture")
		if (err == nil) != tc.valid {
			t.Errorf("history %s returned %v", tc.history, err)
		}
	}
}

func TestNativeFunctionRelayOnlyEmitsDeclaredJSONCalls(t *testing.T) {
	for _, tc := range []struct {
		code  string
		valid bool
	}{
		{`{"name":"lookup","arguments":{"value":1}}`, true},
		{`{"name":"different","arguments":{"value":1}}`, false},
		{`{"name":"lookup","arguments":"{\"value\":1}"}`, false},
		{`{"name":"lookup","arguments":null}`, false},
		{`{"name":"lookup","arguments":{},"extra":true}`, false},
		{`arbitrary script text`, false},
	} {
		outer, err := json.Marshal(map[string]string{"code": tc.code})
		if err != nil {
			t.Fatal(err)
		}
		call := functionCall{Type: "function_call", ID: "fc_one", CallID: "call_one", Name: nativeFunction,
			Status: "completed", Arguments: string(outer)}
		r := functionRelay{allowed: map[string]string{"lookup": "function"}}
		emitted := 0
		emit := func(map[string]any) error { emitted++; return nil }
		translated, err := r.finish(call, 0, emit)
		if !tc.valid {
			if !errors.Is(err, errFunction) || emitted != 0 {
				t.Errorf("invalid native call code %q produced %d events, returned %v", tc.code, emitted, err)
			}
			continue
		}
		if err != nil || emitted != 4 || translated.Name != "lookup" || translated.Arguments != `{"value":1}` ||
			translated.CallID != call.CallID {
			t.Fatalf("valid native call produced %+v, %d events, and %v", translated, emitted, err)
		}
		if _, err := r.finish(call, 0, emit); err != nil || emitted != 4 {
			t.Fatalf("repeated terminal item produced new events or returned %v", err)
		}
		call.ID = "fc_two"
		if _, err := r.finish(call, 1, emit); !errors.Is(err, errFunction) || emitted != 4 {
			t.Fatalf("second native call produced new events or returned %v", err)
		}
	}
}

func TestNamedToolSelectionWaitsForValidTerminalOutput(t *testing.T) {
	tools, err := prepareFunctions(
		[]byte(`[{"type":"function","name":"lookup"},{"type":"function","name":"another"}]`),
		[]byte(`{"type":"function","name":"lookup"}`))
	if err != nil || !tools.required || len(tools.allowed) != 1 || tools.allowed["lookup"] != "function" {
		t.Fatalf("unexpected tool choice: %+v, %v", tools, err)
	}
	arguments := encode(t, map[string]string{"code": `{"name":"lookup","arguments":{}}`})
	call := functionCall{Type: "function_call", ID: "fc", CallID: "call", Name: nativeFunction,
		Status: "completed", Arguments: string(arguments)}
	terminal := map[string]any{"id": "resp", "status": "completed", "output": []any{call}}
	sent := 0
	emit := func(map[string]any) error { sent++; return nil }
	valid := functionRelay{allowed: tools.allowed, required: tools.required}
	if _, err := valid.complete(encode(t, terminal), emit); err != nil || sent != 4 {
		t.Fatalf("fixture tool emitted %d events, error %v", sent, err)
	}
	sent = 0
	invalid := functionRelay{allowed: tools.allowed, required: tools.required}
	terminal["output"] = []any{call, map[string]string{"type": "computer_call"}}
	if _, err := invalid.complete(encode(t, terminal), emit); !errors.Is(err, errTerminal) || sent != 0 {
		t.Fatalf("released %d events from an invalid terminal response, error %v", sent, err)
	}
}
