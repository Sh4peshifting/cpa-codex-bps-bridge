package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
)

var errChat = errors.New("BPS received an unsupported Chat Completions request")

// Preserve supported client fields while converting Chat's nested messages,
// tools and output format to the same validation path as Responses.
func chatToResponses(raw []byte) ([]byte, error) {
	var request map[string]json.RawMessage
	if len(raw) > 2<<20 || json.Unmarshal(raw, &request) != nil || request == nil {
		return nil, errChat
	}
	body := make(map[string]any)
	for name, value := range request {
		switch name {
		case "model", "stream", "reasoning_effort", "parallel_tool_calls", "store":
			body[name] = value
		case "n":
			if !bytes.Equal(value, []byte("1")) {
				return nil, errChat
			}
		case "messages", "tools", "response_format", "tool_choice":
			// Converted below.
		default:
			return nil, errChat
		}
	}

	var messages []map[string]json.RawMessage
	if json.Unmarshal(request["messages"], &messages) != nil || len(messages) == 0 {
		return nil, errChat
	}
	input := make([]any, 0, len(messages))
	for _, message := range messages {
		items, err := chatMessage(message)
		if err != nil {
			return nil, err
		}
		input = append(input, items...)
	}
	body["input"] = input

	if data := request["tools"]; len(data) != 0 {
		var tools []map[string]json.RawMessage
		if json.Unmarshal(data, &tools) != nil {
			return nil, errChat
		}
		for i, tool := range tools {
			definition, err := chatFunction(tool)
			if err != nil || len(tool) != 2 {
				return nil, errChat
			}
			if _, exists := definition["type"]; exists {
				return nil, errChat
			}
			definition["type"] = json.RawMessage(`"function"`)
			tools[i] = definition
		}
		body["tools"] = tools
	}

	if choice := request["tool_choice"]; len(choice) != 0 {
		if choice[0] == '{' {
			var tool map[string]json.RawMessage
			if json.Unmarshal(choice, &tool) != nil || len(tool) != 2 {
				return nil, errChat
			}
			definition, err := chatFunction(tool)
			if err != nil || len(definition) != 1 || len(definition["name"]) == 0 {
				return nil, errChat
			}
			definition["type"] = tool["type"]
			body["tool_choice"] = definition
		} else {
			body["tool_choice"] = choice
		}
	}

	if data := request["response_format"]; len(data) != 0 && !bytes.Equal(data, []byte("null")) {
		var format map[string]json.RawMessage
		if json.Unmarshal(data, &format) != nil || format == nil {
			return nil, errChat
		}
		if bytes.Equal(format["type"], []byte(`"json_schema"`)) {
			var schema map[string]json.RawMessage
			if len(format) != 2 || json.Unmarshal(format["json_schema"], &schema) != nil || schema == nil {
				return nil, errChat
			}
			if _, exists := schema["type"]; exists {
				return nil, errChat
			}
			schema["type"] = format["type"]
			format = schema
		}
		body["text"] = map[string]any{"format": format}
	}
	return json.Marshal(body)
}

func chatFunction(tool map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	var definition map[string]json.RawMessage
	if !bytes.Equal(tool["type"], []byte(`"function"`)) ||
		json.Unmarshal(tool["function"], &definition) != nil || definition == nil {
		return nil, errChat
	}
	return definition, nil
}

func chatMessage(message map[string]json.RawMessage) ([]any, error) {
	var role string
	if json.Unmarshal(message["role"], &role) != nil {
		return nil, errChat
	}
	if role == "tool" {
		if len(message) != 3 {
			return nil, errChat
		}
		return []any{map[string]any{"type": "function_call_output", "call_id": message["tool_call_id"], "output": message["content"]}}, nil
	}
	for key := range message {
		if key != "role" && key != "content" && !(role == "assistant" && key == "tool_calls") {
			return nil, errChat
		}
	}
	var items []any
	raw := message["content"]
	if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if raw[0] == '[' {
			var parts []map[string]json.RawMessage
			if json.Unmarshal(raw, &parts) != nil {
				return nil, errChat
			}
			for i, part := range parts {
				if len(part) != 2 {
					return nil, errChat
				}
				switch {
				case bytes.Equal(part["type"], []byte(`"text"`)):
					if len(part["text"]) == 0 {
						return nil, errChat
					}
					part["type"] = json.RawMessage(`"input_text"`)
				case bytes.Equal(part["type"], []byte(`"image_url"`)):
					var image map[string]json.RawMessage
					if json.Unmarshal(part["image_url"], &image) != nil || len(image["url"]) == 0 {
						return nil, errChat
					}
					part = map[string]json.RawMessage{"type": json.RawMessage(`"input_image"`), "image_url": image["url"]}
					delete(image, "url")
					if detail, ok := image["detail"]; ok {
						part["detail"] = detail
						delete(image, "detail")
					}
					if len(image) != 0 {
						return nil, errChat
					}
					parts[i] = part
				default:
					return nil, errChat
				}
			}
			raw, _ = json.Marshal(parts)
		}
		items = append(items, map[string]any{"role": role, "content": raw})
	}
	if data := message["tool_calls"]; len(data) != 0 {
		var calls []map[string]json.RawMessage
		if json.Unmarshal(data, &calls) != nil || len(calls) > 1 {
			return nil, errChat
		}
		for _, call := range calls {
			definition, err := chatFunction(call)
			if err != nil || len(call) != 3 || len(definition) != 2 {
				return nil, errChat
			}
			items = append(items, map[string]any{"type": "function_call", "call_id": call["id"],
				"name": definition["name"], "arguments": definition["arguments"]})
		}
	}
	if len(items) == 0 {
		return nil, errChat
	}
	return items, nil
}
