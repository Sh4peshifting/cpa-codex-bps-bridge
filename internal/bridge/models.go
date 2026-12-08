package bridge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	nativeModelsURL     = "https://chatgpt.com/backend-api/codex/models"
	nativeClientVersion = "0.164.0"
	maxModelsBody       = 2 << 20
)

type discoveredModel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Efforts []string `json:"efforts,omitempty"`
}

type modelSnapshot struct {
	FetchedAt time.Time         `json:"fetched_at"`
	Models    []discoveredModel `json:"models"`
}

func (cred credential) availableModels(cfg *settings) []discoveredModel {
	if cred.Catalog != nil {
		return cred.Catalog.Models
	}
	models := make([]discoveredModel, 0, len(cfg.models))
	for _, id := range cfg.models {
		models = append(models, discoveredModel{ID: id})
	}
	return models
}

func (p *Plugin) cachedModels(index string) pluginapi.ManagementResponse {
	cred, err := p.credentialFor(index)
	if err != nil {
		return managementError(http.StatusNotFound, "bps_binding_missing")
	}
	return managementJSON(http.StatusOK, map[string]any{"catalog": cred.Catalog})
}

func (p *Plugin) refreshModels(raw []byte) pluginapi.ManagementResponse {
	var input bindingRequest
	if len(raw) > 1024 || json.Unmarshal(raw, &input) != nil || input.AuthIndex == "" || len(input.AuthIndex) > 128 {
		return managementError(400, "invalid_binding_request")
	}
	if !p.catalogFetch.TryLock() {
		return managementError(http.StatusTooManyRequests, "bps_catalog_syncing")
	}
	defer p.catalogFetch.Unlock()
	catalog, status, err := p.syncModelCatalog(context.Background(), input.AuthIndex)
	if err != nil {
		return managementError(status, err.Error())
	}
	return managementJSON(http.StatusOK, map[string]any{"catalog": catalog})
}

func (p *Plugin) syncModelCatalog(ctx context.Context, index string) (*modelSnapshot, int, error) {
	cfg := p.settings.Load()
	cred, err := p.credentialFor(index)
	if err != nil || !cred.matchesOAuth(cfg) || !cred.Expires.After(time.Now()) {
		return nil, 409, errors.New("bps_reauthorization_required")
	}
	id, _, err := p.codexIdentity(index)
	if err != nil || id != cred.Identity {
		return nil, 409, errors.New("codex_identity_changed")
	}
	doc, err := hostResult[pluginapi.HostAuthGetResponse](p, pluginabi.MethodHostAuthGet, pluginapi.HostAuthGetRequest{AuthIndex: index})
	file, parseErr := parseCodexFile(doc.JSON)
	if err != nil || parseErr != nil || file.AccessToken == "" || file.identity() != id {
		return nil, 409, errors.New("codex_identity_unavailable")
	}

	client, err := upstreamClient(cfg.proxyForAccount(file.ProxyURL), cfg.caFile)
	if err != nil {
		return nil, 409, errors.New("bps_transport_configuration_invalid")
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	catalog, status, err := discoverModels(ctx, client, file.AccessToken, id.Account, p.version)
	if err != nil {
		switch status {
		case 401, 403, 429:
			return nil, status, errors.New("bps_native_models_denied")
		default:
			return nil, 502, errors.New("bps_native_models_unavailable")
		}
	}

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for !p.bindingMu.TryLock() {
		select {
		case <-ctx.Done():
			return nil, 503, errors.New("bps_native_models_unavailable")
		case <-ticker.C:
		}
	}
	defer p.bindingMu.Unlock()
	if ctx.Err() != nil {
		return nil, 503, errors.New("bps_native_models_unavailable")
	}
	active := p.settings.Load()
	current, err := p.credentialFor(index)
	currentID, _, identityErr := p.codexIdentity(index)
	if err != nil || identityErr != nil || currentID != id || current.Identity != id ||
		current.Token != cred.Token || !current.matchesOAuth(active) || !cfg.sameOAuth(active) {
		return nil, 409, errors.New("codex_identity_changed")
	}
	if current.Catalog != nil && !catalog.FetchedAt.After(current.Catalog.FetchedAt) {
		return current.Catalog, 200, nil
	}
	current.Catalog = catalog
	if p.writeCredential(current) != nil {
		return nil, 503, errors.New("bps_credential_save_failed")
	}
	return catalog, 200, nil
}

type catalogBinding struct {
	index   string
	expires time.Time
	catalog *modelSnapshot
}

func (p *Plugin) catalogBindings() ([]catalogBinding, error) {
	entries, err := p.authFiles()
	if err != nil {
		return nil, err
	}
	files := bpsFileIndex(entries)
	cfg := p.settings.Load()
	now := time.Now()
	var bindings []catalogBinding
	for _, entry := range entries {
		if !isCodexFile(entry) || entry.AuthIndex == "" || entry.Disabled || entry.Status == "disabled" {
			continue
		}
		bps, ok := files[credentialFilename(entry.AuthIndex)]
		if !ok {
			continue
		}
		cred, err := p.credentialByIndex(bps.AuthIndex, entry.AuthIndex)
		if err == nil && cred.matchesOAuth(cfg) && cred.Expires.After(now) {
			bindings = append(bindings, catalogBinding{index: entry.AuthIndex, expires: cred.Expires, catalog: cred.Catalog})
		}
	}
	return bindings, nil
}

type catalogCandidate struct {
	discoveredModel
	Accounts int `json:"accounts"`
}

func (p *Plugin) catalogPage(query url.Values) pluginapi.ManagementResponse {
	request, err := parsePageQuery(query, 100)
	if err != nil || request.status != "" {
		return managementError(http.StatusBadRequest, "bps_invalid_catalog_query")
	}
	bindings, err := p.catalogBindings()
	if err != nil {
		return managementError(503, "host_auth_list_unavailable")
	}

	candidates := make(map[string]catalogCandidate)
	var updated time.Time
	synced := 0
	for _, binding := range bindings {
		if binding.catalog == nil {
			continue
		}
		synced++
		if binding.catalog.FetchedAt.After(updated) {
			updated = binding.catalog.FetchedAt
		}
		for _, model := range binding.catalog.Models {
			if !modelName.MatchString(model.ID) {
				continue
			}
			key := model.ID
			row := candidates[key]
			row.ID, row.Name = model.ID, firstIdentity(row.Name, model.Name)
			row.Accounts++
			for _, effort := range model.Efforts {
				if !slices.Contains(row.Efforts, effort) {
					row.Efforts = append(row.Efforts, effort)
				}
			}
			candidates[key] = row
		}
	}
	items := make([]catalogCandidate, 0, len(candidates))
	for _, item := range candidates {
		if request.search != "" && !strings.Contains(strings.ToLower(item.ID+" "+item.Name), request.search) {
			continue
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b catalogCandidate) int { return cmp.Compare(a.ID, b.ID) })
	total := len(items)
	pages := max(1, (total+request.pageSize-1)/request.pageSize)
	page := min(request.page, pages)
	start := (page - 1) * request.pageSize
	return managementJSON(http.StatusOK, map[string]any{
		"models": items[start:min(start+request.pageSize, total)], "total": total, "page": page, "pages": pages,
		"synced_accounts": synced, "accounts": len(bindings), "updated_at": updated,
	})
}

func discoverModels(ctx context.Context, client *http.Client, accessToken, account, version string) (*modelSnapshot, int, error) {
	started := time.Now().UTC()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, nativeModelsURL+"?client_version="+nativeClientVersion, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("ChatGPT-Account-ID", account)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "CPA-Codex-BPS-Bridge/"+version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, errors.New("native Codex model catalog refused")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxModelsBody+1))
	if err != nil || len(body) > maxModelsBody {
		return nil, resp.StatusCode, errors.New("native Codex model catalog could not be read")
	}
	models, err := decodeModels(body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return &modelSnapshot{FetchedAt: started, Models: models}, resp.StatusCode, nil
}

func decodeModels(body []byte) ([]discoveredModel, error) {
	var payload struct {
		Models []json.RawMessage `json:"models"`
		Data   []json.RawMessage `json:"data"`
	}
	var entries []json.RawMessage
	if json.Unmarshal(body, &payload) == nil {
		entries = payload.Models
		if entries == nil {
			entries = payload.Data
		}
	} else if json.Unmarshal(body, &entries) != nil {
		return nil, errors.New("invalid native Codex model catalog")
	}
	if entries == nil {
		return nil, errors.New("missing native Codex model catalog")
	}
	models := make([]discoveredModel, 0, min(500, len(entries)))
	seen := make(map[string]bool)
	for _, item := range entries {
		var slug string
		var info struct {
			Slug        string `json:"slug"`
			ID          string `json:"id"`
			Model       string `json:"model"`
			DisplayName string `json:"display_name"`
			Efforts     []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		}
		if json.Unmarshal(item, &slug) != nil {
			if json.Unmarshal(item, &info) != nil {
				continue
			}
			slug = firstIdentity(info.Slug, info.ID, info.Model)
		}
		if normalized := strings.ToLower(slug); !modelName.MatchString(slug) || seen[normalized] {
			continue
		} else {
			seen[normalized] = true
		}
		model := discoveredModel{ID: slug, Name: strings.TrimSpace(info.DisplayName)}
		if len(model.Name) > 200 {
			model.Name = ""
		}
		for _, level := range info.Efforts {
			if validEffort(level.Effort) && !slices.Contains(model.Efforts, level.Effort) {
				model.Efforts = append(model.Efforts, level.Effort)
			}
		}
		models = append(models, model)
		if len(models) == 500 {
			break
		}
	}
	if len(entries) > 0 && len(models) == 0 {
		return nil, errors.New("native Codex catalog has no usable model identifiers")
	}
	return models, nil
}
