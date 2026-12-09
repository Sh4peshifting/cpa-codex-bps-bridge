package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"golang.org/x/time/rate"
)

const (
	ID             = "cpa-codex-bps-bridge"
	Name           = "CPA Codex BPS Bridge"
	Repository     = "https://github.com/Sh4peshifting/cpa-codex-bps-bridge"
	management     = "/v0/management/plugins/" + ID
	resource       = "/v0/resource/plugins/" + ID
	testedHost     = "v8.1.18"
	defaultPerPage = 20
	maxPerPage     = 100
)

type Plugin struct {
	version          string
	callHost         func(string, []byte) ([]byte, error)
	settings         atomic.Pointer[settings]
	bindingMu        sync.Mutex
	logins           map[string]*loginState
	sockets          socketSessions
	active           chan struct{}
	starts           *rate.Limiter
	dispatched       sync.Map
	catalogLifecycle sync.Mutex
	catalogFetch     sync.Mutex
	catalogWake      chan struct{}
	catalogCancel    context.CancelFunc
	catalogDone      chan struct{}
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
	Capabilities  map[string]any     `json:"capabilities"`
}

func New(version string, callHost func(string, []byte) ([]byte, error)) *Plugin {
	p := &Plugin{
		version: version, callHost: callHost, logins: make(map[string]*loginState),
		active: make(chan struct{}, 64), starts: rate.NewLimiter(8, 2), catalogWake: make(chan struct{}, 1),
	}
	cfg := bundledSettings()
	p.settings.Store(&cfg)
	return p
}

func (p *Plugin) Call(method string, body []byte) []byte {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		return p.configure(body)
	case pluginabi.MethodPluginQuiesce, pluginabi.MethodPluginShutdown:
		p.stopCatalogSync()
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
		return p.providerCall(method, body)
	}
}

func (p *Plugin) configure(body []byte) []byte {
	var req lifecycleRequest
	if json.Unmarshal(body, &req) != nil {
		return ErrorEnvelope("invalid_config", "invalid lifecycle request")
	}
	const schema = pluginabi.SchemaVersionSchedulerPickCancel
	if req.SchemaVersion < schema {
		return ErrorEnvelope("unsupported_host", "CLIProxyAPI must support plugin RPC schema 11 or newer")
	}
	cfg, err := parseSettings(req.ConfigYAML)
	if err != nil {
		return ErrorEnvelope("invalid_config", err.Error())
	}
	p.settings.Store(&cfg)
	p.startCatalogSync()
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
			}, {
				Name: "bps-enabled", Type: pluginapi.ConfigFieldTypeBoolean, Default: false,
				Description: "开放 BPS 请求。请在插件设置中管理 API 密钥。",
			}, {
				Name: "bps-timeout-seconds", Type: pluginapi.ConfigFieldTypeInteger, Default: 120,
				Description: "单次 BPS 请求的总超时，5 至 600 秒。",
			}},
		},
		Capabilities: map[string]any{
			"management_api": true, "frontend_auth_provider": true, "frontend_auth_provider_omit_body": true,
			"model_router": true, "request_interceptor": true, "request_interceptor_omit_body_before": true,
			"request_interceptor_omit_body_after": true, "request_lifecycle_plugin": true, "auth_provider": true, "model_provider": true,
			"executor": true, "executor_model_scope": "oauth", "response_interceptor": true,
			"executor_input_formats": []string{responses, chat}, "executor_output_formats": []string{codex, responses},
		},
	})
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
			{Method: http.MethodGet, Path: management + "/setup"},
			{Method: http.MethodPost, Path: management + "/setup/key"},
			{Method: http.MethodGet, Path: management + "/models"},
			{Method: http.MethodPost, Path: management + "/models"},
			{Method: http.MethodGet, Path: management + "/accounts"},
			{Method: http.MethodGet, Path: management + "/accounts/detail"},
			{Method: http.MethodPost, Path: management + "/accounts/routing"},
			{Method: http.MethodPost, Path: management + "/bps/start"},
			{Method: http.MethodPost, Path: management + "/bps/poll"},
			{Method: http.MethodPost, Path: management + "/bps/browser/start"},
			{Method: http.MethodPost, Path: management + "/bps/browser/finish"},
			{Method: http.MethodPost, Path: management + "/bps/toggle"},
			{Method: http.MethodPost, Path: management + "/bps/unbind"},
			{Method: http.MethodPost, Path: management + "/bps/cancel"},
		},
	}
}
