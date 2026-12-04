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
	pageSize       int
	enabled        bool
	keyHash        string
	models         []string
	websocket      string
	deviceEndpoint string
	tokenEndpoint  string
	devicePoll     string
	verifyURL      string
	redirectURL    string
	fallbackProxy  string
	caFile         string
	introspect     string
	clientID       string
	audience       string
	timeoutSeconds int
}

func (cfg *settings) hasModel(name string) bool { return slices.Contains(cfg.models, name) }

func (cfg *settings) configured() bool {
	return cfg.keyHash != "" && len(cfg.models) != 0 && cfg.websocket != "" &&
		cfg.deviceEndpoint != "" && cfg.tokenEndpoint != "" && cfg.introspect != "" &&
		cfg.clientID != "" && cfg.audience != "" &&
		(cfg.devicePoll == "" || (cfg.verifyURL != "" && cfg.redirectURL != ""))
}

func parseSettings(raw []byte) (settings, error) {
	cfg := settings{pageSize: defaultPerPage, timeoutSeconds: 120}
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal(raw, &fields); err != nil {
		return cfg, errors.New("plugin configuration must be a YAML mapping")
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
		{"bps-device-poll-url", &cfg.devicePoll, "https"},
		{"bps-device-verification-url", &cfg.verifyURL, ""},
		{"bps-oauth-redirect-url", &cfg.redirectURL, "https"},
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
	if (cfg.devicePoll != "" && (cfg.verifyURL == "" || cfg.redirectURL == "")) ||
		(cfg.devicePoll == "" && cfg.redirectURL != "") {
		return cfg, errors.New("the BPS device exchange requires the poll, verification and redirect URLs")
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
		return cfg, errors.New("BPS activation requires a dedicated key hash, model IDs and service-authorized endpoints/client/audience")
	}
	return cfg, nil
}

func validEndpoint(raw, scheme string, allowQuery bool) bool {
	endpoint, err := url.Parse(raw)
	return err == nil && endpoint.Scheme == scheme && endpoint.Hostname() != "" && endpoint.User == nil &&
		(allowQuery || (endpoint.RawQuery == "" && !endpoint.ForceQuery)) && endpoint.Fragment == "" && endpoint.Opaque == ""
}
