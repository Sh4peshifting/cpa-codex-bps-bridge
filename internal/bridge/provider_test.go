package bridge

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestDedicatedCallerRouteStopsBeforeNativeExecutor(t *testing.T) {
	token := strings.Repeat("fixture", 8)
	sum := sha256.Sum256([]byte(token))
	cfg := &settings{keyHash: hex.EncodeToString(sum[:]), enabled: true, models: []string{"gpt-fixture"}}
	scope := sha256.Sum256([]byte("cli-proxy-api:caller-scope:v1\x00" + principal(cfg.keyHash)))
	req := pluginapi.RequestInterceptRequest{
		Model: "gpt-fixture", RequestedModel: "gpt-fixture", SourceFormat: responses,
		Metadata: map[string]any{pluginapi.CallerScopeMetadataKey: hex.EncodeToString(scope[:])},
	}
	route := decode[pluginapi.ModelRouteResponse](t, decode[envelope](t, cfg.route(pluginapi.ModelRouteRequest{
		SourceFormat: req.SourceFormat, RequestedModel: req.RequestedModel, Metadata: req.Metadata,
	})).Result)
	if !route.Handled || route.TargetKind != pluginapi.ModelRouteTargetProvider || route.Target != provider ||
		route.TargetModel != providerPrefix+req.RequestedModel {
		t.Fatalf("unexpected BPS route: %+v", route)
	}
	check := func() pluginapi.RequestInterceptResponse {
		return decode[pluginapi.RequestInterceptResponse](t, decode[envelope](t, cfg.beforeExecution(req)).Result)
	}
	if guard := check(); !guard.Terminate || guard.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("same-name native fallback was not blocked: %+v", guard)
	}
	req.Model = route.TargetModel
	if guard := check(); guard.Terminate {
		t.Fatalf("BPS execution rejected: %+v", guard)
	}
	req.Metadata = nil
	req.Headers = http.Header{"Authorization": {"Bearer " + token}}
	if guard := check(); !guard.Terminate || guard.StatusCode != http.StatusForbidden {
		t.Fatalf("raw key without authenticated caller scope accepted: %+v", guard)
	}
	req.Headers = nil
	req.Model = req.RequestedModel
	if guard := check(); guard.Terminate {
		t.Fatalf("native route was affected: %+v", guard)
	}
}

func TestTextFrameKeepsOriginalModelAndInstructions(t *testing.T) {
	raw := []byte(`{"model":"gpt-fixture","instructions":"keep the original","input":[{"role":"user","content":"one"},{"role":"assistant","content":[{"type":"output_text","text":"two"}]}],"reasoning":{"effort":"xhigh"},"store":false}`)
	frame, err := prepareFrame(raw, "gpt-fixture")
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Model  string    `json:"model"`
		Effort string    `json:"reasoning_effort"`
		Input  []message `json:"input"`
	}
	if err := json.Unmarshal(frame.payload, &request); err != nil {
		t.Fatal(err)
	}
	if request.Model != "gpt-fixture" || request.Effort != "xhigh" ||
		len(request.Input) != 3 || request.Input[0].Content[0]["text"] != "keep the original" ||
		request.Input[2].Content[0]["text"] != "two" {
		t.Fatalf("unexpected frame: %s", frame.payload)
	}
	if _, err := prepareFrame(raw, "else"); err == nil {
		t.Fatal("accepted changed model")
	}
	for _, extra := range []string{`"previous_response_id":"abc"`, `"tools":[{"type":"web_search"}]`, `"store":true`} {
		raw := []byte(`{"model":"gpt-fixture","input":"prompt",` + extra + `}`)
		if _, err := prepareFrame(raw, "gpt-fixture"); err == nil {
			t.Fatalf("accepted unsupported field %s", extra)
		}
	}
}

func TestPKCEVerifier(t *testing.T) {
	verifier := strings.Repeat("a", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !validPKCE(verifier, challenge) || validPKCE(verifier+"b", challenge) ||
		validPKCE("short", challenge) || validPKCE(verifier+" ", challenge) {
		t.Fatal("PKCE verifier was not checked strictly")
	}
}

func TestTextOutputDoesNotExposeUpstreamToolsOrBinaryContent(t *testing.T) {
	for _, raw := range []string{
		`{"type":"function_call","name":"run_officejs"}`,
		`{"type":"message","content":[{"type":"output_image"}]}`,
		`{"type":"message","content":[{"type":"tool_call"}]}`,
	} {
		if textOutputItems([]json.RawMessage{[]byte(raw)}) {
			t.Errorf("accepted unsupported output: %s", raw)
		}
	}
	if !textOutputItems([]json.RawMessage{[]byte(`{"type":"message","content":[{"type":"output_text","text":"ok"}]}`)}) {
		t.Fatal("rejected ordinary text output")
	}
}
