package bridge

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

//go:embed presets.json
var presetData []byte

type oauthPreset struct {
	ID         string         `json:"id"`
	Label      string         `json:"label"`
	Authorized bool           `json:"authorized"`
	Fields     map[string]any `json:"fields"`
}

func availablePresets() []oauthPreset {
	var presets []oauthPreset
	_ = json.Unmarshal(presetData, &presets)
	return presets
}

func findPreset(id string) (oauthPreset, bool) {
	for _, preset := range availablePresets() {
		if preset.ID == id {
			return preset, true
		}
	}
	return oauthPreset{}, false
}

func (cfg *settings) setupValues() map[string]any {
	models := cfg.models
	if models == nil {
		models = []string{}
	}
	return map[string]any{
		"bps-preset": cfg.preset, "bps-enabled": cfg.enabled, "bps-models": models,
		"bps-device-flow": cfg.deviceFlow, "bps-verification-mode": cfg.verifyMode,
		"bps-device-url": cfg.deviceEndpoint, "bps-device-poll-url": cfg.devicePoll, "bps-device-verification-url": cfg.verifyURL,
		"bps-oauth-redirect-url": cfg.redirectURL, "bps-token-url": cfg.tokenEndpoint, "bps-websocket-url": cfg.websocket,
		"bps-oauth-issuer": cfg.issuer, "bps-jwks-url": cfg.jwks, "bps-introspection-url": cfg.introspect,
		"bps-client-id": cfg.clientID, "bps-audience": cfg.audience,
	}
}

func (cfg *settings) setupMissing() []string {
	missing := []string{}
	for _, field := range []struct{ key, value string }{
		{"bps-client-id", cfg.clientID}, {"bps-audience", cfg.audience},
		{"bps-device-url", cfg.deviceEndpoint}, {"bps-token-url", cfg.tokenEndpoint}, {"bps-websocket-url", cfg.websocket},
	} {
		if field.value == "" {
			missing = append(missing, field.key)
		}
	}
	if cfg.deviceFlow == "bps-pkce" {
		if cfg.devicePoll == "" {
			missing = append(missing, "bps-device-poll-url")
		}
		if cfg.verifyURL == "" {
			missing = append(missing, "bps-device-verification-url")
		}
		if cfg.redirectURL == "" {
			missing = append(missing, "bps-oauth-redirect-url")
		}
	}
	if cfg.verifyMode == "jwt" {
		if cfg.issuer == "" {
			missing = append(missing, "bps-oauth-issuer")
		}
		if cfg.jwks == "" {
			missing = append(missing, "bps-jwks-url")
		}
	} else if cfg.introspect == "" {
		missing = append(missing, "bps-introspection-url")
	}
	if len(cfg.models) == 0 {
		missing = append(missing, "bps-models")
	}
	return missing
}

func (cfg *settings) setupRevision() string {
	values := cfg.setupValues()
	values["bps-key-sha256"] = cfg.keyHash
	data, _ := json.Marshal(values)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (p *Plugin) setup() pluginapi.ManagementResponse {
	cfg := p.settings.Load()
	type presetInfo struct {
		oauthPreset
		Ready   bool     `json:"ready"`
		Missing []string `json:"missing"`
	}
	entries := []presetInfo{}
	for _, preset := range availablePresets() {
		data, _ := json.Marshal(preset.Fields)
		defaults, err := parseSettings(data)
		missing := defaults.setupMissing()
		entries = append(entries, presetInfo{preset, preset.Authorized && err == nil && len(missing) == 0, missing})
	}
	return managementJSON(200, map[string]any{"presets": entries, "fields": cfg.setupValues(),
		"missing": cfg.setupMissing(), "key_configured": cfg.keyHash != "", "revision": cfg.setupRevision()})
}

func generateSetupKey() pluginapi.ManagementResponse {
	var random [32]byte
	rand.Read(random[:])
	key := "cpa-bps-" + base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(key))
	return managementJSON(200, map[string]string{"key": key, "digest": hex.EncodeToString(digest[:])})
}

// The browser submits the returned patch to CPA's native shallow-merge API.
// Preflight and reconfigure use the same validator and compare effective values.
func (p *Plugin) validateSetup(raw []byte) pluginapi.ManagementResponse {
	active := p.settings.Load()
	var patch map[string]json.RawMessage
	if len(raw) > 32<<10 || json.Unmarshal(raw, &patch) != nil || patch == nil {
		return managementError(400, "bps_setup_invalid")
	}
	values := active.setupValues()
	for key, value := range patch {
		if _, owned := values[key]; !owned && key != "bps-key-sha256" {
			return managementError(400, "bps_setup_invalid")
		}
		if string(value) == "null" {
			return managementError(400, "bps_setup_invalid")
		}
	}
	// A changed preset uses its own defaults for any fields the caller omitted.
	if _, choosingPreset := patch["bps-preset"]; choosingPreset {
		values = make(map[string]any)
	}
	values["bps-key-sha256"] = active.keyHash
	for key, value := range patch {
		values[key] = value
	}
	var enabled bool
	if setting, exists := values["bps-enabled"]; exists {
		encoded, _ := json.Marshal(setting)
		if json.Unmarshal(encoded, &enabled) != nil {
			return managementError(400, "bps_setup_invalid")
		}
	}
	values["bps-enabled"] = false
	data, _ := json.Marshal(values)
	cfg, err := parseSettings(data)
	if err != nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "bps_setup_invalid", "detail": err.Error()})
	}
	missing := cfg.setupMissing()
	if cfg.keyHash == "" {
		missing = append(missing, "bps-key-sha256")
	}
	if len(missing) != 0 {
		return managementJSON(http.StatusOK, map[string]any{"missing": missing})
	}
	cfg.enabled = enabled
	merged := cfg.setupValues()
	if _, rotating := patch["bps-key-sha256"]; rotating {
		merged["bps-key-sha256"] = cfg.keyHash
	}
	return managementJSON(http.StatusOK, map[string]any{"patch": merged, "revision": cfg.setupRevision()})
}
