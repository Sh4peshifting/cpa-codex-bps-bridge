package bridge

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	provider       = "cpa-bps"
	providerPrefix = provider + "/"
	responses      = "openai-response"
	chat           = "openai"
	codex          = "codex"
)

func (p *Plugin) providerCall(method string, body []byte) []byte {
	cfg := p.settings.Load()
	switch method {
	case pluginabi.MethodFrontendAuthIdentifier, pluginabi.MethodExecutorIdentifier, pluginabi.MethodAuthIdentifier:
		return success(map[string]string{"identifier": provider})
	case pluginabi.MethodFrontendAuthAuthenticate:
		return decodeCall(body, func(req pluginapi.FrontendAuthRequest) []byte {
			if cfg.enabled && req.Method == http.MethodGet && req.Path == "/v1/responses" &&
				websocketUpgrade(req.Headers) {
				digest := cfg.headerKey(req.Headers)
				if digest == "" {
					return cfg.authenticate(req)
				}
				if status := p.sockets.open(req.Headers.Get("Sec-WebSocket-Key"), digest, time.Now()); status != 0 {
					return success(pluginapi.FrontendAuthResponse{DenyStatusCode: status, DenyMessage: "BPS could not start a new WebSocket session"})
				}
			}
			return cfg.authenticate(req)
		})
	case pluginabi.MethodModelRoute:
		return decodeCall(body, cfg.route)
	case pluginabi.MethodRequestInterceptBefore:
		return decodeCall(body, func(req pluginapi.RequestInterceptRequest) []byte {
			if websocketUpgrade(req.Headers) && p.sockets.known(req.Headers.Get("Sec-WebSocket-Key")) && !cfg.authenticated(req.Metadata) {
				return interceptError(403, "bps_key_required", "the BPS key has changed; start a new WebSocket connection")
			}
			return cfg.beforeExecution(req)
		})
	case pluginabi.MethodRequestComplete:
		return decodeCall(body, func(req pluginapi.RequestCompletion) []byte {
			p.clearDispatch(req.RequestID)
			return success(struct{}{})
		})
	case pluginabi.MethodResponseInterceptAfter:
		return decodeCall(body, cfg.modelCatalog)
	case pluginabi.MethodRequestInterceptAfter:
		return success(pluginapi.RequestInterceptResponse{})
	case pluginabi.MethodAuthParse:
		return decodeCall(body, cfg.parseCredential)
	case pluginabi.MethodModelStatic:
		return success(pluginapi.ModelResponse{Provider: provider, Models: []pluginapi.ModelInfo{}})
	case pluginabi.MethodModelForAuth:
		return decodeCall(body, cfg.modelsForAuth)
	case pluginabi.MethodExecutorExecuteStream:
		return decodeCall(body, p.executeStream)
	case pluginabi.MethodExecutorExecute:
		return decodeCall(body, p.execute)
	case pluginabi.MethodAuthLoginStart, pluginabi.MethodAuthLoginPoll:
		return ErrorEnvelope("unsupported_operation", "start BPS device authorization from the plugin management page")
	case pluginabi.MethodAuthRefresh:
		return ErrorEnvelope("unsupported_operation", "BPS credentials require manual reauthorization")
	case pluginabi.MethodExecutorCountTokens, pluginabi.MethodExecutorHTTPRequest:
		return executorError(http.StatusBadRequest, "bps_unsupported", "BPS supports Responses and Chat Completions generation only")
	default:
		return ErrorEnvelope("unknown_method", "plugin does not implement this method")
	}
}

func decodeCall[T any](raw []byte, call func(T) []byte) []byte {
	var request T
	if json.Unmarshal(raw, &request) != nil {
		return ErrorEnvelope("invalid_request", "invalid provider RPC request")
	}
	return call(request)
}

func (cfg *settings) authenticate(req pluginapi.FrontendAuthRequest) []byte {
	digest := cfg.headerKey(req.Headers)
	if digest == "" {
		return success(pluginapi.FrontendAuthResponse{})
	}
	switch {
	case !cfg.enabled:
		return success(pluginapi.FrontendAuthResponse{DenyStatusCode: 503, DenyMessage: "BPS forwarding is disabled"})
	case req.Method == http.MethodGet && req.Path == "/v1/models" && req.Headers.Get("Upgrade") == "":
		return success(pluginapi.FrontendAuthResponse{Authenticated: true, Principal: principal(digest)})
	case req.Method == http.MethodGet && req.Path == "/v1/responses" && websocketUpgrade(req.Headers):
		return success(pluginapi.FrontendAuthResponse{Authenticated: true, Principal: principal(digest)})
	case req.Method == http.MethodPost && req.Headers.Get("Upgrade") == "" &&
		(req.Path == "/v1/responses" || req.Path == "/v1/chat/completions"):
		return success(pluginapi.FrontendAuthResponse{Authenticated: true, Principal: principal(digest)})
	default:
		return success(pluginapi.FrontendAuthResponse{DenyStatusCode: 400, DenyMessage: "BPS key supports Responses, Chat Completions and GET /v1/models"})
	}
}

func (cfg *settings) headerKey(headers http.Header) string {
	values := headers.Values("Authorization")
	if len(values) != 1 || (len(cfg.scopes) == 0 && cfg.keyHash == "") {
		return ""
	}
	scheme, token, ok := strings.Cut(strings.TrimSpace(values[0]), " ")
	token = strings.TrimSpace(token)
	if !ok || !strings.EqualFold(scheme, "Bearer") || !keyValue.MatchString(token) {
		return ""
	}
	digest := keyDigest(token)
	if subtle.ConstantTimeCompare([]byte(digest), []byte(cfg.keyHash)) == 1 || cfg.scopes[callerScope(digest)] == digest {
		return digest
	}
	return ""
}

func principal(digest string) string { return provider + ":" + digest }

func callerScope(digest string) string {
	return keyDigest("cli-proxy-api:caller-scope:v1\x00" + principal(digest))
}

func (cfg *settings) callerKey(metadata map[string]any) string {
	scope, _ := metadata[pluginapi.CallerScopeMetadataKey].(string)
	if cfg.keyHash != "" && subtle.ConstantTimeCompare([]byte(scope), []byte(callerScope(cfg.keyHash))) == 1 {
		return cfg.keyHash
	}
	return cfg.scopes[scope]
}

func (cfg *settings) authenticated(metadata map[string]any) bool {
	return cfg.callerKey(metadata) != ""
}

func (cfg *settings) route(req pluginapi.ModelRouteRequest) []byte {
	if !cfg.enabled || !cfg.authenticated(req.Metadata) || (req.SourceFormat != responses && req.SourceFormat != chat) ||
		!modelName.MatchString(req.RequestedModel) {
		return success(pluginapi.ModelRouteResponse{})
	}
	return success(pluginapi.ModelRouteResponse{
		Handled: true, TargetKind: pluginapi.ModelRouteTargetProvider, Target: provider,
		TargetModel: providerPrefix + cfg.upstreamModel(req.RequestedModel),
	})
}

func (cfg *settings) beforeExecution(req pluginapi.RequestInterceptRequest) []byte {
	selected := cfg.authenticated(req.Metadata)
	if !selected && cfg.headerKey(req.Headers) == "" {
		if strings.HasPrefix(req.Model, providerPrefix) {
			return interceptError(403, "bps_key_required", "a dedicated BPS caller key is required")
		}
		return success(pluginapi.RequestInterceptResponse{})
	}
	switch {
	case !selected:
		return interceptError(403, "bps_key_isolation", "use a BPS-only key outside CPA's ordinary key list")
	case !cfg.enabled:
		return interceptError(503, "bps_disabled", "BPS forwarding is disabled")
	case req.SourceFormat != responses && req.SourceFormat != chat:
		return interceptError(400, "bps_unsupported", "BPS supports Responses and Chat Completions generation only")
	case !modelName.MatchString(req.RequestedModel):
		return interceptError(400, "bps_model_not_enabled", "the requested model is not enabled for BPS")
	case req.Model != providerPrefix+cfg.upstreamModel(req.RequestedModel):
		// When the host declines a provider route with no eligible credentials,
		// it may resolve the same name to Codex. Stop before any upstream call.
		return interceptError(503, "bps_provider_unavailable", "BPS provider has no available route")
	default:
		return success(pluginapi.RequestInterceptResponse{})
	}
}

func interceptError(status int, code, message string) []byte {
	return success(pluginapi.RequestInterceptResponse{
		Terminate: true, StatusCode: status, ResponseHeaders: http.Header{"Content-Type": {"application/json"}},
		ResponseBody: apiErrorJSON(code, message),
	})
}

func apiErrorJSON(code, message string) []byte {
	body, _ := json.Marshal(map[string]any{"error": map[string]string{
		"type": "bps_error", "code": code, "message": message,
	}})
	return body
}

func (cfg *settings) parseCredential(req pluginapi.AuthParseRequest) []byte {
	cred, ok := parseCredential(req.RawJSON)
	if req.Provider != provider || !ok {
		return success(pluginapi.AuthParseResponse{})
	}
	runnable := cred.matchesSettings(cfg) && cred.Expires.After(time.Now())
	return success(pluginapi.AuthParseResponse{Handled: true, Auth: pluginapi.AuthData{
		Provider: provider, FileName: req.FileName, Label: "BPS " + req.FileName,
		ProxyURL: cred.ProxyURL, Disabled: cred.Disabled || !runnable,
		StorageJSON: req.RawJSON, NextRefreshAfter: time.Now().AddDate(50, 0, 0),
	}})
}

func (cfg *settings) modelsForAuth(req pluginapi.AuthModelRequest) []byte {
	result := pluginapi.ModelResponse{Provider: provider, Models: []pluginapi.ModelInfo{}}
	cred, valid := parseCredential(req.StorageJSON)
	if req.AuthProvider == provider && valid && cred.matchesSettings(cfg) {
		for _, model := range cred.availableModels(cfg) {
			result.Models = append(result.Models, pluginapi.ModelInfo{
				ID: providerPrefix + model.ID, DisplayName: firstIdentity(model.Name, model.ID), OwnedBy: provider, Object: "model",
				SupportedInputModalities: []string{"text", "image"}, SupportedOutputModalities: []string{"text"},
			})
		}
	}
	return success(result)
}

// The scheduler's prefixed IDs stay internal. A native caller sees the normal
// catalog, and a dedicated caller sees only models published by the BPS pool.
func (cfg *settings) modelCatalog(req pluginapi.ResponseInterceptRequest) []byte {
	var response pluginapi.ResponseInterceptResponse
	if req.Kind != pluginapi.ResponseInterceptKindModelList {
		return success(response)
	}
	var catalog map[string]json.RawMessage
	var data []json.RawMessage
	if json.Unmarshal(req.Body, &catalog) != nil {
		return success(response)
	}
	field, idField := "data", "id"
	if _, found := catalog["data"]; !found {
		field, idField = "models", "slug"
	}
	if json.Unmarshal(catalog[field], &data) != nil || data == nil {
		return success(response)
	}
	bps := cfg.authenticated(req.Metadata)
	changed := bps
	filtered := make([]json.RawMessage, 0, len(data))
	seen := make(map[string]bool)
	for _, item := range data {
		var model map[string]json.RawMessage
		var id string
		_ = json.Unmarshal(item, &model)
		_ = json.Unmarshal(model[idField], &id)
		name, internal := strings.CutPrefix(id, providerPrefix)
		if !internal {
			if !bps {
				filtered = append(filtered, item)
			}
			continue
		}
		changed = true
		if !bps {
			continue
		}
		for _, clientModel := range cfg.clientModels(name) {
			if seen[clientModel] {
				continue
			}
			seen[clientModel] = true
			model[idField], _ = json.Marshal(clientModel)
			updated, _ := json.Marshal(model)
			filtered = append(filtered, updated)
		}
	}
	if changed {
		catalog[field], _ = json.Marshal(filtered)
		response.Body, _ = json.Marshal(catalog)
	}
	return success(response)
}

func (cfg *settings) clientModels(upstream string) []string {
	names := []string{}
	if cfg.upstreamModel(upstream) == upstream {
		names = append(names, upstream)
	}
	for alias, target := range cfg.modelAliases {
		if alias != upstream && target == upstream {
			names = append(names, alias)
		}
	}
	slices.Sort(names)
	return names
}
