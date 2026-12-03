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
	"unicode/utf8"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type account struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type accountPage struct {
	Accounts []account `json:"accounts"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
	Total    int       `json:"total"`
	Pages    int       `json:"pages"`
}

type pageQuery struct {
	page     int
	pageSize int
	search   string
	status   string
}

func (p *Plugin) manage(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	if req.Method != http.MethodGet {
		return managementError(http.StatusMethodNotAllowed, "method_not_allowed")
	}
	if asset, ok := strings.CutPrefix(req.Path, resource+"/"); ok {
		return serveResource(asset)
	}
	switch req.Path {
	case management + "/status":
		return managementJSON(http.StatusOK, map[string]any{
			"version": p.version, "tested_host": testedHost,
			"bps_available": false, "bps_status": "post_selection_executor_unavailable",
			"page_size": p.settings.Load().pageSize,
		})
	case management + "/accounts":
		query, err := parsePageQuery(req.Query, p.settings.Load().pageSize)
		if err != nil {
			return managementError(http.StatusBadRequest, err.Error())
		}
		entries, err := p.authFiles()
		if err != nil {
			return managementError(http.StatusServiceUnavailable, "host_auth_list_unavailable")
		}
		return managementJSON(http.StatusOK, paginate(entries, query))
	default:
		return managementError(http.StatusNotFound, "not_found")
	}
}

func (p *Plugin) authFiles() ([]pluginapi.HostAuthFileEntry, error) {
	raw, err := p.callHost(pluginabi.MethodHostAuthList)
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
		if entry.RuntimeOnly || entry.Source != "file" || !strings.EqualFold(entry.Provider, "codex") {
			continue
		}
		status := fileStatus(entry)
		sortName := strings.ToLower(entry.Name)
		if (q.status != "" && status != q.status) || !strings.Contains(sortName, q.search) {
			continue
		}
		rows = append(rows, row{account{Name: entry.Name, Status: status}, entry.ID, sortName})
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
