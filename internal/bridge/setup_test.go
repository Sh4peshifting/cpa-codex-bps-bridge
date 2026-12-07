package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestSetupPresetAndConfigRevision(t *testing.T) {
	p := New("test", nil)
	defaultConfig, err := parseSettings(nil)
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
	presetData = previousPresets
	delete(input, "bps-jwks-url")
	incomplete := decode[struct{ Missing []string }](t, check())
	if len(incomplete.Missing) != 1 || incomplete.Missing[0] != "bps-jwks-url" {
		t.Errorf("unexpected missing fields: %v", incomplete.Missing)
	}
}
