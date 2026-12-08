package bridge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const browserLoginTTL = 15 * time.Minute

func (cfg *settings) sameBrowser(other *settings) bool {
	return cfg.browserAuthorize == other.browserAuthorize && cfg.browserRedirect == other.browserRedirect
}

func (p *Plugin) startBrowserLogin(cfg *settings, index string) pluginapi.ManagementResponse {
	if !cfg.browserReady() {
		return managementError(409, "bps_browser_oauth_not_configured")
	}
	identity, _, err := p.codexIdentity(index, cfg.verifyMode)
	if err != nil {
		return managementError(409, "codex_identity_unavailable")
	}
	if !p.canStartLogin() {
		return managementError(429, "too_many_pending_authorizations")
	}
	var random [32]byte
	rand.Read(random[:])
	verifier := base64.RawURLEncoding.EncodeToString(random[:])
	state := rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	endpoint, _ := url.Parse(cfg.browserAuthorize)
	endpoint.RawQuery = url.Values{
		"client_id": {cfg.clientID}, "redirect_uri": {cfg.browserRedirect},
		"response_type": {"code"}, "scope": {"openid email profile organization.read"},
		"state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}.Encode()
	p.logins[state] = &loginState{cfg: cfg, index: index, identity: identity, verifier: verifier, expires: time.Now().Add(browserLoginTTL)}
	return managementJSON(200, map[string]any{"authorization_url": endpoint.String(), "state": state, "expires_in": int(browserLoginTTL / time.Second)})
}

func (p *Plugin) finishBrowserLogin(cfg *settings, input bindingRequest) pluginapi.ManagementResponse {
	state := p.logins[input.Login]
	if state == nil || state.verifier == "" || state.index != input.AuthIndex || !cfg.browserReady() ||
		!state.expires.After(time.Now()) || !state.cfg.sameOAuth(cfg) || !state.cfg.sameBrowser(cfg) {
		return managementError(404, "bps_browser_session_expired")
	}
	if len(input.Code) < 1 || len(input.Code) > 4096 || strings.ContainsAny(input.Code, " \t\r\n") {
		return managementError(400, "bps_browser_code_invalid")
	}
	// An exchange may consume the code even if its response is lost.
	delete(p.logins, input.Login)
	expected, proxy, err := p.codexIdentity(state.index, cfg.verifyMode)
	if err != nil || expected != state.identity {
		return managementError(409, "codex_identity_changed")
	}
	client, err := upstreamClient(cfg.proxyForAccount(proxy), cfg.caFile)
	if err != nil {
		return managementError(409, "bps_transport_configuration_invalid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defer client.CloseIdleConnections()
	token, status, err := formRequest[tokenReply](ctx, client, cfg.tokenEndpoint, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {cfg.clientID}, "redirect_uri": {cfg.browserRedirect},
		"code": {input.Code}, "code_verifier": {state.verifier},
	})
	if err != nil || status >= 500 || status == http.StatusTooManyRequests {
		return managementError(502, "bps_token_request_failed")
	}
	if status != http.StatusOK || token.protocolCode() != "" {
		return managementError(403, "bps_browser_authorization_denied")
	}
	return p.saveAuthorization(ctx, client, cfg, state, token)
}
