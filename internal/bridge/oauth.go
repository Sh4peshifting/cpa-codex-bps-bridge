package bridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type loginState struct {
	cfg        *settings
	index      string
	deviceCode string
	userCode   string
	identity   accountIdentity
	expires    time.Time
	nextPoll   time.Time
	interval   time.Duration
	verifier   string
}

type deviceReply struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
	oauthFailure
}

type tokenReply struct {
	Token     string `json:"access_token"`
	Type      string `json:"token_type"`
	ExpiresIn int    `json:"expires_in"`
	oauthFailure
	polling bool
}

type oauthFailure struct {
	ErrorCode string          `json:"error_code"`
	Code      string          `json:"code"`
	Error     json.RawMessage `json:"error"`
}

// The device service uses several envelopes for machine-readable errors.
// Callers compare codes with known constants and never forward the raw value.
func (failure oauthFailure) protocolCode() string {
	if failure.ErrorCode != "" {
		return failure.ErrorCode
	}
	var detail struct {
		ErrorCode string `json:"error_code"`
		Code      string `json:"code"`
	}
	if json.Unmarshal(failure.Error, &detail) == nil {
		if detail.ErrorCode != "" {
			return detail.ErrorCode
		}
		if detail.Code != "" {
			return detail.Code
		}
	}
	if failure.Code != "" {
		return failure.Code
	}
	var value string
	_ = json.Unmarshal(failure.Error, &value)
	return value
}

type introspectionReply struct {
	Active   bool            `json:"active"`
	ClientID string          `json:"client_id"`
	Audience json.RawMessage `json:"aud"`
	Issuer   string          `json:"iss"`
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
	return oauthRequest[T](ctx, client, endpoint, "application/x-www-form-urlencoded", strings.NewReader(data.Encode()))
}

func jsonRequest[T any](ctx context.Context, client *http.Client, endpoint string, data map[string]string) (T, int, error) {
	body, _ := json.Marshal(data)
	return oauthRequest[T](ctx, client, endpoint, "application/json", bytes.NewReader(body))
}

func oauthRequest[T any](ctx context.Context, client *http.Client, endpoint, mediaType string, body io.Reader) (T, int, error) {
	var result T
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return result, 0, err
	}
	req.Header.Set("Content-Type", mediaType)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return result, 0, err
	}
	defer resp.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 256<<10))
	if err := decoder.Decode(&result); err != nil {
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
	if !strings.EqualFold(token.Type, "Bearer") || token.Token == "" || len(token.Token) > 32<<10 ||
		strings.ContainsAny(token.Token, " \t\r\n") {
		return time.Time{}, errTokenProof
	}
	if cfg.verifyMode == codexManagerMode {
		return verifyCodexManagerToken(token, cfg.clientID, expected, now)
	}
	if token.ExpiresIn < 0 || token.ExpiresIn > 365*24*60*60 {
		return time.Time{}, errTokenProof
	}
	var expiry time.Time
	if cfg.verifyMode == "jwt" {
		var err error
		expiry, err = verifySignedToken(ctx, client, cfg, token.Token, expected, now)
		if err != nil {
			return time.Time{}, err
		}
	} else {
		proof, status, err := formRequest[introspectionReply](ctx, client, cfg.introspect,
			url.Values{"token": {token.Token}, "client_id": {cfg.clientID}})
		if err != nil || status != 200 {
			return time.Time{}, errTokenVerifier
		}
		if !proof.Active || proof.ClientID != cfg.clientID || !audienceMatches(proof.Audience, cfg.audience) ||
			(cfg.issuer != "" && proof.Issuer != cfg.issuer) || proof.Subject == "" {
			return time.Time{}, errTokenProof
		}
		if !proof.accountIdentity.complete() || proof.accountIdentity != expected {
			return time.Time{}, errTokenMismatch
		}
		expiry = time.Unix(proof.Expires, 0)
	}
	if cap := now.Add(time.Duration(token.ExpiresIn) * time.Second); token.ExpiresIn > 0 && cap.Before(expiry) {
		expiry = cap
	}
	if !expiry.After(now) {
		return time.Time{}, errTokenExpired
	}
	return expiry, nil
}

type bindingRequest struct {
	AuthIndex string `json:"auth_index"`
	Login     string `json:"login"`
	Enabled   *bool  `json:"enabled"`
	Code      string `json:"code"`
}

func (p *Plugin) binding(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	var input bindingRequest
	if len(req.Body) > 8192 || json.Unmarshal(req.Body, &input) != nil || len(input.AuthIndex) > 128 || len(input.Login) > 128 {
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
	case management + "/bps/browser/start":
		return p.startBrowserLogin(cfg, input.AuthIndex)
	case management + "/bps/browser/finish":
		return p.finishBrowserLogin(cfg, input)
	case management + "/bps/unbind":
		for handle, state := range p.logins {
			if state.index == input.AuthIndex {
				delete(p.logins, handle)
			}
		}
		cred, err := p.credentialFor(input.AuthIndex)
		if err != nil {
			return managementError(404, "bps_binding_missing")
		}
		if p.writeCredential(clearBinding(cred)) != nil {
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
			if !cfg.configured() {
				return managementError(409, "bps_forwarding_not_configured")
			}
			id, proxy, err := p.codexIdentity(input.AuthIndex, cfg.verifyMode)
			if err != nil || id != cred.Identity || !cred.matchesOAuth(cfg) || !cred.Expires.After(time.Now()) {
				return managementError(409, "bps_reauthorization_required")
			}
			if cred.Endpoint != "" && cred.Endpoint != cfg.websocket {
				return managementError(409, "bps_upstream_changed")
			}
			// The first explicit enable seals a previously unset forwarding target.
			cred.Endpoint = cfg.websocket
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
	if !cfg.deviceReady() {
		return managementError(409, "bps_oauth_not_configured")
	}
	identity, proxy, err := p.codexIdentity(index, cfg.verifyMode)
	if err != nil {
		return managementError(409, "codex_identity_unavailable")
	}
	if !p.canStartLogin() {
		return managementError(429, "too_many_pending_authorizations")
	}
	client, err := upstreamClient(cfg.proxyForAccount(proxy), cfg.caFile)
	if err != nil {
		return managementError(409, "bps_transport_configuration_invalid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defer client.CloseIdleConnections()
	resp, status, err := cfg.requestDeviceCode(ctx, client)
	if status == http.StatusTooManyRequests {
		return managementError(429, "bps_device_rate_limited")
	}
	code := resp.protocolCode()
	if code == "deviceauth_disabled" {
		return managementError(403, "bps_device_authorization_disabled")
	}
	if err != nil || status != 200 || code != "" || resp.DeviceCode == "" || resp.UserCode == "" ||
		!cfg.approvedVerificationURL(resp.VerificationURI) || resp.ExpiresIn < 1 || resp.ExpiresIn > 1800 ||
		resp.Interval < 0 || resp.Interval > 300 || len(resp.UserCode) > 128 || len(resp.DeviceCode) > 4096 {
		return managementError(502, "bps_device_authorization_failed")
	}
	handle := rand.Text()
	interval := time.Duration(max(resp.Interval, 5)) * time.Second
	now := time.Now()
	p.logins[handle] = &loginState{cfg: cfg, index: index, deviceCode: resp.DeviceCode, userCode: resp.UserCode,
		identity: identity, expires: now.Add(time.Duration(resp.ExpiresIn) * time.Second),
		interval: interval, nextPoll: now.Add(interval)}
	return managementJSON(200, map[string]any{"login": handle, "user_code": resp.UserCode,
		"verification_uri": resp.VerificationURI, "expires_in": resp.ExpiresIn, "interval": int(interval / time.Second)})
}

func (p *Plugin) canStartLogin() bool {
	now := time.Now()
	for handle, state := range p.logins {
		if !state.expires.After(now) {
			delete(p.logins, handle)
		}
	}
	return len(p.logins) < 128
}

func safeVerificationURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 2048 && u.Scheme == "https" && u.Hostname() != "" &&
		u.User == nil && u.Opaque == "" && u.Fragment == ""
}

func (cfg *settings) approvedVerificationURL(raw string) bool {
	if !safeVerificationURL(raw) {
		return false
	}
	if cfg.verifyURL != "" {
		return raw == cfg.verifyURL
	}
	browser, _ := url.Parse(raw)
	issuer, _ := url.Parse(cfg.deviceEndpoint)
	return strings.EqualFold(browser.Host, issuer.Host)
}

func (cfg *settings) requestDeviceCode(ctx context.Context, client *http.Client) (deviceReply, int, error) {
	if cfg.deviceFlow == "rfc8628" {
		return formRequest[deviceReply](ctx, client, cfg.deviceEndpoint, url.Values{"client_id": {cfg.clientID}})
	}
	prompt, status, err := jsonRequest[struct {
		ID       string          `json:"device_auth_id"`
		Code     string          `json:"user_code"`
		AltCode  string          `json:"usercode"`
		Interval json.RawMessage `json:"interval"`
		oauthFailure
	}](ctx, client, cfg.deviceEndpoint, map[string]string{"client_id": cfg.clientID})
	if prompt.Code == "" {
		prompt.Code = prompt.AltCode
	}
	interval := 5
	if len(prompt.Interval) != 0 && string(prompt.Interval) != "null" {
		seconds, parseErr := strconv.Atoi(strings.Trim(string(prompt.Interval), `"`))
		if parseErr != nil || seconds < 1 || seconds > 300 {
			return deviceReply{}, status, errors.New("invalid device polling interval")
		}
		interval = seconds
	}
	return deviceReply{DeviceCode: prompt.ID, UserCode: prompt.Code, VerificationURI: cfg.verifyURL,
		ExpiresIn: 900, Interval: interval, oauthFailure: prompt.oauthFailure}, status, err
}

func (p *Plugin) pollDeviceLogin(cfg *settings, index, handle string) pluginapi.ManagementResponse {
	state := p.logins[handle]
	if state == nil || state.verifier != "" || state.index != index || !state.cfg.sameOAuth(cfg) || !state.expires.After(time.Now()) {
		return managementError(404, "bps_device_session_expired")
	}
	now := time.Now()
	if now.Before(state.nextPoll) {
		return pollPending(state, now)
	}
	state.nextPoll = now.Add(state.interval)
	expected, proxy, err := p.codexIdentity(index, cfg.verifyMode)
	if err != nil || expected != state.identity {
		delete(p.logins, handle)
		return managementError(409, "codex_identity_changed")
	}
	client, err := upstreamClient(cfg.proxyForAccount(proxy), cfg.caFile)
	if err != nil {
		return managementError(409, "bps_transport_configuration_invalid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defer client.CloseIdleConnections()
	token, status, err := cfg.exchangeDeviceCode(ctx, client, state)
	code := token.protocolCode()
	if token.polling && (status == http.StatusTooManyRequests || code == "slow_down") {
		state.interval = min(state.interval+5*time.Second, 300*time.Second)
		now = time.Now()
		state.nextPoll = now.Add(state.interval)
		return pollPending(state, now)
	}
	if token.polling && (code == "authorization_pending" || code == "deviceauth_authorization_pending") {
		now = time.Now()
		state.nextPoll = now.Add(state.interval)
		return pollPending(state, now)
	}
	delete(p.logins, handle)
	if err != nil || status >= 500 || status == http.StatusTooManyRequests {
		return managementError(502, "bps_token_request_failed")
	}
	if status != 200 || code != "" {
		if code == "expired_token" {
			return managementError(403, "bps_device_session_expired")
		}
		if code == "deviceauth_disabled" {
			return managementError(403, "bps_device_authorization_disabled")
		}
		return managementError(403, "bps_device_authorization_denied")
	}
	return p.saveAuthorization(ctx, client, cfg, state, token)
}

func (p *Plugin) saveAuthorization(ctx context.Context, client *http.Client, cfg *settings, state *loginState, token tokenReply) pluginapi.ManagementResponse {
	expected, index := state.identity, state.index
	expiry, err := verifyToken(ctx, client, cfg, token, expected, time.Now())
	if err != nil {
		if errors.Is(err, errTokenVerifier) {
			return managementError(502, err.Error())
		}
		return managementError(403, err.Error())
	}
	current, currentProxy, err := p.codexIdentity(index, cfg.verifyMode)
	if err != nil || current != expected {
		return managementError(409, "codex_identity_changed")
	}
	if !expiry.After(time.Now()) {
		return managementError(403, errTokenExpired.Error())
	}
	active := p.settings.Load()
	if !cfg.sameOAuth(active) || state.verifier != "" && !cfg.sameBrowser(active) {
		return managementError(409, "bps_authorization_configuration_changed")
	}
	cred := credential{Type: provider, BoundIndex: index, Identity: expected, Token: token.Token,
		ClientID: cfg.clientID, Audience: cfg.audience, Introspection: cfg.introspect, Issuer: cfg.issuer,
		JWKS: cfg.jwks, VerifyMode: cfg.verifyMode, WorkspaceClaim: cfg.workspaceClaim, Endpoint: state.cfg.websocket,
		Expires: expiry, ProxyURL: currentProxy, Disabled: true}
	if cfg.verifyMode == codexManagerMode || state.verifier != "" {
		cred.TokenEndpoint = cfg.tokenEndpoint
	}
	if p.writeCredential(cred) != nil {
		return managementError(503, "bps_credential_save_failed")
	}
	return managementJSON(200, map[string]any{"status": "bound", "expires_at": expiry, "enabled": false})
}

func pollPending(state *loginState, now time.Time) pluginapi.ManagementResponse {
	remaining := state.nextPoll.Sub(now)
	return managementJSON(200, map[string]any{"status": "pending", "interval": max(1, int((remaining+time.Second-1)/time.Second))})
}

func (cfg *settings) exchangeDeviceCode(ctx context.Context, client *http.Client, state *loginState) (tokenReply, int, error) {
	if cfg.deviceFlow == "rfc8628" {
		token, status, err := formRequest[tokenReply](ctx, client, cfg.tokenEndpoint, url.Values{
			"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"},
			"client_id":  {cfg.clientID}, "device_code": {state.deviceCode},
		})
		token.polling = true
		return token, status, err
	}
	grant, status, err := jsonRequest[struct {
		Code      string `json:"authorization_code"`
		Verifier  string `json:"code_verifier"`
		Challenge string `json:"code_challenge"`
		oauthFailure
	}](ctx, client, cfg.devicePoll, map[string]string{
		"client_id": cfg.clientID, "device_auth_id": state.deviceCode, "user_code": state.userCode,
	})
	if status != http.StatusOK || err != nil || grant.protocolCode() != "" {
		return tokenReply{oauthFailure: grant.oauthFailure, polling: true}, status, err
	}
	if grant.Code == "" || len(grant.Code) > 4096 || !validPKCE(grant.Verifier, grant.Challenge) {
		return tokenReply{oauthFailure: oauthFailure{Code: "invalid_grant"}}, http.StatusForbidden, nil
	}
	return formRequest[tokenReply](ctx, client, cfg.tokenEndpoint, url.Values{
		"grant_type": {"authorization_code"}, "code": {grant.Code}, "client_id": {cfg.clientID},
		"code_verifier": {grant.Verifier}, "redirect_uri": {cfg.redirectURL},
	})
}

func validPKCE(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, ch := range verifier {
		if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~", ch) {
			return false
		}
	}
	hash := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(hash[:]) == challenge
}
