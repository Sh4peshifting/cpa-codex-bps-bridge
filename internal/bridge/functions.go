package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	nativeFunction = "run_officejs"
	customMarker   = "codex2api.custom/"
)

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
	Arguments string `json:"arguments,omitempty"`
	Input     string `json:"input,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Status    string `json:"status,omitempty"`
}

type functionEnvelope struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolPlan struct {
	allowed      map[string]string
	instructions string
	required     bool
}

func prepareFunctions(raw, choice json.RawMessage) (toolPlan, error) {
	var plan toolPlan
	var tools []map[string]json.RawMessage
	if len(raw) != 0 && json.Unmarshal(raw, &tools) != nil {
		return plan, errors.New("BPS tool definitions must be an array")
	}
	names := make(map[string]string)
	if err := collectTools(tools, "", 0, names); err != nil {
		return plan, err
	}
	var selected string
	switch string(choice) {
	case "", "null", `"auto"`:
	case `"none"`:
		if len(tools) != 0 {
			plan.instructions = "Answer with text. The Responses client has disabled new tool calls in this turn."
		}
		return plan, nil
	case `"required"`:
		plan.required = true
	default:
		var named struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		}
		if !validObject(choice, &named) || (named.Type != "function" && named.Type != "custom") {
			return plan, errors.New("BPS supports auto, none, required or a named client tool")
		}
		selected = qualifiedToolName(named.Namespace, named.Name)
		if names[selected] != named.Type {
			return plan, errors.New("BPS tool_choice must identify a declared client tool")
		}
		names = map[string]string{selected: named.Type}
		plan.required = true
	}
	if len(names) == 0 {
		if plan.required {
			return plan, errors.New("BPS tool_choice requires a declared client tool")
		}
		return plan, nil
	}
	catalog, err := json.Marshal(tools)
	if err != nil {
		return plan, err
	}
	instructions := `The client can execute tools from this JSON catalog. Use at most one run_officejs call at a time. Refer to namespaced tools as namespace.name (for example reports.lookup).
For a function, put the JSON object {"name":"CATALOG_NAME","arguments":{}} in code and use a short summary. For a custom tool, set summary to exactly codex2api.custom/CATALOG_NAME and put the exact text input in code without wrapping it in JSON or Markdown.
In both cases set extended_summary to an empty string, destructive to false, and references to an empty array. Do not send Office scripts or use workbook or hosted tools. Tool results in the conversation come from the client. Answer in text if no tool is needed.
Client tools:
` + string(catalog)
	if selected != "" {
		instructions += "\nCall only this tool: " + selected + "."
	} else if plan.required {
		instructions += "\nMake exactly one client tool call."
	}
	plan.allowed, plan.instructions = names, instructions
	return plan, nil
}

func collectTools(tools []map[string]json.RawMessage, namespace string, depth int, names map[string]string) error {
	invalid := errors.New("BPS supports unique function, custom and namespace tool definitions")
	if depth > 8 {
		return invalid
	}
	for _, tool := range tools {
		var kind, name string
		if json.Unmarshal(tool["type"], &kind) != nil || json.Unmarshal(tool["name"], &name) != nil ||
			!functionName.MatchString(name) || name == nativeFunction {
			return invalid
		}
		fullName := qualifiedToolName(namespace, name)
		switch kind {
		case "namespace":
			var children []map[string]json.RawMessage
			if json.Unmarshal(tool["tools"], &children) != nil || len(children) == 0 {
				return invalid
			}
			if err := collectTools(children, fullName, depth+1, names); err != nil {
				return err
			}
		case "function", "custom":
			if _, exists := names[fullName]; exists {
				return invalid
			}
			names[fullName] = kind
		default:
			return invalid
		}
		for key, value := range tool {
			switch key {
			case "type", "name":
			case "description":
				if len(value) == 0 || value[0] != '"' {
					return invalid
				}
			case "parameters":
				if kind != "function" || (compactObject(value) == nil && !bytes.Equal(value, []byte("null"))) {
					return invalid
				}
			case "strict":
				if kind != "function" || (!bytes.Equal(value, []byte("false")) && !bytes.Equal(value, []byte("null"))) {
					return errors.New("BPS does not support strict function schema enforcement")
				}
			case "tools":
				if kind != "namespace" {
					return invalid
				}
			case "format":
				if kind != "custom" || !validCustomFormat(value) {
					return errors.New("BPS custom tools support text and grammar formats")
				}
			default:
				return invalid
			}
		}
	}
	return nil
}

func qualifiedToolName(namespace, name string) string {
	if namespace == "" {
		return name
	}
	return namespace + "." + name
}

func validCustomFormat(raw json.RawMessage) bool {
	if bytes.Equal(raw, []byte("null")) {
		return true
	}
	var format map[string]json.RawMessage
	if json.Unmarshal(raw, &format) != nil {
		return false
	}
	switch string(format["type"]) {
	case `"text"`:
		return len(format) == 1
	case `"grammar"`:
		var definition string
		return len(format) == 3 && json.Unmarshal(format["definition"], &definition) == nil && definition != "" &&
			(string(format["syntax"]) == `"lark"` || string(format["syntax"]) == `"regex"`)
	}
	return false
}

func functionHistory(item map[string]json.RawMessage, kind string, calls map[string]string, pending *string) (any, error) {
	result := kind == "function_call_output" || kind == "custom_tool_call_output"
	for key := range item {
		switch key {
		case "type", "id", "call_id", "status":
			continue
		case "name", "namespace":
			if !result {
				continue
			}
		case "arguments":
			if kind == "function_call" {
				continue
			}
		case "input":
			if kind == "custom_tool_call" {
				continue
			}
		case "output":
			if result {
				continue
			}
		}
		return nil, errors.New("BPS received an unsupported tool history field")
	}
	var callID, id, status string
	if json.Unmarshal(item["call_id"], &callID) != nil || !functionID.MatchString(callID) ||
		(len(item["id"]) != 0 && json.Unmarshal(item["id"], &id) != nil) || (id != "" && !functionID.MatchString(id)) ||
		(len(item["status"]) != 0 && json.Unmarshal(item["status"], &status) != nil) ||
		(status != "" && status != "completed") {
		return nil, errors.New("BPS history requires complete tool items with valid identifiers")
	}
	prior, seen := calls[callID]
	if result {
		output := item["output"]
		if *pending != callID || prior+"_output" != kind || !isFunctionTextResult(output) {
			return nil, errors.New("BPS requires one matching text result for each preceding tool call")
		}
		*pending = ""
		return map[string]any{"type": "function_call_output", "id": historyFunctionID(id, callID, kind), "call_id": callID, "output": output}, nil
	}
	var name, namespace, input string
	_ = json.Unmarshal(item["name"], &name)
	if raw := item["namespace"]; len(raw) != 0 && json.Unmarshal(raw, &namespace) != nil {
		return nil, errFunction
	}
	for _, component := range strings.Split(qualifiedToolName(namespace, name), ".") {
		if !functionName.MatchString(component) || component == nativeFunction {
			return nil, errFunction
		}
	}
	if seen || *pending != "" || !functionName.MatchString(name) {
		return nil, errors.New("BPS history requires serial tool calls with unique IDs")
	}
	fullName := qualifiedToolName(namespace, name)
	summary := "Earlier client function call"
	switch kind {
	case "function_call":
		var arguments string
		_ = json.Unmarshal(item["arguments"], &arguments)
		args := compactObject([]byte(arguments))
		if args == nil {
			return nil, errors.New("BPS history function arguments must be a JSON object")
		}
		code, err := json.Marshal(functionEnvelope{Name: fullName, Arguments: args})
		if err != nil {
			return nil, err
		}
		input = string(code)
	case "custom_tool_call":
		raw := item["input"]
		if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &input) != nil {
			return nil, errors.New("BPS custom tool history requires text input")
		}
		summary = customMarker + fullName
	}
	outer, err := json.Marshal(map[string]any{"code": input, "summary": summary,
		"extended_summary": "", "destructive": false, "references": []any{}})
	if err != nil {
		return nil, err
	}
	calls[callID] = kind
	*pending = callID
	return functionCall{Type: "function_call", ID: historyFunctionID(id, callID, kind), CallID: callID,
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
	required  bool
	allowed   map[string]string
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
		Code    *string `json:"code"`
		Summary string  `json:"summary"`
	}
	if json.Unmarshal([]byte(native.Arguments), &outer) != nil || outer.Code == nil {
		return functionCall{}, errFunction
	}
	translated := functionCall{ID: native.ID, CallID: native.CallID, Status: "completed"}
	fullName, custom := strings.CutPrefix(outer.Summary, customMarker)
	if custom {
		if r.allowed[fullName] != "custom" {
			return functionCall{}, errFunction
		}
		translated.Type, translated.Input = "custom_tool_call", *outer.Code
	} else {
		var envelope map[string]json.RawMessage
		if json.Unmarshal([]byte(*outer.Code), &envelope) != nil || len(envelope) != 2 ||
			json.Unmarshal(envelope["name"], &fullName) != nil || r.allowed[fullName] != "function" {
			return functionCall{}, errFunction
		}
		args := compactObject(envelope["arguments"])
		if args == nil {
			return functionCall{}, errFunction
		}
		translated.Type, translated.Arguments = "function_call", string(args)
	}
	translated.Name = fullName
	if cut := strings.LastIndexByte(fullName, '.'); cut >= 0 {
		translated.Namespace, translated.Name = fullName[:cut], fullName[cut+1:]
	}
	if r.completed.ID != "" {
		if r.completed != translated {
			return functionCall{}, errFunction
		}
		return translated, nil
	}
	added := translated
	added.Arguments, added.Input, added.Status = "", "", "in_progress"
	eventPrefix, field, value := "response.function_call_arguments.", "arguments", translated.Arguments
	if custom {
		eventPrefix, field, value = "response.custom_tool_call_input.", "input", translated.Input
	}
	for _, event := range []map[string]any{
		{"type": "response.output_item.added", "output_index": index, "item": clientCallItem(added)},
		{"type": eventPrefix + "delta", "output_index": index, "item_id": translated.ID, "delta": value},
		{"type": eventPrefix + "done", "output_index": index, "item_id": translated.ID, field: value, "name": translated.Name},
		{"type": "response.output_item.done", "output_index": index, "item": clientCallItem(translated)},
	} {
		if err := emit(event); err != nil {
			return functionCall{}, err
		}
	}
	r.completed = translated
	return translated, nil
}

// Both tool item types require their own input field, including an empty value.
func clientCallItem(call functionCall) map[string]any {
	item := map[string]any{"type": call.Type, "id": call.ID, "call_id": call.CallID,
		"name": call.Name, "status": call.Status}
	if call.Namespace != "" {
		item["namespace"] = call.Namespace
	}
	if call.Type == "custom_tool_call" {
		item["input"] = call.Input
	} else {
		item["arguments"] = call.Arguments
	}
	return item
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
	var events []map[string]any
	for index, item := range terminal.Output {
		var native functionCall
		if json.Unmarshal(item, &native) == nil && native.Type == "function_call" {
			call, err := r.finish(native, index, func(event map[string]any) error {
				events = append(events, event)
				return nil
			})
			if err != nil {
				return nil, err
			}
			terminal.Output[index], err = json.Marshal(clientCallItem(call))
			if err != nil {
				return nil, err
			}
		} else if !textOutputItems([]json.RawMessage{item}) {
			return nil, errTerminal
		}
	}
	if len(events) == 0 {
		if r.started.ID != "" || r.required {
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
	translated, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		if err := emit(event); err != nil {
			return nil, err
		}
	}
	return translated, nil
}
