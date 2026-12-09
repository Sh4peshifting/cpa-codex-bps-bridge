package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestSetupKeepsOnlyBundledOAuthAndSupportsLegacyKey(t *testing.T) {
	key := strings.Repeat("l", 32)
	cfg, err := parseSettings(encode(t, map[string]any{
		"bps-enabled": true, "bps-key-sha256": keyDigest(key),
		"bps-preset": "old-custom", "bps-client-id": "old-client", "bps-token-url": "https://old.invalid",
		"bps-jwks-url": "https://old.invalid", "bps-browser-redirect-url": "https://old.invalid",
	}))
	if err != nil || !cfg.configured() || !cfg.enabled || cfg.clientID != oauthClient ||
		!cfg.deviceReady() || !cfg.browserReady() {
		t.Fatalf("incorrect bundled defaults: %v", err)
	}
	p := New("test", nil)
	p.settings.Store(&cfg)
	response := p.setup()
	if response.StatusCode != 200 || strings.Contains(string(response.Body), "old.invalid") ||
		strings.Contains(string(response.Body), cfg.keyHash) || !strings.Contains(string(response.Body), cfg.browserRedirect) {
		t.Fatalf("unexpected read-only settings response: %s", response.Body)
	}
}

func TestManagedAPIKeysHaveDistinctScopesAndRevokeOnEdit(t *testing.T) {
	keyOne, keyTwo, replacement := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	idOne, idTwo := apiKeyPrefix+strings.Repeat("1", 32), apiKeyPrefix+strings.Repeat("2", 32)
	input := map[string]any{"bps-enabled": true, idOne: keyOne, idTwo: keyTwo}
	load := func() settings {
		t.Helper()
		cfg, err := parseSettings(encode(t, input))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	request := func(token string) pluginapi.FrontendAuthRequest {
		return pluginapi.FrontendAuthRequest{Method: http.MethodGet, Path: "/v1/models", Headers: http.Header{"Authorization": {"Bearer " + token}}}
	}
	cfg := load()
	one := decode[pluginapi.FrontendAuthResponse](t, decode[envelope](t, cfg.authenticate(request(keyOne))).Result)
	two := decode[pluginapi.FrontendAuthResponse](t, decode[envelope](t, cfg.authenticate(request(keyTwo))).Result)
	if !one.Authenticated || !two.Authenticated || one.Principal == two.Principal {
		t.Fatal("expected unique BPS scopes")
	}
	oldScope := map[string]any{pluginapi.CallerScopeMetadataKey: callerScope(keyDigest(keyOne))}
	input[idOne] = replacement
	delete(input, idTwo)
	cfg = load()
	if cfg.authenticated(oldScope) || cfg.headerKey(request(keyOne).Headers) != "" ||
		cfg.headerKey(request(keyTwo).Headers) != "" || cfg.headerKey(request(replacement).Headers) == "" {
		t.Fatal("a revoked or replaced key has an incorrect state")
	}
}

func TestBrowserOAuthRequiresFullRegisteredCallbackAndMatchingState(t *testing.T) {
	redirect := bundledSettings().browserRedirect
	for _, test := range []struct{ callback, code string }{
		{redirect + "?code=auth-code&state=mine", "auth-code"},
		{redirect + "?code=auth-code&state=another", ""},
		{redirect + "?code=auth-code&state=mine&state=mine", ""},
		{redirect + "?code=auth-code&state=mine#fragment", ""},
		{redirect + "?code=auth-code&state=mine&error=access_denied", ""},
		{"http://localhost:1455/auth/callback?code=auth-code&state=mine", ""},
		{"auth-code", ""},
	} {
		if actual := browserCallbackCode(test.callback, redirect, "mine"); actual != test.code {
			t.Errorf("callback %q produced %q", test.callback, actual)
		}
	}
}

func TestDiscoveryAndModelEffortMapping(t *testing.T) {
	models, err := decodeModels([]byte(`{"models":[{"slug":"upstream","display_name":"Example","supported_reasoning_levels":[{"effort":"high"}]},{"id":"UPSTREAM"},"second",{"slug":"bad/model"}]}`))
	if err != nil || len(models) != 2 || models[0].ID != "upstream" || models[0].Name != "Example" || models[0].Efforts[0] != "high" {
		t.Fatalf("unexpected candidates %+v: %v", models, err)
	}
	cfg, err := parseSettings([]byte(`bps-model-mappings: {client: upstream}
bps-effort-mappings: {xhigh: high}`))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := prepareMappedFrame([]byte(`{"model":"client","input":"hello","reasoning":{"effort":"xhigh","summary":"auto"},"context_management":[{"type":"compaction","compact_threshold":200000}]}`), "upstream", &cfg, "test-scope")
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]json.RawMessage
	_ = json.Unmarshal(frame.payload, &payload)
	if string(payload["model"]) != `"upstream"` || string(payload["reasoning_effort"]) != `"high"` || len(payload["context_management"]) == 0 {
		t.Fatalf("unexpected frame: %s", frame.payload)
	}
}
