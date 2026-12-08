package bridge

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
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
	tools      toolPlan
	structured *structuredOutput
	opaque     [][sha256.Size]byte
}

func prepareFrame(raw []byte, model string) (*preparedFrame, error) {
	return prepareMappedFrame(raw, model, &settings{}, "")
}

func prepareMappedFrame(raw []byte, model string, cfg *settings, scope string) (*preparedFrame, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 2<<20 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, errors.New("invalid Responses request")
	}
	for key, value := range fields {
		switch key {
		case "model", "input", "instructions", "stream", "reasoning", "reasoning_effort", "tools", "tool_choice", "text", "context_management", "prompt_cache_key":
		case "store", "background":
			if !bytes.Equal(value, []byte("false")) && !bytes.Equal(value, []byte("null")) {
				return nil, errors.New("BPS cannot preserve the requested Responses options")
			}
		case "parallel_tool_calls":
			if string(value) != "true" && string(value) != "false" && string(value) != "null" {
				return nil, errors.New("parallel_tool_calls must be a boolean")
			}
		case "service_tier":
			if string(value) != `"auto"` && string(value) != `"default"` && string(value) != "null" {
				return nil, errors.New("BPS supports the default service tier")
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
	if json.Unmarshal(fields["model"], &requested) != nil || cfg.upstreamModel(requested) != model {
		return nil, errors.New("BPS upstream model does not match the requested model mapping")
	}

	tools, err := prepareFunctions(fields["tools"], fields["tool_choice"])
	if err != nil {
		return nil, err
	}
	structured, outputInstructions, err := prepareStructured(fields["text"])
	if err != nil {
		return nil, err
	}
	if structured != nil && len(tools.allowed) > 0 {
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
	if tools.instructions != "" {
		input = append(input, textMessage("developer", tools.instructions))
	}
	if outputInstructions != "" {
		input = append(input, textMessage("developer", outputInstructions))
	}
	var text string
	var opaque [][sha256.Size]byte
	var history []map[string]json.RawMessage
	rawInput := bytes.TrimSpace(fields["input"])
	if len(rawInput) > 0 && rawInput[0] == '"' && json.Unmarshal(rawInput, &text) == nil {
		input = append(input, textMessage("user", text))
	} else {
		if json.Unmarshal(rawInput, &history) != nil || len(history) == 0 {
			return nil, errors.New("BPS requires text input or a full conversation history")
		}
		calls := make(map[string]string)
		var pending string
		for _, item := range history {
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
			if kind == "reasoning" || kind == "compaction" {
				converted, err := historyReasoning(item)
				if err != nil {
					return nil, err
				}
				opaque = append(opaque, sha256.Sum256([]byte(converted["encrypted_content"].(string))))
				input = append(input, converted)
				continue
			}
			if kind == "compaction_trigger" && len(item) == 1 {
				input = append(input, item)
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
	effort, err := requestEffort(fields, cfg)
	if err != nil {
		return nil, err
	}
	metadata, err := conversationMetadata(scope, fields["prompt_cache_key"], rawInput, history)
	if err != nil {
		return nil, err
	}
	frame := map[string]any{
		"type": "response.create", "basispoints_request_id": nonce(),
		"model": model, "model_selection": "explicit", "reasoning_effort": effort,
		"input": input, "stream": true, "store": false,
		"metadata": metadata,
	}
	if raw := fields["context_management"]; len(raw) != 0 && !bytes.Equal(raw, []byte("null")) {
		var options []struct {
			Type      string `json:"type"`
			Threshold int    `json:"compact_threshold"`
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&options) != nil || len(options) != 1 || options[0].Type != "compaction" || options[0].Threshold <= 0 {
			return nil, errors.New("BPS context_management requires one compaction with a positive compact_threshold")
		}
		frame["context_management"] = options
	}
	payload, err := json.Marshal(frame)
	if len(payload) > 2<<20 {
		return nil, errors.New("converted BPS request exceeds the size limit")
	}
	return &preparedFrame{payload: payload, tools: tools, structured: structured, opaque: opaque}, err
}

func conversationMetadata(scope string, rawKey, rawInput json.RawMessage, history []map[string]json.RawMessage) (map[string]string, error) {
	var cacheKey string
	if len(rawKey) > 0 && (json.Unmarshal(rawKey, &cacheKey) != nil || len(cacheKey) > 1024) {
		return nil, errors.New("invalid Responses prompt_cache_key")
	}
	turnEnd := 0
	for i, item := range history {
		if string(item["role"]) == `"user"` {
			turnEnd = i + 1
		}
	}
	iteration := 1
	for _, item := range history[turnEnd:] {
		if kind := string(item["type"]); kind == `"function_call_output"` || kind == `"custom_tool_call_output"` {
			iteration++
		}
	}
	first, turn := rawInput, rawInput
	if len(history) > 0 {
		first, _ = json.Marshal(history[0])
		turn, _ = json.Marshal(history[:turnEnd])
	}
	if cacheKey == "" {
		cacheKey = scopedFingerprint(scope, "history", first)
	}
	taskID := scopedFingerprint(scope, "task", []byte(cacheKey))
	return map[string]string{
		"task_id": taskID, "turn_id": scopedFingerprint(taskID, "turn", turn),
		"agent_iteration": strconv.Itoa(iteration),
	}, nil
}

// The upstream sees a stable identifier scoped to the caller and bound account.
func scopedFingerprint(scope, purpose string, raw []byte) string {
	sum := sha256.Sum256(append([]byte(scope+"\x00"+purpose+"\x00"), raw...))
	return hex.EncodeToString(sum[:16])
}

func requestEffort(fields map[string]json.RawMessage, cfg *settings) (string, error) {
	effort := "medium"
	if data := fields["reasoning"]; len(data) > 0 && !bytes.Equal(data, []byte("null")) {
		var reasoning struct {
			Effort  string `json:"effort"`
			Summary string `json:"summary"`
			Mode    string `json:"mode"`
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&reasoning) != nil || len(fields["reasoning_effort"]) != 0 {
			return "", errors.New("BPS reasoning request is invalid")
		}
		if reasoning.Mode != "" && reasoning.Mode != "standard" {
			return "", errors.New("BPS only supports standard reasoning mode")
		}
		switch reasoning.Summary {
		case "", "auto", "concise", "detailed":
		default:
			return "", errors.New("BPS reasoning summary is invalid")
		}
		if reasoning.Effort != "" {
			effort = reasoning.Effort
		}
	} else if data := fields["reasoning_effort"]; len(data) > 0 && json.Unmarshal(data, &effort) != nil {
		return "", errors.New("BPS reasoning effort must be text")
	}
	if mapped, ok := cfg.effortAliases[effort]; ok {
		effort = mapped
	}
	switch effort {
	case "low", "medium", "high", "xhigh", "max":
		return effort, nil
	case "none", "minimal":
		return "low", nil
	case "ultra":
		return "max", nil
	default:
		return "", errors.New("requested BPS reasoning effort is unsupported")
	}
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
	if bytes.Equal(item["type"], []byte(`"compaction"`)) {
		return map[string]any{"type": "compaction", "encrypted_content": opaque}, nil
	}
	return map[string]any{"type": "reasoning", "summary": []any{}, "encrypted_content": opaque}, nil
}
