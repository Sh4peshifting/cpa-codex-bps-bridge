package bridge

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

const (
	ID             = "cpa-codex-bps-bridge"
	Name           = "CPA Codex BPS Bridge"
	Repository     = "https://github.com/Sh4peshifting/cpa-codex-bps-bridge"
	management     = "/v0/management/plugins/" + ID
	resource       = "/v0/resource/plugins/" + ID
	testedHost     = "v8.1.14"
	defaultPerPage = 20
	maxPerPage     = 100
)

type Plugin struct {
	version  string
	callHost func(string) ([]byte, error)
	settings atomic.Pointer[settings]
}

type settings struct {
	pageSize int
}

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type lifecycleRequest struct {
	ConfigYAML    []byte `json:"config_yaml"`
	SchemaVersion uint32 `json:"schema_version"`
}

type registration struct {
	SchemaVersion uint32             `json:"schema_version"`
	Metadata      pluginapi.Metadata `json:"metadata"`
	Capabilities  map[string]bool    `json:"capabilities"`
}

func New(version string, callHost func(string) ([]byte, error)) *Plugin {
	p := &Plugin{version: version, callHost: callHost}
	p.settings.Store(&settings{pageSize: defaultPerPage})
	return p
}

func (p *Plugin) Call(method string, body []byte) []byte {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		return p.configure(body)
	case pluginabi.MethodPluginQuiesce, pluginabi.MethodPluginShutdown:
		return success(struct{}{})
	case pluginabi.MethodManagementRegister:
		var req pluginapi.ManagementRegistrationRequest
		if json.Unmarshal(body, &req) != nil ||
			req.BasePath != "/v0/management" || req.ResourceBasePath != resource {
			return ErrorEnvelope("unsupported_host", "unexpected CLIProxyAPI management route prefixes")
		}
		return success(p.routes())
	case pluginabi.MethodManagementHandle:
		var req pluginapi.ManagementRequest
		if json.Unmarshal(body, &req) != nil {
			return ErrorEnvelope("invalid_request", "invalid management request")
		}
		return success(p.manage(req))
	default:
		return ErrorEnvelope("unknown_method", "plugin does not implement this method")
	}
}

func (p *Plugin) configure(body []byte) []byte {
	var req lifecycleRequest
	if json.Unmarshal(body, &req) != nil {
		return ErrorEnvelope("invalid_config", "invalid lifecycle request")
	}
	const schema = pluginabi.SchemaVersionRawManagementResponse
	if req.SchemaVersion < schema {
		return ErrorEnvelope("unsupported_host", "CLIProxyAPI must support plugin management JSON schema 6 or newer")
	}
	cfg, err := parseSettings(req.ConfigYAML)
	if err != nil {
		return ErrorEnvelope("invalid_config", err.Error())
	}
	p.settings.Store(&cfg)
	return success(registration{
		SchemaVersion: schema,
		Metadata: pluginapi.Metadata{
			Name:             Name,
			Version:          p.version,
			Author:           "Sh4peshifting",
			GitHubRepository: Repository,
			ConfigFields: []pluginapi.ConfigField{{
				Name:        "page-size",
				Type:        pluginapi.ConfigFieldTypeInteger,
				Default:     defaultPerPage,
				Description: "Codex 诊断列表的默认每页数量，1 至 100。保存后对下一次列表请求生效。",
			}},
		},
		Capabilities: map[string]bool{"management_api": true},
	})
}

func parseSettings(raw []byte) (settings, error) {
	cfg := settings{pageSize: defaultPerPage}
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
		var value bool
		if enabled.ShortTag() != "!!bool" || enabled.Decode(&value) != nil || value {
			return cfg, errors.New("BPS execution requires a CLIProxyAPI post-selection executor capability")
		}
	}
	return cfg, nil
}

func success(value any) []byte {
	result, err := json.Marshal(value)
	if err != nil {
		return ErrorEnvelope("internal_error", "could not encode plugin response")
	}
	body, _ := json.Marshal(envelope{OK: true, Result: result})
	return body
}

func ErrorEnvelope(code, message string) []byte {
	result, _ := json.Marshal(envelope{Error: &rpcError{Code: code, Message: message}})
	return result
}

func (p *Plugin) routes() pluginapi.ManagementRegistrationResponse {
	return pluginapi.ManagementRegistrationResponse{
		Resources: resources,
		Routes: []pluginapi.ManagementRoute{
			{Method: http.MethodGet, Path: management + "/status"},
			{Method: http.MethodGet, Path: management + "/accounts"},
		},
	}
}
