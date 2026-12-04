package bridge

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type loginState struct {
	cfg        *settings
	index      string
	deviceCode string
	expires    time.Time
	nextPoll   time.Time
	interval   time.Duration
}

type deviceReply struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type tokenReply struct {
	Token     string `json:"access_token"`
	Type      string `json:"token_type"`
	ExpiresIn int    `json:"expires_in"`
	Error     string `json:"error"`
}

type introspectionReply struct {
	Active   bool            `json:"active"`
	ClientID string          `json:"client_id"`
	Audience json.RawMessage `json:"aud"`
	Subject  string          `json:"sub"`
	Expires  int64           `json:"exp"`
	accountIdentity
}

func identityFromCodexFile(raw, fileAccount string) accountIdentity {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return accountIdentity{}
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return accountIdentity{}
	}
	var claims struct {
		Auth struct {
			Account   string `json:"chatgpt_account_id"`
			User      string `json:"chatgpt_user_id"`
			Workspace string `json:"workspace_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if json.Unmarshal(body, &claims) != nil ||
		(fileAccount != "" && fileAccount != claims.Auth.Account) {
		return accountIdentity{}
	}
	workspace := claims.Auth.Workspace
	if workspace == "" {
		// The selected ChatGPT account ID identifies the workspace in native
		// Codex credentials without a separate workspace claim.
		workspace = claims.Auth.Account
	}
	return accountIdentity{claims.Auth.Account, claims.Auth.User, workspace}
}

func formRequest[T any](ctx context.Context, client *http.Client, endpoint string, data url.Values) (T, int, error) {
	var result T
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(data.Encode()))
	if err != nil {
		return result, 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return result, 0, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&result); err != nil {
		return result, resp.StatusCode, err
	}
	return result, resp.StatusCode, nil
}

func audienceMatches(raw json.RawMessage, expected string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == expected
	}
	var many []string
	if json.Unmarshal(raw, &many) != nil {
		return false
	}
	for _, aud := range many {
		if aud == expected {
			return true
		}
	}
	return false
}

func verifyToken(ctx context.Context, client *http.Client, cfg *settings, token tokenReply, expected accountIdentity, now time.Time) (time.Time, error) {
	if !strings.EqualFold(token.Type, "Bearer") || token.Token == "" || token.ExpiresIn < 1 ||
		token.ExpiresIn > 365*24*60*60 || strings.ContainsAny(token.Token, " \t\r\n") {
		return time.Time{}, errors.New("BPS OAuth returned an invalid bearer credential")
	}
	proof, status, err := formRequest[introspectionReply](ctx, client, cfg.introspect,
		url.Values{"token": {token.Token}, "client_id": {cfg.clientID}})
	if err != nil || status != 200 || !proof.Active || proof.ClientID != cfg.clientID ||
		!audienceMatches(proof.Audience, cfg.audience) || !proof.accountIdentity.complete() ||
		proof.accountIdentity != expected || proof.Subject == "" {
		return time.Time{}, errors.New("BPS credential failed issuer, audience or account identity verification")
	}
	expires := time.Unix(proof.Expires, 0)
	local := now.Add(time.Duration(token.ExpiresIn) * time.Second)
	if local.Before(expires) {
		expires = local
	}
	if !expires.After(now) {
		return time.Time{}, errors.New("BPS credential has expired")
	}
	return expires, nil
}

type bindingRequest struct {
	AuthIndex string `json:"auth_index"`
	Login     string `json:"login"`
	Enabled   *bool  `json:"enabled"`
}

func (p *Plugin) binding(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	var input bindingRequest
	if len(req.Body) > 4096 || json.Unmarshal(req.Body, &input) != nil || len(input.AuthIndex) > 128 {
		return managementError(400, "invalid_binding_request")
	}
	p.bindingMu.Lock()
	defer p.bindingMu.Unlock()
	cfg := p.settings.Load()
	switch req.Path {
	case management + "/bps/start":
		return p.startDeviceLogin(cfg, input.AuthIndex)
	case management + "/bps/poll":
		return p.pollDeviceLogin(cfg, input.AuthIndex, input.Login)
	case management + "/bps/unbind":
		cred, err := p.credentialFor(input.AuthIndex)
		if err != nil {
			return managementError(404, "bps_binding_missing")
		}
		cred.Token = ""
		cred.Identity = accountIdentity{}
		cred.Disabled = true
		cred.Expires = time.Time{}
		cred.ProxyURL = ""
		if p.writeCredential(cred) != nil {
			return managementError(503, "bps_credential_save_failed")
		}
		return managementJSON(200, map[string]string{"status": "unbound"})
	case management + "/bps/toggle":
		if input.Enabled == nil {
			return managementError(400, "missing_enabled")
		}
		cred, err := p.credentialFor(input.AuthIndex)
		if err != nil {
			return managementError(404, "bps_binding_missing")
		}
		if *input.Enabled {
			id, proxy, err := p.codexIdentity(input.AuthIndex)
			if err != nil || id != cred.Identity || !cred.matchesSettings(cfg) || !cred.Expires.After(time.Now()) {
				return managementError(409, "bps_reauthorization_required")
			}
			cred.ProxyURL = proxy
		}
		cred.Disabled = !*input.Enabled
		if p.writeCredential(cred) != nil {
			return managementError(503, "bps_credential_save_failed")
		}
		return managementJSON(200, map[string]bool{"enabled": *input.Enabled})
	default:
		return managementError(404, "not_found")
	}
}

func (p *Plugin) startDeviceLogin(cfg *settings, index string) pluginapi.ManagementResponse {
	if !cfg.configured() {
		return managementError(409, "bps_oauth_not_configured")
	}
	_, proxy, err := p.codexIdentity(index)
	if err != nil {
		return managementError(409, "codex_identity_unavailable")
	}
	now := time.Now()
	for key, value := range p.logins {
		if !value.expires.After(now) {
			delete(p.logins, key)
		}
	}
	if len(p.logins) >= 128 {
		return managementError(429, "too_many_pending_authorizations")
	}
	client, err := upstreamClient(proxy)
	if err != nil {
		return managementError(409, "invalid_account_proxy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defer client.CloseIdleConnections()
	resp, status, err := formRequest[deviceReply](ctx, client, cfg.deviceEndpoint,
		url.Values{"client_id": {cfg.clientID}})
	if err != nil || status != 200 || resp.DeviceCode == "" || resp.UserCode == "" ||
		!safeVerificationURL(resp.VerificationURI) || resp.ExpiresIn < 1 || resp.ExpiresIn > 1800 {
		return managementError(502, "bps_device_authorization_failed")
	}
	handle := rand.Text()
	interval := time.Duration(max(resp.Interval, 5)) * time.Second
	p.logins[handle] = &loginState{cfg: cfg, index: index, deviceCode: resp.DeviceCode,
		expires: now.Add(time.Duration(resp.ExpiresIn) * time.Second), interval: interval, nextPoll: now.Add(interval)}
	return managementJSON(200, map[string]any{"login": handle, "user_code": resp.UserCode,
		"verification_uri": resp.VerificationURI, "expires_in": resp.ExpiresIn, "interval": int(interval / time.Second)})
}

func safeVerificationURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}

func (p *Plugin) pollDeviceLogin(cfg *settings, index, handle string) pluginapi.ManagementResponse {
	state := p.logins[handle]
	if state == nil || state.index != index || state.cfg != cfg || !state.expires.After(time.Now()) {
		return managementError(404, "bps_device_session_expired")
	}
	now := time.Now()
	if now.Before(state.nextPoll) {
		return managementJSON(200, map[string]string{"status": "pending"})
	}
	state.nextPoll = now.Add(state.interval)
	expected, proxy, err := p.codexIdentity(index)
	if err != nil {
		return managementError(409, "codex_identity_unavailable")
	}
	client, err := upstreamClient(proxy)
	if err != nil {
		return managementError(409, "invalid_account_proxy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defer client.CloseIdleConnections()
	token, status, err := formRequest[tokenReply](ctx, client, cfg.tokenEndpoint, url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"},
		"client_id":  {cfg.clientID}, "device_code": {state.deviceCode},
	})
	if err != nil {
		return managementError(502, "bps_token_request_failed")
	}
	if token.Error == "authorization_pending" || token.Error == "slow_down" {
		if token.Error == "slow_down" {
			state.interval += 5 * time.Second
			state.nextPoll = now.Add(state.interval)
		}
		return managementJSON(200, map[string]string{"status": "pending"})
	}
	delete(p.logins, handle)
	if status != 200 || token.Error != "" {
		return managementError(403, "bps_device_authorization_denied")
	}
	expiry, err := verifyToken(ctx, client, cfg, token, expected, now)
	if err != nil {
		return managementError(403, "bps_credential_verification_failed")
	}
	current, currentProxy, err := p.codexIdentity(index)
	if err != nil || current != expected {
		return managementError(409, "codex_identity_changed")
	}
	cred := credential{Type: provider, BoundIndex: index, Identity: expected, Token: token.Token,
		ClientID: cfg.clientID, Audience: cfg.audience, Issuer: cfg.introspect, Endpoint: cfg.websocket,
		Expires: expiry, ProxyURL: currentProxy, Disabled: true}
	if p.writeCredential(cred) != nil {
		return managementError(503, "bps_credential_save_failed")
	}
	return managementJSON(200, map[string]any{"status": "bound", "expires_at": expiry, "enabled": false})
}
