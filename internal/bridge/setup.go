package bridge

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func (p *Plugin) setup() pluginapi.ManagementResponse {
	cfg := p.settings.Load()
	return managementJSON(http.StatusOK, map[string]any{
		"enabled": cfg.enabled, "legacy_key": cfg.keyHash != "",
		"model_mappings": cfg.modelAliases, "effort_mappings": cfg.effortAliases,
		"configuration": map[string]string{
			"client_id": cfg.clientID, "authorization_url": cfg.browserAuthorize, "pkce": "S256",
			"browser_redirect_url": cfg.browserRedirect, "device_url": cfg.deviceEndpoint,
			"device_poll_url": cfg.devicePoll, "device_verification_url": cfg.verifyURL,
			"device_redirect_url": cfg.redirectURL, "token_url": cfg.tokenEndpoint,
			"websocket_url": cfg.websocket, "models_url": nativeModelsURL,
		},
	})
}

func generateSetupKey() pluginapi.ManagementResponse {
	var random [32]byte
	rand.Read(random[:])
	key := "cpa-bps-" + base64.RawURLEncoding.EncodeToString(random[:])
	return managementJSON(http.StatusOK, map[string]string{"key": key})
}
