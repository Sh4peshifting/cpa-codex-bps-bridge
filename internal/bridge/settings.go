package bridge

import (
	"encoding/hex"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

var modelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

type settings struct {
	pageSize         int
	enabled          bool
	keyHash          string
	models           []string
	websocket        string
	deviceEndpoint   string
	tokenEndpoint    string
	devicePoll       string
	verifyURL        string
	redirectURL      string
	browserAuthorize string
	browserRedirect  string
	fallbackProxy    string
	caFile           string
	introspect       string
	verifyMode       string
	issuer           string
	jwks             string
	workspaceClaim   string
	deviceFlow       string
	preset           string
	clientID         string
	audience         string
	timeoutSeconds   int
}

func (cfg *settings) hasModel(name string) bool { return slices.Contains(cfg.models, name) }

func (cfg *settings) configured() bool {
	return cfg.oauthReady() && len(cfg.forwardingMissing()) == 0
}

func (cfg *settings) oauthReady() bool { return len(cfg.oauthMissing()) == 0 }

func (cfg *settings) deviceReady() bool {
	return cfg.oauthReady() && len(cfg.deviceMissing()) == 0
}

func (cfg *settings) browserReady() bool {
	return cfg.browserAuthorize != "" && cfg.browserRedirect != "" && cfg.oauthReady()
}

func (cfg *settings) sameOAuth(other *settings) bool {
	return cfg.deviceFlow == other.deviceFlow && cfg.deviceEndpoint == other.deviceEndpoint &&
		cfg.devicePoll == other.devicePoll && cfg.verifyURL == other.verifyURL && cfg.redirectURL == other.redirectURL &&
		cfg.tokenEndpoint == other.tokenEndpoint && cfg.verifyMode == other.verifyMode && cfg.issuer == other.issuer &&
		cfg.jwks == other.jwks && cfg.workspaceClaim == other.workspaceClaim && cfg.introspect == other.introspect &&
		cfg.clientID == other.clientID && cfg.audience == other.audience && cfg.caFile == other.caFile && cfg.fallbackProxy == other.fallbackProxy
}

func parseSettings(raw []byte) (settings, error) {
	cfg := settings{pageSize: defaultPerPage, timeoutSeconds: 120}
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal(raw, &fields); err != nil {
		return cfg, errors.New("plugin configuration must be a YAML mapping")
	}
	if fields == nil {
		fields = make(map[string]yaml.Node)
	}
	if node, ok := fields["bps-preset"]; ok {
		if node.ShortTag() != "!!str" || node.Decode(&cfg.preset) != nil {
			return cfg, errors.New("bps-preset must be a preset ID")
		}
	} else if !hasOAuthOverrides(fields) {
		cfg.preset = defaultPresetID()
	}
	var preset oauthPreset
	if cfg.preset != "" {
		var found bool
		preset, found = findPreset(cfg.preset)
		if !found {
			return cfg, errors.New("bps-preset is unknown")
		}
		// Earlier releases of this preset inherited JWT mode. Preserve it for
		// installations that already configured JWKS without spelling out a mode.
		if jwks, configured := fields["bps-jwks-url"]; cfg.preset == codexManagerPreset && configured && strings.TrimSpace(jwks.Value) != "" {
			if _, explicit := fields["bps-verification-mode"]; !explicit {
				fields["bps-verification-mode"] = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "jwt"}
			}
		}
		for key, value := range preset.Fields {
			if _, exists := fields[key]; !exists {
				var defaultValue yaml.Node
				if err := defaultValue.Encode(value); err != nil {
					return cfg, errors.New("invalid built-in BPS preset")
				}
				fields[key] = defaultValue
			}
		}
	}
	if size, ok := fields["page-size"]; ok {
		if size.ShortTag() != "!!int" || size.Decode(&cfg.pageSize) != nil ||
			cfg.pageSize < 1 || cfg.pageSize > maxPerPage {
			return cfg, errors.New("page-size must be an integer from 1 to 100")
		}
	}
	if enabled, ok := fields["bps-enabled"]; ok {
		if enabled.ShortTag() != "!!bool" || enabled.Decode(&cfg.enabled) != nil {
			return cfg, errors.New("bps-enabled must be a boolean")
		}
	}
	if timeout, ok := fields["bps-timeout-seconds"]; ok {
		if timeout.ShortTag() != "!!int" || timeout.Decode(&cfg.timeoutSeconds) != nil ||
			cfg.timeoutSeconds < 5 || cfg.timeoutSeconds > 600 {
			return cfg, errors.New("bps-timeout-seconds must be an integer from 5 to 600")
		}
	}
	if models, ok := fields["bps-models"]; ok {
		if models.Kind != yaml.SequenceNode || models.Decode(&cfg.models) != nil || len(cfg.models) > 100 {
			return cfg, errors.New("bps-models must be a list of up to 100 model IDs")
		}
		seen := make(map[string]bool, len(cfg.models))
		for _, name := range cfg.models {
			if !modelName.MatchString(name) || seen[name] {
				return cfg, errors.New("bps-models must contain unique, unprefixed model IDs")
			}
			seen[name] = true
		}
	}
	for _, field := range []struct {
		name   string
		dst    *string
		scheme string
	}{
		{"bps-key-sha256", &cfg.keyHash, ""},
		{"bps-websocket-url", &cfg.websocket, "wss"},
		{"bps-device-url", &cfg.deviceEndpoint, "https"},
		{"bps-token-url", &cfg.tokenEndpoint, "https"},
		{"bps-introspection-url", &cfg.introspect, "https"},
		{"bps-oauth-issuer", &cfg.issuer, "https"},
		{"bps-jwks-url", &cfg.jwks, "https"},
		{"bps-jwt-workspace-claim", &cfg.workspaceClaim, ""},
		{"bps-verification-mode", &cfg.verifyMode, ""},
		{"bps-device-flow", &cfg.deviceFlow, ""},
		{"bps-device-poll-url", &cfg.devicePoll, "https"},
		{"bps-device-verification-url", &cfg.verifyURL, ""},
		{"bps-oauth-redirect-url", &cfg.redirectURL, "https"},
		{"bps-browser-authorize-url", &cfg.browserAuthorize, "https"},
		{"bps-browser-redirect-url", &cfg.browserRedirect, "https"},
		{"bps-proxy-url", &cfg.fallbackProxy, ""},
		{"bps-ca-file", &cfg.caFile, ""},
		{"bps-client-id", &cfg.clientID, ""},
		{"bps-audience", &cfg.audience, ""},
	} {
		node, ok := fields[field.name]
		if !ok {
			continue
		}
		if node.ShortTag() != "!!str" || node.Decode(field.dst) != nil {
			return cfg, errors.New(field.name + " must be a string")
		}
		*field.dst = strings.TrimSpace(*field.dst)
		if *field.dst != "" && field.scheme != "" && !validEndpoint(*field.dst, field.scheme, field.name == "bps-token-url") {
			return cfg, errors.New(field.name + " must use an absolute " + field.scheme + " URL without embedded credentials or fragments")
		}
	}
	if cfg.verifyURL != "" && !safeVerificationURL(cfg.verifyURL) {
		return cfg, errors.New("bps-device-verification-url must be an HTTPS URL")
	}
	if (cfg.browserAuthorize == "") != (cfg.browserRedirect == "") {
		return cfg, errors.New("BPS browser OAuth requires both bps-browser-authorize-url and bps-browser-redirect-url")
	}
	if cfg.browserRedirect != "" {
		redirect, _ := url.Parse(cfg.browserRedirect)
		if redirect.EscapedPath() != resource+"/oauth-callback.html" {
			return cfg, errors.New("bps-browser-redirect-url must use the plugin's /oauth-callback.html resource path")
		}
	}
	cfg.verifyURL = preset.verificationURL(cfg.verifyURL, cfg.clientID)
	if cfg.deviceFlow == "" {
		cfg.deviceFlow = "rfc8628"
		if cfg.devicePoll != "" {
			cfg.deviceFlow = "bps-pkce"
		}
	}
	if cfg.deviceFlow != "bps-pkce" && cfg.deviceFlow != "rfc8628" {
		return cfg, errors.New("bps-device-flow must be bps-pkce or rfc8628")
	}
	if cfg.deviceFlow == "rfc8628" && (cfg.devicePoll != "" || cfg.redirectURL != "") {
		return cfg, errors.New("the separate poll and redirect URLs require bps-pkce")
	}
	if cfg.verifyMode == "" {
		cfg.verifyMode = "introspection"
	}
	switch cfg.verifyMode {
	case "introspection", "jwt":
	case codexManagerMode:
		if !preset.matchesCodexManager(cfg) {
			return cfg, errors.New("Codex-Manager identity checks require the bundled OAuth client and endpoints")
		}
		cfg.issuer, cfg.audience, cfg.jwks, cfg.introspect, cfg.workspaceClaim = "", "", "", "", ""
	default:
		return cfg, errors.New("bps-verification-mode must be codex-manager, jwt or introspection")
	}
	if cfg.workspaceClaim != "" && (cfg.workspaceClaim != "account" || cfg.verifyMode != "jwt") {
		return cfg, errors.New("bps-jwt-workspace-claim supports account only in jwt mode")
	}
	if !validProxy(cfg.fallbackProxy) {
		return cfg, errors.New("bps-proxy-url must be direct or a supported proxy URL")
	}
	if cfg.keyHash != "" {
		digest, err := hex.DecodeString(cfg.keyHash)
		if err != nil || len(digest) != 32 {
			return cfg, errors.New("bps-key-sha256 must contain a SHA-256 digest in hexadecimal")
		}
		cfg.keyHash = hex.EncodeToString(digest)
	}
	if cfg.enabled && !cfg.configured() {
		return cfg, errors.New("BPS activation requires OAuth, a dedicated key digest, models and a WebSocket address")
	}
	if cfg.browserAuthorize != "" && cfg.verifyMode == codexManagerMode {
		return cfg, errors.New("BPS browser OAuth requires a custom client with JWT or Introspection verification")
	}
	return cfg, nil
}

func validEndpoint(raw, scheme string, allowQuery bool) bool {
	endpoint, err := url.Parse(raw)
	return err == nil && endpoint.Scheme == scheme && endpoint.Hostname() != "" && endpoint.User == nil &&
		(allowQuery || (endpoint.RawQuery == "" && !endpoint.ForceQuery)) && endpoint.Fragment == "" && endpoint.Opaque == ""
}
