package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type structuredOutput struct {
	schema *jsonschema.Schema
}

type localSchemaLoader struct{}

func (localSchemaLoader) Load(string) (any, error) {
	return nil, errors.New("external JSON Schema references are unsupported")
}

func prepareStructured(raw json.RawMessage) (*structuredOutput, string, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, "", nil
	}
	invalid := errors.New("BPS supports text.format with text, json_object or a local json_schema")
	var text struct {
		Format map[string]json.RawMessage `json:"format"`
	}
	if len(raw) > 64<<10 || !validObject(raw, &text) || text.Format == nil {
		return nil, "", invalid
	}
	switch string(text.Format["type"]) {
	case `"text"`, `"json_object"`:
		if len(text.Format) != 1 {
			return nil, "", invalid
		}
		if string(text.Format["type"]) == `"text"` {
			return nil, "", nil
		}
		return &structuredOutput{}, "Return exactly one JSON object. Do not wrap it in Markdown or include other text.", nil
	case `"json_schema"`:
		var name string
		if json.Unmarshal(text.Format["name"], &name) != nil || !functionName.MatchString(name) {
			return nil, "", invalid
		}
		for key, value := range text.Format {
			switch key {
			case "type", "name", "schema":
			case "description":
				if len(value) == 0 || value[0] != '"' {
					return nil, "", invalid
				}
			case "strict":
				if string(value) != "true" && string(value) != "false" {
					return nil, "", invalid
				}
			default:
				return nil, "", invalid
			}
		}
		schema := compactObject(text.Format["schema"])
		if schema == nil {
			return nil, "", invalid
		}
		document, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
		if err != nil {
			return nil, "", invalid
		}
		compiler := jsonschema.NewCompiler()
		compiler.UseLoader(localSchemaLoader{})
		const location = "https://schema.invalid/request.json"
		if compiler.AddResource(location, document) != nil {
			return nil, "", invalid
		}
		compiled, err := compiler.Compile(location)
		if err != nil {
			return nil, "", errors.New("BPS requires a valid JSON Schema without external references")
		}
		format, _ := json.Marshal(text.Format)
		return &structuredOutput{schema: compiled}, "Return exactly one JSON object matching this format. Do not wrap it in Markdown or include other text. Format: " + string(format), nil
	default:
		return nil, "", invalid
	}
}

func validObject(raw []byte, target any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return json.Valid(raw) && decoder.Decode(target) == nil
}

type structuredPart struct {
	Type string  `json:"type"`
	Text *string `json:"text"`
}

type structuredItem struct {
	Type    string           `json:"type"`
	ID      string           `json:"id"`
	Content []structuredPart `json:"content"`
}

func (s *structuredOutput) validate(response []byte, events [][]byte) bool {
	var terminal struct {
		Output []structuredItem `json:"output"`
	}
	if json.Unmarshal(response, &terminal) != nil {
		return false
	}
	index := -1
	var result strings.Builder
	for i, item := range terminal.Output {
		if item.Type == "reasoning" {
			continue
		}
		if item.Type != "message" || index != -1 || len(item.Content) == 0 {
			return false
		}
		index = i
		for _, part := range item.Content {
			if part.Type != "output_text" || part.Text == nil {
				return false
			}
			result.WriteString(*part.Text)
		}
	}
	value, err := jsonschema.UnmarshalJSON(strings.NewReader(result.String()))
	if _, object := value.(map[string]any); err != nil || !object || index == -1 {
		return false
	}
	return (s.schema == nil || s.schema.Validate(value) == nil) &&
		structuredEventsMatch(events, index, terminal.Output[index])
}

// Clients can reconstruct text from deltas, parts, or output items. Compare
// each representation delivered in the stream with the validated completion.
func structuredEventsMatch(events [][]byte, index int, message structuredItem) bool {
	deltas := make(map[int]*strings.Builder)
	for _, payload := range events {
		var event struct {
			Type         string         `json:"type"`
			ItemID       string         `json:"item_id"`
			OutputIndex  *int           `json:"output_index"`
			ContentIndex *int           `json:"content_index"`
			Delta        *string        `json:"delta"`
			Text         *string        `json:"text"`
			Part         structuredPart `json:"part"`
			Item         structuredItem `json:"item"`
			Response     struct {
				Output []structuredItem `json:"output"`
			} `json:"response"`
		}
		if json.Unmarshal(payload, &event) != nil {
			return false
		}
		switch event.Type {
		case "response.output_text.delta", "response.output_text.done", "response.content_part.added", "response.content_part.done":
			if event.OutputIndex == nil || *event.OutputIndex != index || (message.ID != "" && event.ItemID != message.ID) ||
				event.ContentIndex == nil || *event.ContentIndex < 0 || *event.ContentIndex >= len(message.Content) {
				return false
			}
			i := *event.ContentIndex
			expected := *message.Content[i].Text
			switch event.Type {
			case "response.output_text.delta":
				if event.Delta == nil {
					return false
				}
				if deltas[i] == nil {
					deltas[i] = new(strings.Builder)
				}
				deltas[i].WriteString(*event.Delta)
			case "response.output_text.done":
				if event.Text == nil || *event.Text != expected {
					return false
				}
			default:
				if event.Part.Type != "output_text" || event.Part.Text == nil ||
					(*event.Part.Text != expected && !(event.Type == "response.content_part.added" && *event.Part.Text == "")) {
					return false
				}
			}
		case "response.output_item.added", "response.output_item.done":
			if event.Item.Type == "reasoning" {
				continue
			}
			if event.OutputIndex == nil || *event.OutputIndex != index || event.Item.Type != "message" ||
				event.Item.ID != message.ID {
				return false
			}
			if event.Type == "response.output_item.added" && len(event.Item.Content) == 0 {
				continue
			}
			if len(event.Item.Content) != len(message.Content) {
				return false
			}
			for i, part := range event.Item.Content {
				if part.Type != "output_text" || part.Text == nil ||
					(*part.Text != *message.Content[i].Text && !(event.Type == "response.output_item.added" && *part.Text == "")) {
					return false
				}
			}
		case "response.created", "response.in_progress":
			for _, item := range event.Response.Output {
				if item.Type != "reasoning" && (item.Type != "message" || len(item.Content) != 0) {
					return false
				}
			}
		case "response.refusal.delta", "response.refusal.done":
			return false
		}
	}
	for i, text := range deltas {
		if text.String() != *message.Content[i].Text {
			return false
		}
	}
	return true
}
