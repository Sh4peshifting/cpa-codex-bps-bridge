package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestBundledCodexManagerPreset(t *testing.T) {
	fresh, err := parseSettings(nil)
	if err != nil || !fresh.oauthReady() || fresh.configured() || fresh.enabled || fresh.preset != codexManagerPreset ||
		fresh.verifyMode != codexManagerMode || fresh.issuer != "" || fresh.audience != "" || fresh.jwks != "" {
		t.Fatalf("clean installation cannot start bundled authorization: %v", err)
	}
	preset, found := findPreset("codex-manager-bps")
	if !found || preset.Authorized || len(preset.ModelCandidates) != 2 {
		t.Fatal("incorrect reference preset metadata")
	}
	p := New("test", nil)
	p.settings.Store(&fresh)
	changed := p.validateSetup([]byte(`{"bps-token-url":"https://other.invalid/token"}`))
	if changed.StatusCode != 400 {
		t.Fatal("default verification was accepted with a different token supplier")
	}
	key := decode[struct{ Digest string }](t, generateSetupKey().Body)
	forward := p.validateSetup(encode(t, map[string]any{"bps-key-sha256": key.Digest, "bps-models": []string{"fixture"}, "bps-enabled": true}))
	forwardPatch := decode[struct{ Patch map[string]any }](t, forward.Body).Patch
	forwardCfg, err := parseSettings(encode(t, forwardPatch))
	if forward.StatusCode != 200 || err != nil || !forwardCfg.enabled || len(forwardPatch) != 3 {
		t.Fatalf("forwarding update should only write the enabled switch, model list and key hash: %v", err)
	}
	complete := p.validateSetup([]byte(`{"bps-preset":"codex-manager-bps","bps-verification-mode":"jwt","bps-client-id":"approved-test-client",` +
		`"bps-audience":"test-audience","bps-oauth-issuer":"https://issuer.invalid","bps-jwks-url":"https://issuer.invalid/jwks"}`))
	patch := decode[struct{ Patch json.RawMessage }](t, complete.Body).Patch
	cfg, err := parseSettings(patch)
	if complete.StatusCode != 200 || err != nil || !cfg.oauthReady() || cfg.enabled || len(cfg.models) != 0 ||
		cfg.websocket != "wss://bps.openai.com/basispoints/api/responses" ||
		cfg.tokenEndpoint != "https://auth.openai.com/oauth/token?unified=true" ||
		cfg.verifyURL != "https://auth.openai.com/api/accounts/deviceauth/authorize?client_id=approved-test-client" {
		t.Fatalf("preset was not resolved with the caller's overrides: %v", err)
	}
	legacy, err := parseSettings([]byte(`{"bps-preset":"codex-manager-bps","bps-audience":"legacy-audience",` +
		`"bps-oauth-issuer":"https://issuer.invalid","bps-jwks-url":"https://issuer.invalid/jwks"}`))
	if err != nil || legacy.verifyMode != "jwt" || !legacy.oauthReady() {
		t.Fatalf("explicit legacy signing configuration was not preserved: %v", err)
	}
}

func TestSetupPresetAndConfigRevision(t *testing.T) {
	p := New("test", nil)
	defaultConfig, err := parseSettings([]byte(`{"bps-preset":""}`))
	if err != nil {
		t.Fatal(err)
	}
	p.settings.Store(&defaultConfig)
	preset, err := parseSettings([]byte(`{"bps-preset":"bps-device"}`))
	if err != nil || preset.deviceFlow != "bps-pkce" || preset.verifyMode != "jwt" || preset.configured() {
		t.Fatalf("incomplete preset has unexpected configuration: %v", err)
	}
	key := decode[struct{ Key, Digest string }](t, generateSetupKey().Body)
	sum := sha256.Sum256([]byte(key.Key))
	if len(key.Key) != 51 || hex.EncodeToString(sum[:]) != key.Digest || p.settings.Load().keyHash != "" {
		t.Fatal("generated key did not match its digest or was persisted before save")
	}
	input := map[string]any{
		"bps-preset": "bps-device", "bps-key-sha256": key.Digest, "bps-enabled": true,
		"bps-client-id": "fixture-client", "bps-audience": "fixture-audience", "bps-models": []string{"fixture"},
		"bps-device-url": "https://fixture.invalid/device", "bps-device-poll-url": "https://fixture.invalid/poll",
		"bps-device-verification-url": "https://fixture.invalid/verify", "bps-oauth-redirect-url": "https://fixture.invalid/callback",
		"bps-token-url": "https://fixture.invalid/token", "bps-websocket-url": "wss://fixture.invalid/response",
		"bps-oauth-issuer": "https://fixture.invalid", "bps-jwks-url": "https://fixture.invalid/keys",
	}
	check := func() []byte {
		body, _ := json.Marshal(input)
		response := p.validateSetup(body)
		if response.StatusCode != 200 {
			t.Fatalf("setup preflight returned HTTP %d", response.StatusCode)
		}
		return response.Body
	}
	validated := decode[struct {
		Patch    map[string]any
		Revision string
	}](t, check())
	validated.Patch["page-size"] = 1
	validated.Patch["store"] = map[string]string{"id": ID}
	body, _ := json.Marshal(validated.Patch)
	active, err := parseSettings(body)
	if err != nil || !active.configured() || !active.enabled || active.setupRevision() != validated.Revision {
		t.Fatalf("runtime did not accept the preflight patch: %v", err)
	}
	fields := active.setupValues()
	delete(fields, "bps-preset")
	delete(fields, "bps-enabled")
	previousPresets := presetData
	t.Cleanup(func() { presetData = previousPresets })
	presetData, _ = json.Marshal([]oauthPreset{{ID: "approved-fixture", Authorized: true, Fields: fields}})
	resolved, err := parseSettings([]byte(`{"bps-preset":"approved-fixture","bps-models":["overridden"]}`))
	if err != nil || resolved.clientID != active.clientID || !resolved.hasModel("overridden") || resolved.hasModel("fixture") {
		t.Fatalf("administrator override did not take precedence over preset: %v", err)
	}
	state := decode[struct{ Presets []struct{ Ready bool } }](t, p.setup().Body)
	if len(state.Presets) != 1 || !state.Presets[0].Ready {
		t.Fatal("complete approved preset was not marked ready")
	}
	delete(fields, "bps-models")
	delete(fields, "bps-websocket-url")
	presetData, _ = json.Marshal([]oauthPreset{{ID: "unapproved-fixture", Default: true, Fields: fields}})
	unapproved, err := parseSettings(nil)
	if err != nil || unapproved.preset != "" || unapproved.oauthReady() {
		t.Fatalf("unapproved preset was automatically activated: %v", err)
	}
	presetData, _ = json.Marshal([]oauthPreset{{ID: "approved-fixture", Authorized: true, Default: true, Fields: fields}})
	incompleteDefault, err := parseSettings(nil)
	if err != nil || incompleteDefault.preset != "" || incompleteDefault.oauthReady() {
		t.Fatalf("default without a WSS address was automatically activated: %v", err)
	}
	fields["bps-websocket-url"] = "wss://fixture.invalid/responses"
	fields["bps-key-sha256"] = key.Digest
	presetData, _ = json.Marshal([]oauthPreset{{ID: "approved-fixture", Authorized: true, Default: true, Fields: fields}})
	withBundledKey, err := parseSettings(nil)
	if err != nil || withBundledKey.preset != "" || withBundledKey.oauthReady() {
		t.Fatalf("default with a bundled caller key was automatically activated: %v", err)
	}
	delete(fields, "bps-key-sha256")
	presetData, _ = json.Marshal([]oauthPreset{{ID: "approved-fixture", Authorized: true, Default: true, Fields: fields}})
	clean, err := parseSettings(nil)
	if err != nil || clean.preset != "approved-fixture" || !clean.oauthReady() || clean.configured() || clean.enabled ||
		clean.websocket != "wss://fixture.invalid/responses" || clean.keyHash != "" || len(clean.models) != 0 {
		t.Fatalf("approved default did not enable authorization alone: %v", err)
	}
	binding := credential{ClientID: clean.clientID, Audience: clean.audience, Issuer: clean.issuer, JWKS: clean.jwks, VerifyMode: "jwt"}
	if !binding.matchesOAuth(&clean) || binding.matchesSettings(&clean) {
		t.Fatal("authorization-only binding is not ready to forward")
	}
	transfer := clean
	transfer.keyHash, transfer.models = key.Digest, []string{"fixture"}
	if !transfer.sameOAuth(&clean) || !binding.matchesOAuth(&transfer) || binding.matchesSettings(&transfer) {
		t.Fatal("forwarding config invalidated OAuth or enabled an unsealed binding")
	}
	binding.Endpoint = transfer.websocket
	if !binding.matchesSettings(&transfer) {
		t.Fatal("binding is invalid for the sealed forwarding endpoint")
	}
	transfer.websocket = "wss://different.invalid/responses"
	if binding.matchesSettings(&transfer) {
		t.Fatal("binding can be forwarded to an endpoint that was never sealed")
	}
	transfer.jwks = "https://different.invalid/keys"
	if binding.matchesOAuth(&transfer) || transfer.sameOAuth(&clean) {
		t.Fatal("binding survived a change to the JWT trust policy")
	}
	explicit, err := parseSettings([]byte(`{"bps-client-id":"administrator-client"}`))
	if err != nil || explicit.preset != "" || explicit.oauthReady() {
		t.Fatalf("default was applied to existing explicit OAuth settings: %v", err)
	}
	presetData = previousPresets
	delete(input, "bps-jwks-url")
	incomplete := decode[struct{ Missing []string }](t, check())
	if len(incomplete.Missing) != 1 || incomplete.Missing[0] != "bps-jwks-url" {
		t.Errorf("unexpected missing fields: %v", incomplete.Missing)
	}
}
