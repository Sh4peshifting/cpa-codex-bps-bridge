package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

var errBindingMissing = errors.New("BPS credential is not bound")

type accountIdentity struct {
	Account   string `json:"account_id"`
	User      string `json:"user_id"`
	Workspace string `json:"workspace_id"`
}

type credential struct {
	Catalog       *modelSnapshot  `json:"model_catalog,omitempty"`
	Type          string          `json:"type"`
	BoundIndex    string          `json:"codex_auth_index"`
	Identity      accountIdentity `json:"identity"`
	Token         string          `json:"access_token"`
	ClientID      string          `json:"client_id"`
	VerifyMode    string          `json:"verification_mode,omitempty"`
	TokenEndpoint string          `json:"token_endpoint,omitempty"`
	Endpoint      string          `json:"websocket_endpoint"`
	Expires       time.Time       `json:"expires_at"`
	ProxyURL      string          `json:"proxy_url,omitempty"`
	Disabled      bool            `json:"disabled"`
	Priority      json.RawMessage `json:"priority,omitempty"`
	Weight        json.RawMessage `json:"weight,omitempty"`
}

func parseCredential(raw []byte) (credential, bool) {
	var cred credential
	err := json.Unmarshal(raw, &cred)
	return cred, err == nil && cred.Type == provider && cred.BoundIndex != "" &&
		cred.Identity.usable() && cred.Token != "" && !cred.Expires.IsZero()
}

func (id accountIdentity) usable() bool { return id.Account != "" && id.Workspace != "" }

func (cred credential) matchesOAuth(cfg *settings) bool {
	return cred.VerifyMode == codexManagerMode && cred.ClientID == cfg.clientID && cred.TokenEndpoint == cfg.tokenEndpoint
}

func (cred credential) matchesSettings(cfg *settings) bool {
	return cred.matchesOAuth(cfg) && cred.Endpoint == cfg.websocket
}

func credentialFilename(authIndex string) string {
	sum := sha256.Sum256([]byte(authIndex))
	return provider + "-" + hex.EncodeToString(sum[:16]) + ".json"
}

func hostResult[T any](p *Plugin, method string, request any) (T, error) {
	var result T
	var body []byte
	if request != nil {
		var err error
		body, err = json.Marshal(request)
		if err != nil {
			return result, err
		}
	}
	raw, err := p.callHost(method, body)
	if err != nil {
		return result, err
	}
	var env envelope
	if json.Unmarshal(raw, &env) != nil || !env.OK || len(env.Result) == 0 {
		return result, errors.New("CPA host callback failed")
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		return result, err
	}
	return result, nil
}

func (p *Plugin) codexIdentity(index string) (accountIdentity, string, error) {
	req := pluginapi.HostAuthGetRequest{AuthIndex: index}
	runtime, err := hostResult[pluginapi.HostAuthGetRuntimeResponse](p, pluginabi.MethodHostAuthGetRuntime, req)
	if err != nil || runtime.Auth.Provider != "codex" || runtime.Auth.RuntimeOnly ||
		runtime.Auth.Disabled || runtime.Auth.Status == "disabled" || runtime.Auth.Source != "file" {
		return accountIdentity{}, "", errors.New("bound Codex account is missing or disabled")
	}
	physical, err := hostResult[pluginapi.HostAuthGetResponse](p, pluginabi.MethodHostAuthGet, req)
	if err != nil {
		return accountIdentity{}, "", errors.New("bound Codex identity is unavailable")
	}

	file, err := parseCodexFile(physical.JSON)
	if err != nil {
		return accountIdentity{}, "", err
	}
	id := file.identity()
	if !id.usable() || !validProxy(file.ProxyURL) {
		return accountIdentity{}, "", errors.New("Codex account, user, workspace or proxy could not be verified")
	}
	return id, file.ProxyURL, nil
}

type codexFile struct {
	Type        string `json:"type"`
	IDToken     string `json:"id_token"`
	AccessToken string `json:"access_token"`
	AccountID   string `json:"account_id"`
	WorkspaceID string `json:"workspace_id"`
	ProxyURL    string `json:"proxy_url"`
}

func parseCodexFile(raw []byte) (codexFile, error) {
	var file codexFile
	if json.Unmarshal(raw, &file) != nil || file.Type != "codex" {
		return codexFile{}, errors.New("invalid Codex file reference")
	}
	return file, nil
}

func (file codexFile) identity() accountIdentity {
	return codexManagerFileIdentity(file.AccountID, file.WorkspaceID, file.AccessToken, file.IDToken)
}

func validProxy(raw string) bool {
	if raw == "" || raw == "direct" {
		return true
	}
	proxy, err := url.Parse(raw)
	return err == nil && proxy.Hostname() != "" && proxy.Path == "" && proxy.RawQuery == "" &&
		proxy.Fragment == "" && (proxy.Scheme == "http" || proxy.Scheme == "https" || proxy.Scheme == "socks5" || proxy.Scheme == "socks5h")
}

func clearBinding(cred credential) credential {
	return credential{Type: provider, BoundIndex: cred.BoundIndex, Disabled: true, Priority: cred.Priority, Weight: cred.Weight}
}

// The host has no auth-delete callback. Reconcile independent BPS files
// against the complete host listing, before returning a management page.
func (p *Plugin) clearOrphanedBindings(entries []pluginapi.HostAuthFileEntry) {
	if !p.bindingMu.TryLock() {
		return
	}
	defer p.bindingMu.Unlock()
	codex := make(map[string]struct{})
	for _, entry := range entries {
		if entry.Provider == "codex" && entry.Source == "file" && !entry.RuntimeOnly && entry.AuthIndex != "" {
			codex[credentialFilename(entry.AuthIndex)] = struct{}{}
		}
	}
	for _, entry := range entries {
		if entry.Provider != provider || entry.Source != "file" || entry.RuntimeOnly || entry.AuthIndex == "" {
			continue
		}
		if _, present := codex[entry.Name]; present {
			continue
		}
		doc, err := hostResult[pluginapi.HostAuthGetResponse](p, pluginabi.MethodHostAuthGet,
			pluginapi.HostAuthGetRequest{AuthIndex: entry.AuthIndex})
		if err != nil {
			continue
		}
		if cred, valid := parseCredential(doc.JSON); valid && credentialFilename(cred.BoundIndex) == entry.Name {
			_ = p.writeCredential(clearBinding(cred))
		}
	}
}

func (p *Plugin) writeCredential(cred credential) error {
	payload, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	_, err = hostResult[pluginapi.HostAuthSaveResponse](p, pluginabi.MethodHostAuthSave, pluginapi.HostAuthSaveRequest{
		Name: credentialFilename(cred.BoundIndex), JSON: payload,
	})
	return err
}

func (p *Plugin) credentialFor(index string) (credential, error) {
	cred, err := p.storedCredential(index)
	if err == nil && cred.Token == "" {
		return credential{}, errBindingMissing
	}
	return cred, err
}

func (p *Plugin) storedCredential(index string) (credential, error) {
	entries, err := p.authFiles()
	if err != nil {
		return credential{}, err
	}
	name := credentialFilename(index)
	for _, entry := range entries {
		if entry.Provider != provider || entry.Name != name || entry.Source != "file" || entry.RuntimeOnly {
			continue
		}
		return p.readCredential(entry.AuthIndex, index)
	}
	return credential{}, errBindingMissing
}

func (p *Plugin) credentialByIndex(index, bound string) (credential, error) {
	cred, err := p.readCredential(index, bound)
	if err == nil && cred.Token == "" {
		return credential{}, errBindingMissing
	}
	return cred, err
}

func (p *Plugin) readCredential(index, bound string) (credential, error) {
	doc, err := hostResult[pluginapi.HostAuthGetResponse](p, pluginabi.MethodHostAuthGet,
		pluginapi.HostAuthGetRequest{AuthIndex: index})
	if err != nil {
		return credential{}, err
	}
	cred, valid := parseCredential(doc.JSON)
	if cred.Type == provider && cred.BoundIndex == bound && cred.Disabled && cred.Token == "" && !cred.Identity.usable() {
		return cred, nil
	}
	if !valid || cred.BoundIndex != bound {
		return credential{}, errors.New("invalid BPS binding")
	}
	return cred, nil
}
