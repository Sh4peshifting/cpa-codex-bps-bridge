package bridge

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

type message struct {
	Type    string           `json:"type"`
	Role    string           `json:"role"`
	Content []map[string]any `json:"content"`
}

func textMessage(role, text string) message {
	return message{"message", role, []map[string]any{{"type": "input_text", "text": text}}}
}

type preparedFrame struct {
	payload    []byte
	functions  map[string]string
	structured *structuredOutput
}

func prepareFrame(raw []byte, model string) (*preparedFrame, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 2<<20 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, errors.New("invalid Responses request")
	}
	for key, value := range fields {
		switch key {
		case "model", "input", "instructions", "stream", "reasoning", "reasoning_effort", "tools", "tool_choice", "text":
		case "store", "background", "parallel_tool_calls":
			if !bytes.Equal(value, []byte("false")) && !bytes.Equal(value, []byte("null")) {
				return nil, errors.New("BPS cannot preserve the requested Responses options")
			}
		case "include":
			var includes []string
			if json.Unmarshal(value, &includes) != nil || len(includes) > 1 ||
				len(includes) == 1 && includes[0] != "reasoning.encrypted_content" {
				return nil, errors.New("BPS does not support additional response fields")
			}
		default:
			return nil, errors.New("the request contains a Responses field unsupported by BPS")
		}
	}
	var requested string
	if json.Unmarshal(fields["model"], &requested) != nil || requested != model {
		return nil, errors.New("BPS upstream model must match the requested model")
	}

	functions, toolInstructions, err := prepareFunctions(fields["tools"], fields["tool_choice"])
	if err != nil {
		return nil, err
	}
	structured, outputInstructions, err := prepareStructured(fields["text"])
	if err != nil {
		return nil, err
	}
	if structured != nil && len(functions) > 0 {
		return nil, errors.New("BPS structured output cannot be combined with active tools")
	}
	var input []any
	if rawInstructions := fields["instructions"]; len(rawInstructions) > 0 {
		var instructions string
		if json.Unmarshal(rawInstructions, &instructions) != nil {
			return nil, errors.New("BPS instructions must be text")
		}
		if instructions != "" {
			input = append(input, textMessage("developer", instructions))
		}
	}
	if toolInstructions != "" {
		input = append(input, textMessage("developer", toolInstructions))
	}
	if outputInstructions != "" {
		input = append(input, textMessage("developer", outputInstructions))
	}
	var text string
	rawInput := bytes.TrimSpace(fields["input"])
	if len(rawInput) > 0 && rawInput[0] == '"' && json.Unmarshal(rawInput, &text) == nil {
		input = append(input, textMessage("user", text))
	} else {
		var items []map[string]json.RawMessage
		if json.Unmarshal(rawInput, &items) != nil || len(items) == 0 {
			return nil, errors.New("BPS requires text input or a full conversation history")
		}
		calls := make(map[string]string)
		var pending string
		for _, item := range items {
			var kind string
			_ = json.Unmarshal(item["type"], &kind)
			if kind == "function_call" || kind == "function_call_output" || kind == "custom_tool_call" || kind == "custom_tool_call_output" {
				converted, err := functionHistory(item, kind, calls, &pending)
				if err != nil {
					return nil, err
				}
				input = append(input, converted)
				continue
			}
			if kind == "reasoning" {
				converted, err := historyReasoning(item)
				if err != nil {
					return nil, err
				}
				input = append(input, converted)
				continue
			}
			converted, err := historyMessage(item)
			if err != nil {
				return nil, err
			}
			input = append(input, converted)
		}
		if pending != "" {
			return nil, errors.New("BPS tool history must include the result of each call")
		}
	}
	effort := "medium"
	if data := fields["reasoning"]; len(data) > 0 && !bytes.Equal(data, []byte("null")) {
		var reasoning map[string]json.RawMessage
		if json.Unmarshal(data, &reasoning) != nil || len(reasoning) != 1 ||
			json.Unmarshal(reasoning["effort"], &effort) != nil || len(fields["reasoning_effort"]) != 0 {
			return nil, errors.New("BPS only supports reasoning.effort")
		}
	} else if data := fields["reasoning_effort"]; len(data) > 0 && json.Unmarshal(data, &effort) != nil {
		return nil, errors.New("BPS reasoning effort must be text")
	}
	switch effort {
	case "low", "medium", "high", "xhigh", "max":
	default:
		return nil, errors.New("requested BPS reasoning effort is unsupported")
	}
	payload, err := json.Marshal(map[string]any{
		"type": "response.create", "basispoints_request_id": nonce(),
		"model": model, "model_selection": "explicit", "reasoning_effort": effort,
		"input": input, "stream": true, "store": false,
		"metadata": map[string]string{"task_id": nonce(), "turn_id": nonce(), "agent_iteration": "1"},
	})
	if len(payload) > 2<<20 {
		return nil, errors.New("converted BPS request exceeds the size limit")
	}
	return &preparedFrame{payload: payload, functions: functions, structured: structured}, err
}

func nonce() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func historyMessage(item map[string]json.RawMessage) (message, error) {
	var kind, role, text string
	for key := range item {
		switch key {
		case "type", "role", "content", "id", "status":
		default:
			return message{}, errors.New("BPS history requires complete messages")
		}
	}
	if status := item["status"]; len(status) > 0 && !bytes.Equal(status, []byte(`"completed"`)) {
		return message{}, errors.New("BPS history requires complete messages")
	}
	json.Unmarshal(item["type"], &kind)
	json.Unmarshal(item["role"], &role)
	if (kind != "" && kind != "message") || (role != "user" && role != "assistant" && role != "system" && role != "developer") {
		return message{}, errors.New("unsupported BPS history item")
	}
	raw := bytes.TrimSpace(item["content"])
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		return textMessage(role, text), nil
	}
	var list []map[string]json.RawMessage
	if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
		return message{}, errors.New("BPS history messages require content")
	}
	normalized := message{Type: "message", Role: role}
	for _, entry := range list {
		if json.Unmarshal(entry["type"], &kind) != nil {
			return message{}, errors.New("invalid BPS history content")
		}
		switch {
		case kind == "input_image" && role == "user":
			image, err := historyImage(entry)
			if err != nil {
				return message{}, err
			}
			normalized.Content = append(normalized.Content, image)
		case kind == "input_text" || kind == "output_text":
			if json.Unmarshal(entry["text"], &text) != nil {
				return message{}, errors.New("invalid BPS history text")
			}
			for key := range entry {
				if key != "type" && key != "text" && !(kind == "output_text" && (key == "annotations" || key == "logprobs")) {
					return message{}, errors.New("BPS received an unsupported text history field")
				}
			}
			normalized.Content = append(normalized.Content, map[string]any{"type": "input_text", "text": text})
		default:
			return message{}, errors.New("BPS history supports text and HTTPS user images")
		}
	}
	return normalized, nil
}

func historyImage(entry map[string]json.RawMessage) (map[string]any, error) {
	invalid := errors.New("BPS image input requires a public HTTPS URL and optional detail")
	var address string
	if json.Unmarshal(entry["image_url"], &address) != nil || len(address) > 8192 {
		return nil, invalid
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, invalid
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return nil, invalid
	}
	// Use public DNS names. The BPS service fetches the URL, so the plugin never resolves or downloads it.
	if _, err := netip.ParseAddr(host); err == nil {
		return nil, invalid
	}
	image := map[string]any{"type": "input_image", "image_url": address}
	for key, value := range entry {
		switch key {
		case "type", "image_url":
		case "detail":
			var detail string
			if json.Unmarshal(value, &detail) != nil || (detail != "auto" && detail != "low" && detail != "high") {
				return nil, invalid
			}
			image[key] = detail
		default:
			return nil, invalid
		}
	}
	return image, nil
}

func historyReasoning(item map[string]json.RawMessage) (map[string]any, error) {
	invalid := errors.New("BPS reasoning history requires upstream encrypted_content")
	for key := range item {
		switch key {
		case "type", "id", "summary", "encrypted_content":
		default:
			return nil, invalid
		}
	}
	var opaque string
	if json.Unmarshal(item["encrypted_content"], &opaque) != nil || opaque == "" {
		return nil, invalid
	}
	return map[string]any{"type": "reasoning", "summary": []any{}, "encrypted_content": opaque}, nil
}
