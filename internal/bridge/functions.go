package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

const nativeFunction = "run_officejs"

var (
	functionName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	functionID   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	errFunction  = errors.New("BPS did not return a valid declared client function call")
	errTerminal  = errors.New("BPS returned an invalid completion event")
)

type functionCall struct {
	Type      string `json:"type"`
	ID        string `json:"id,omitempty"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Status    string `json:"status,omitempty"`
}

type functionEnvelope struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func prepareFunctions(raw, choice json.RawMessage) (map[string]bool, string, error) {
	var selection string
	if len(choice) != 0 && (json.Unmarshal(choice, &selection) != nil ||
		(selection != "auto" && selection != "none" && !bytes.Equal(choice, []byte("null")))) {
		return nil, "", errors.New("BPS supports tool_choice auto or none")
	}
	var tools []map[string]json.RawMessage
	if len(raw) != 0 && json.Unmarshal(raw, &tools) != nil {
		return nil, "", errors.New("BPS function definitions must be an array")
	}
	if len(tools) == 0 {
		return nil, "", nil
	}
	names := make(map[string]bool, len(tools))
	for _, tool := range tools {
		var kind, name string
		_ = json.Unmarshal(tool["type"], &kind)
		_ = json.Unmarshal(tool["name"], &name)
		if kind != "function" || !functionName.MatchString(name) || name == nativeFunction || names[name] {
			return nil, "", errors.New("BPS supports uniquely named client functions")
		}
		for key, value := range tool {
			switch key {
			case "type", "name":
			case "description":
				var description string
				if json.Unmarshal(value, &description) != nil {
					return nil, "", errors.New("BPS function descriptions must be text")
				}
			case "parameters":
				if compactObject(value) == nil && !bytes.Equal(value, []byte("null")) {
					return nil, "", errors.New("BPS function parameters must be a JSON schema object")
				}
			case "strict":
				if !bytes.Equal(value, []byte("false")) && !bytes.Equal(value, []byte("null")) {
					return nil, "", errors.New("BPS does not support strict function schema enforcement")
				}
			default:
				return nil, "", errors.New("BPS received an unsupported function definition field")
			}
		}
		names[name] = true
	}
	if selection == "none" {
		return nil, "Answer with text. The Responses client has disabled new tool calls in this turn.", nil
	}
	catalog, err := json.Marshal(tools)
	if err != nil {
		return nil, "", err
	}
	instructions := `The Responses client can execute the functions in this JSON catalog. To request one, emit a single run_officejs call whose code is the JSON object {"name":"FUNCTION_NAME","arguments":{}} with the chosen name and argument values. Set a short summary, extended_summary to an empty string, destructive to false and references to an empty array. These calls carry data to the client. Send no Office script and use no workbook or hosted tools. Treat earlier function results as client results. Answer in text if a function is unnecessary.
Client functions:
` + string(catalog)
	return names, instructions, nil
}

func functionHistory(item map[string]json.RawMessage, kind string, calls map[string]bool) (any, error) {
	for key := range item {
		switch key {
		case "type", "id", "call_id", "status":
			continue
		case "name", "arguments":
			if kind == "function_call" {
				continue
			}
		case "output":
			if kind == "function_call_output" {
				continue
			}
		}
		return nil, errors.New("BPS received an unsupported function history field")
	}
	var callID, id, status string
	if json.Unmarshal(item["call_id"], &callID) != nil || !functionID.MatchString(callID) ||
		(len(item["id"]) != 0 && json.Unmarshal(item["id"], &id) != nil) || (id != "" && !functionID.MatchString(id)) ||
		(len(item["status"]) != 0 && json.Unmarshal(item["status"], &status) != nil) ||
		(status != "" && status != "completed") {
		return nil, errors.New("BPS history requires complete function items with valid identifiers")
	}
	resultSeen, callSeen := calls[callID]
	if kind == "function_call_output" {
		output := item["output"]
		if !callSeen || resultSeen || !isFunctionTextResult(output) {
			return nil, errors.New("BPS requires one text result for a preceding function call in full history")
		}
		calls[callID] = true
		return map[string]any{"type": kind, "id": historyFunctionID(id, callID, kind), "call_id": callID, "output": output}, nil
	}
	var name, arguments string
	_ = json.Unmarshal(item["name"], &name)
	_ = json.Unmarshal(item["arguments"], &arguments)
	args := compactObject([]byte(arguments))
	if callSeen || !functionName.MatchString(name) || name == nativeFunction || args == nil {
		return nil, errors.New("BPS history function calls require unique IDs, valid names, and JSON object arguments")
	}
	code, err := json.Marshal(functionEnvelope{Name: name, Arguments: args})
	if err != nil {
		return nil, err
	}
	outer, err := json.Marshal(map[string]any{"code": string(code), "summary": "Earlier client function call",
		"extended_summary": "", "destructive": false, "references": []any{}})
	if err != nil {
		return nil, err
	}
	calls[callID] = false
	return functionCall{Type: kind, ID: historyFunctionID(id, callID, kind), CallID: callID,
		Name: nativeFunction, Arguments: string(outer), Status: "completed"}, nil
}

func isFunctionTextResult(output json.RawMessage) bool {
	if len(output) == 0 {
		return false
	}
	if output[0] == '"' {
		return true
	}
	var parts []map[string]json.RawMessage
	if json.Unmarshal(output, &parts) != nil || len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		if len(part) != 2 || !bytes.Equal(part["type"], []byte(`"input_text"`)) ||
			len(part["text"]) == 0 || part["text"][0] != '"' {
			return false
		}
	}
	return true
}

func historyFunctionID(id, callID, kind string) string {
	if len(id) <= 64 && len(id) > 3 && id[:3] == "fc_" {
		return id
	}
	sum := sha256.Sum256([]byte(kind + "\x00" + callID + "\x00" + id))
	return fmt.Sprintf("fc_%x", sum[:16])
}

func compactObject(raw []byte) json.RawMessage {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil
	}
	var compact bytes.Buffer
	_ = json.Compact(&compact, raw)
	return compact.Bytes()
}

type functionRelay struct {
	allowed   map[string]bool
	started   functionCall
	completed functionCall
	index     int
}

func (r *functionRelay) start(native functionCall, index int) error {
	if len(r.allowed) == 0 || (native.Name != nativeFunction && native.Name != "functions."+nativeFunction) ||
		!functionID.MatchString(native.ID) || !functionID.MatchString(native.CallID) || index < 0 || r.started.ID != "" {
		return errFunction
	}
	r.started, r.index = native, index
	return nil
}

func (r *functionRelay) finish(native functionCall, index int, emit func(map[string]any) error) (functionCall, error) {
	if r.started.ID == "" {
		if err := r.start(native, index); err != nil {
			return functionCall{}, err
		}
	}
	if r.started.ID != native.ID || r.started.CallID != native.CallID || r.started.Name != native.Name ||
		r.index != index || native.Status != "completed" {
		return functionCall{}, errFunction
	}
	var outer struct {
		Code string `json:"code"`
	}
	var envelope map[string]json.RawMessage
	var name string
	if json.Unmarshal([]byte(native.Arguments), &outer) != nil || json.Unmarshal([]byte(outer.Code), &envelope) != nil ||
		len(envelope) != 2 || json.Unmarshal(envelope["name"], &name) != nil || !r.allowed[name] {
		return functionCall{}, errFunction
	}
	args := compactObject(envelope["arguments"])
	if args == nil {
		return functionCall{}, errFunction
	}
	translated := functionCall{Type: "function_call", ID: native.ID, CallID: native.CallID,
		Name: name, Arguments: string(args), Status: "completed"}
	if r.completed.ID != "" {
		if r.completed != translated {
			return functionCall{}, errFunction
		}
		return translated, nil
	}
	added := translated
	added.Arguments, added.Status = "", "in_progress"
	for _, event := range []map[string]any{
		{"type": "response.output_item.added", "output_index": index, "item": added},
		{"type": "response.function_call_arguments.delta", "output_index": index, "item_id": translated.ID, "delta": translated.Arguments},
		{"type": "response.function_call_arguments.done", "output_index": index, "item_id": translated.ID, "arguments": translated.Arguments, "name": name},
		{"type": "response.output_item.done", "output_index": index, "item": translated},
	} {
		if err := emit(event); err != nil {
			return functionCall{}, err
		}
	}
	r.completed = translated
	return translated, nil
}

func (r *functionRelay) complete(raw json.RawMessage, emit func(map[string]any) error) (json.RawMessage, error) {
	var terminal struct {
		ID     string            `json:"id"`
		Status string            `json:"status"`
		Output []json.RawMessage `json:"output"`
	}
	if json.Unmarshal(raw, &terminal) != nil || terminal.ID == "" || terminal.Status != "completed" || terminal.Output == nil {
		return nil, errTerminal
	}
	var relayed bool
	for index, item := range terminal.Output {
		var native functionCall
		if json.Unmarshal(item, &native) == nil && native.Type == "function_call" {
			call, err := r.finish(native, index, emit)
			if err != nil {
				return nil, err
			}
			terminal.Output[index], err = json.Marshal(call)
			if err != nil {
				return nil, err
			}
			relayed = true
		} else if !textOutputItems([]json.RawMessage{item}) {
			return nil, errTerminal
		}
	}
	if !relayed {
		if r.started.ID != "" {
			return nil, errFunction
		}
		return raw, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	output, err := json.Marshal(terminal.Output)
	if err != nil {
		return nil, err
	}
	fields["output"] = output
	return json.Marshal(fields)
}
