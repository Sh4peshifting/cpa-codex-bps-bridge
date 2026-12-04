package bridge

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
)

type message struct {
	Type    string    `json:"type"`
	Role    string    `json:"role"`
	Content []content `json:"content"`
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func textMessage(role, text string) message {
	return message{"message", role, []content{{"input_text", text}}}
}

func prepareFrame(raw []byte, model string) ([]byte, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 2<<20 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, errors.New("invalid Responses request")
	}
	for key, value := range fields {
		switch key {
		case "model", "input", "instructions", "stream", "reasoning", "reasoning_effort":
		case "store", "background", "parallel_tool_calls":
			if !bytes.Equal(value, []byte("false")) && !bytes.Equal(value, []byte("null")) {
				return nil, errors.New("BPS cannot preserve the requested Responses options")
			}
		case "tools", "include":
			if !bytes.Equal(value, []byte("[]")) && !bytes.Equal(value, []byte("null")) {
				return nil, errors.New("BPS supports text generation only in this version")
			}
		case "tool_choice":
			if !bytes.Equal(value, []byte(`"none"`)) && !bytes.Equal(value, []byte("null")) {
				return nil, errors.New("BPS tool selection is unavailable")
			}
		default:
			return nil, errors.New("the request contains a Responses field unsupported by BPS")
		}
	}
	var requested string
	if json.Unmarshal(fields["model"], &requested) != nil || requested != model {
		return nil, errors.New("BPS upstream model must match the requested model")
	}

	var input []message
	if rawInstructions := fields["instructions"]; len(rawInstructions) > 0 {
		var instructions string
		if json.Unmarshal(rawInstructions, &instructions) != nil {
			return nil, errors.New("BPS instructions must be text")
		}
		if instructions != "" {
			input = append(input, textMessage("developer", instructions))
		}
	}
	var text string
	rawInput := bytes.TrimSpace(fields["input"])
	if len(rawInput) > 0 && rawInput[0] == '"' && json.Unmarshal(rawInput, &text) == nil {
		input = append(input, textMessage("user", text))
	} else {
		var items []map[string]json.RawMessage
		if json.Unmarshal(rawInput, &items) != nil || len(items) == 0 {
			return nil, errors.New("BPS requires text input or a full text message history")
		}
		for _, item := range items {
			converted, err := historyMessage(item)
			if err != nil {
				return nil, err
			}
			input = append(input, converted)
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
	case "low", "medium", "high", "xhigh":
	default:
		return nil, errors.New("requested BPS reasoning effort is unsupported")
	}
	return json.Marshal(map[string]any{
		"type": "response.create", "basispoints_request_id": nonce(),
		"model": model, "model_selection": "explicit", "reasoning_effort": effort,
		"input": input, "stream": true, "store": false,
		"metadata": map[string]string{"task_id": nonce(), "turn_id": nonce(), "agent_iteration": "1"},
	})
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
		case "type", "role", "content":
		default:
			return message{}, errors.New("BPS history requires complete text messages")
		}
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
		return message{}, errors.New("BPS history must contain text content")
	}
	normalized := message{Type: "message", Role: role}
	for _, entry := range list {
		if len(entry) != 2 || json.Unmarshal(entry["type"], &kind) != nil ||
			(kind != "input_text" && kind != "output_text") || json.Unmarshal(entry["text"], &text) != nil {
			return message{}, errors.New("BPS history must contain text content only")
		}
		normalized.Content = append(normalized.Content, content{"input_text", text})
	}
	return normalized, nil
}
