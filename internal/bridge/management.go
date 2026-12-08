package bridge

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type account struct {
	Name      string        `json:"name"`
	Status    string        `json:"status"`
	AuthIndex string        `json:"auth_index,omitempty"`
	BPS       *accountBPS   `json:"bps,omitempty"`
	Email     string        `json:"email,omitempty"`
	Size      int64         `json:"size"`
	Modified  time.Time     `json:"modified_at,omitzero"`
	Requests  requestCounts `json:"requests"`
}

type accountBPS struct {
	State    string         `json:"state"`
	Expires  *time.Time     `json:"expires_at,omitempty"`
	Priority *int64         `json:"priority,omitempty"`
	Weight   *int64         `json:"weight,omitempty"`
	Requests *requestCounts `json:"requests,omitempty"`
}

type accountPage struct {
	Accounts     []account `json:"accounts"`
	Page         int       `json:"page"`
	PageSize     int       `json:"page_size"`
	Total        int       `json:"total"`
	Pages        int       `json:"pages"`
	Configured   bool      `json:"bps_configured"`
	OAuthReady   bool      `json:"bps_oauth_ready"`
	DeviceReady  bool      `json:"bps_device_ready"`
	BrowserReady bool      `json:"bps_browser_ready"`
}

type pageQuery struct {
	page     int
	pageSize int
	search   string
	status   string
}

func (p *Plugin) manage(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	if req.Method == http.MethodPost {
		switch req.Path {
		case management + "/setup/key":
			return generateSetupKey()
		case management + "/models":
			return p.refreshModels(req.Body)
		case management + "/accounts/routing":
			return p.updateRouting(req.Body)
		}
	}
	if req.Method == http.MethodPost && strings.HasPrefix(req.Path, management+"/bps/") {
		return p.binding(req)
	}
	if req.Method != http.MethodGet {
		return managementError(http.StatusMethodNotAllowed, "method_not_allowed")
	}
	if asset, ok := strings.CutPrefix(req.Path, resource+"/"); ok {
		return serveResource(asset)
	}
	switch req.Path {
	case management + "/models":
		if index := req.Query.Get("auth_index"); index != "" {
			return p.cachedModels(index)
		}
		return p.catalogPage(req.Query)
	case management + "/accounts/detail":
		return p.accountDetails(req.Query.Get("auth_index"))
	case management + "/setup":
		return p.setup()
	case management + "/status":
		cfg := p.settings.Load()
		status := "bps_disabled"
		if cfg.enabled {
			status = "bps_enabled"
		}
		return managementJSON(http.StatusOK, map[string]any{
			"version": p.version, "tested_host": testedHost,
			"bps_available": cfg.enabled, "bps_status": status,
			"bps_configured": cfg.configured(), "bps_oauth_ready": cfg.oauthReady(), "page_size": cfg.pageSize,
		})
	case management + "/accounts":
		cfg := p.settings.Load()
		query, err := parsePageQuery(req.Query, cfg.pageSize)
		if err != nil {
			return managementError(http.StatusBadRequest, err.Error())
		}
		entries, err := p.authFiles()
		if err != nil {
			return managementError(http.StatusServiceUnavailable, "host_auth_list_unavailable")
		}
		page := paginate(entries, query)
		page.Configured = cfg.configured()
		page.OAuthReady = cfg.oauthReady()
		page.DeviceReady, page.BrowserReady = cfg.deviceReady(), cfg.browserReady()
		if page.OAuthReady {
			p.clearOrphanedBindings(entries)
			p.populateBPS(cfg, entries, &page)
		} else {
			for i := range page.Accounts {
				page.Accounts[i].AuthIndex = ""
			}
		}
		return managementJSON(http.StatusOK, page)
	default:
		return managementError(http.StatusNotFound, "not_found")
	}
}

func (p *Plugin) authFiles() ([]pluginapi.HostAuthFileEntry, error) {
	raw, err := p.callHost(pluginabi.MethodHostAuthList, nil)
	if err != nil {
		return nil, err
	}
	var response envelope
	if json.Unmarshal(raw, &response) != nil || !response.OK {
		return nil, errors.New("host auth list callback failed")
	}
	var result struct {
		Files []pluginapi.HostAuthFileEntry `json:"files"`
	}
	if err := json.Unmarshal(response.Result, &result); err != nil {
		return nil, err
	}
	return result.Files, nil
}

func parsePageQuery(values url.Values, defaultSize int) (pageQuery, error) {
	q := pageQuery{page: 1, pageSize: defaultSize}
	for key, items := range values {
		if len(items) != 1 {
			return q, errors.New("invalid_query")
		}
		value := items[0]
		switch key {
		case "page":
			page, err := strconv.Atoi(value)
			if err != nil || page < 1 {
				return q, errors.New("invalid_page")
			}
			q.page = page
		case "page_size":
			size, err := strconv.Atoi(value)
			if err != nil || size < 1 || size > maxPerPage {
				return q, errors.New("invalid_page_size")
			}
			q.pageSize = size
		case "q":
			if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 200 {
				return q, errors.New("invalid_search")
			}
			q.search = strings.ToLower(strings.TrimSpace(value))
		case "status":
			switch value {
			case "", "active", "disabled", "unavailable", "unknown":
				q.status = value
			default:
				return q, errors.New("invalid_status")
			}
		default:
			return q, errors.New("invalid_query")
		}
	}
	return q, nil
}

func paginate(entries []pluginapi.HostAuthFileEntry, q pageQuery) accountPage {
	type row struct {
		account
		id       string
		sortName string
	}
	var rows []row
	for _, entry := range entries {
		if !isCodexFile(entry) {
			continue
		}
		status := fileStatus(entry)
		sortName := strings.ToLower(entry.Name)
		if (q.status != "" && status != q.status) || !strings.Contains(sortName, q.search) {
			continue
		}
		rows = append(rows, row{account{Name: entry.Name, Status: status, AuthIndex: entry.AuthIndex, Email: entry.Email, Size: entry.Size, Modified: entry.ModTime, Requests: requestHistory(entry)}, entry.ID, sortName})
	}
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(cmp.Compare(a.sortName, b.sortName), cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.id, b.id), cmp.Compare(a.Status, b.Status))
	})
	total := len(rows)
	pages := 1
	if total > 0 {
		pages = (total-1)/q.pageSize + 1
	}
	page := min(q.page, pages)
	start := (page - 1) * q.pageSize
	end := min(start+q.pageSize, total)
	accounts := make([]account, 0, end-start)
	for _, row := range rows[start:end] {
		accounts = append(accounts, row.account)
	}
	return accountPage{Accounts: accounts, Page: page, PageSize: q.pageSize, Total: total, Pages: pages}
}

func (p *Plugin) populateBPS(cfg *settings, entries []pluginapi.HostAuthFileEntry, page *accountPage) {
	files := bpsFileIndex(entries)
	for i := range page.Accounts {
		account := &page.Accounts[i]
		info := &accountBPS{State: "unbound"}
		account.BPS = info
		entry, found := files[credentialFilename(account.AuthIndex)]
		if !found {
			continue
		}
		cred, err := p.credentialByIndex(entry.AuthIndex, account.AuthIndex)
		if err != nil {
			if !errors.Is(err, errBindingMissing) {
				info.State = "unavailable"
			}
			continue
		}
		info.Expires = &cred.Expires
		info.Priority, info.Weight = routingValue(cred.Priority), routingValue(cred.Weight)
		requests := requestHistory(entry)
		info.Requests = &requests
		switch {
		case !cred.Expires.After(time.Now()) || !cred.matchesOAuth(cfg):
			info.State = "expired"
		case cred.Endpoint != "" && cfg.websocket != "" && cred.Endpoint != cfg.websocket:
			info.State = "upstream_changed"
		case cred.Disabled:
			info.State = "disabled"
		default:
			info.State = "enabled"
		}
	}
}

func fileStatus(entry pluginapi.HostAuthFileEntry) string {
	switch {
	case entry.Disabled || entry.Status == "disabled":
		return "disabled"
	case entry.Unavailable || entry.Status == "error" || entry.Status == "expired":
		return "unavailable"
	case entry.Status == "active":
		return "active"
	default:
		return "unknown"
	}
}

func managementError(status int, code string) pluginapi.ManagementResponse {
	return managementJSON(status, map[string]string{"error": code})
}

func managementJSON(status int, value any) pluginapi.ManagementResponse {
	body, err := json.Marshal(value)
	if err != nil {
		return pluginapi.ManagementResponse{StatusCode: http.StatusInternalServerError}
	}
	return pluginapi.ManagementResponse{
		StatusCode: status,
		Headers: http.Header{
			"Content-Type":           {"application/json; charset=utf-8"},
			"Cache-Control":          {"no-store"},
			"X-Content-Type-Options": {"nosniff"},
		},
		Body: body,
	}
}
