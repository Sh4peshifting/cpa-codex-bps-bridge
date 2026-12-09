package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	codexManagerMode = "codex-manager"
	oauthClient      = "app_fnr0pYvVwwFDocDumLG3H2Bp"
	authBase         = "https://auth.openai.com"
	bpsBase          = "https://bps.openai.com"
	apiKeyPrefix     = "bps-api-key-"
)

var (
	modelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	keyID     = regexp.MustCompile(`^[a-f0-9]{32}$`)
	keyValue  = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{32,256}$`)
)

type settings struct {
	pageSize         int
	enabled          bool
	keyHash          string
	scopes           map[string]string
	models           []string // Migration fallback for bindings without a discovered catalog.
	modelAliases     map[string]string
	effortAliases    map[string]string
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
	clientID         string
	timeoutSeconds   int
}

func bundledSettings() settings {
	return settings{
		pageSize: defaultPerPage, timeoutSeconds: 120,
		clientID:         oauthClient,
		deviceEndpoint:   authBase + "/api/accounts/deviceauth/usercode",
		devicePoll:       authBase + "/api/accounts/deviceauth/token",
		verifyURL:        authBase + "/api/accounts/deviceauth/authorize?client_id=" + oauthClient,
		redirectURL:      authBase + "/basispoints/deviceauth/callback",
		tokenEndpoint:    authBase + "/oauth/token?unified=true",
		websocket:        "wss://bps.openai.com/basispoints/api/responses",
		browserAuthorize: authBase + "/oauth/authorize",
		browserRedirect:  bpsBase + "/basispoints/extension/360590d7-f8f9-4d88-bf75-0edfe0a4b9f3/auth/callback",
	}
}

func (cfg *settings) configured() bool {
	return cfg.oauthReady() && cfg.websocket != "" && (len(cfg.scopes) != 0 || cfg.keyHash != "")
}
func (cfg *settings) oauthReady() bool {
	return cfg.clientID != "" && cfg.tokenEndpoint != ""
}
func (cfg *settings) deviceReady() bool { return cfg.oauthReady() && cfg.deviceEndpoint != "" }
func (cfg *settings) browserReady() bool {
	return cfg.browserAuthorize != "" && cfg.browserRedirect != "" && cfg.oauthReady()
}

func (cfg *settings) sameOAuth(other *settings) bool {
	return cfg.clientID == other.clientID && cfg.tokenEndpoint == other.tokenEndpoint &&
		cfg.caFile == other.caFile && cfg.fallbackProxy == other.fallbackProxy
}

func parseSettings(raw []byte) (settings, error) {
	cfg := bundledSettings()
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal(raw, &fields); err != nil {
		return cfg, errors.New("plugin configuration must be a YAML mapping")
	}
	for _, setting := range []struct {
		name     string
		dst      *int
		min, max int
	}{
		{"page-size", &cfg.pageSize, 1, maxPerPage},
		{"bps-timeout-seconds", &cfg.timeoutSeconds, 5, 600},
	} {
		if node, ok := fields[setting.name]; ok && (node.ShortTag() != "!!int" || node.Decode(setting.dst) != nil ||
			*setting.dst < setting.min || *setting.dst > setting.max) {
			return cfg, errors.New(setting.name + " is out of range")
		}
	}
	if enabled, ok := fields["bps-enabled"]; ok && (enabled.ShortTag() != "!!bool" || enabled.Decode(&cfg.enabled) != nil) {
		return cfg, errors.New("bps-enabled must be a boolean")
	}
	for name, dst := range map[string]*string{
		"bps-key-sha256": &cfg.keyHash, "bps-proxy-url": &cfg.fallbackProxy, "bps-ca-file": &cfg.caFile,
	} {
		if node, ok := fields[name]; ok {
			if node.ShortTag() != "!!str" || node.Decode(dst) != nil {
				return cfg, errors.New(name + " must be a string")
			}
			*dst = strings.TrimSpace(*dst)
		}
	}
	if !validProxy(cfg.fallbackProxy) {
		return cfg, errors.New("bps-proxy-url must be direct or a supported proxy URL")
	}
	if cfg.keyHash != "" {
		digest, err := hex.DecodeString(cfg.keyHash)
		if err != nil || len(digest) != sha256.Size {
			return cfg, errors.New("bps-key-sha256 must contain a SHA-256 digest in hexadecimal")
		}
		cfg.keyHash = hex.EncodeToString(digest)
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
	for _, mapping := range []struct {
		name  string
		dst   *map[string]string
		valid func(string) bool
	}{
		{"bps-model-mappings", &cfg.modelAliases, modelName.MatchString},
		{"bps-effort-mappings", &cfg.effortAliases, validEffort},
	} {
		node, ok := fields[mapping.name]
		if !ok {
			continue
		}
		if node.Kind != yaml.MappingNode || node.Decode(mapping.dst) != nil || len(*mapping.dst) > 100 {
			return cfg, errors.New(mapping.name + " must be a mapping of up to 100 entries")
		}
		for from, to := range *mapping.dst {
			if !mapping.valid(from) || !mapping.valid(to) {
				return cfg, errors.New(mapping.name + " contains an invalid mapping")
			}
		}
	}
	cfg.scopes = make(map[string]string)
	for name, node := range fields {
		id, found := strings.CutPrefix(name, apiKeyPrefix)
		if !found {
			continue
		}
		var value string
		if !keyID.MatchString(id) || node.ShortTag() != "!!str" || node.Decode(&value) != nil || !keyValue.MatchString(value) {
			return cfg, errors.New("invalid BPS API key")
		}
		digest := keyDigest(value)
		cfg.scopes[callerScope(digest)] = digest
	}
	return cfg, nil
}

func keyDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func (cfg *settings) upstreamModel(name string) string {
	if mapped, ok := cfg.modelAliases[name]; ok {
		return mapped
	}
	return name
}

func validEffort(effort string) bool {
	switch effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		return true
	}
	return false
}
