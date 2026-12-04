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
	introspect     string
	clientID       string
	audience       string
	timeoutSeconds int
}

func (cfg *settings) hasModel(name string) bool { return slices.Contains(cfg.models, name) }

func (cfg *settings) configured() bool {
	return cfg.keyHash != "" && len(cfg.models) != 0 && cfg.websocket != "" &&
		cfg.deviceEndpoint != "" && cfg.tokenEndpoint != "" && cfg.introspect != "" &&
		cfg.clientID != "" && cfg.audience != ""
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
		if *field.dst != "" && field.scheme != "" && !validEndpoint(*field.dst, field.scheme) {
			return cfg, errors.New(field.name + " must use " + field.scheme + " with a host and without credentials, query or fragment")
		}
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

func validEndpoint(raw, scheme string) bool {
	endpoint, err := url.Parse(raw)
	return err == nil && endpoint.Scheme == scheme && endpoint.Hostname() != "" && endpoint.User == nil &&
		endpoint.RawQuery == "" && !endpoint.ForceQuery && endpoint.Fragment == "" && endpoint.Opaque == ""
}
