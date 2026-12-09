package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	maxRoutingWeight = 1_000_000
	maxSafeInteger   = 1<<53 - 1
)

type requestCounts struct {
	Success int64                              `json:"success"`
	Failed  int64                              `json:"failed"`
	Recent  []pluginapi.HostRecentRequestEntry `json:"recent_requests,omitempty"`
}

func requestHistory(entry pluginapi.HostAuthFileEntry) requestCounts {
	return requestCounts{Success: entry.Success, Failed: entry.Failed, Recent: entry.RecentRequests}
}

type fileDetails struct {
	Name        string        `json:"name"`
	Provider    string        `json:"provider"`
	Status      string        `json:"status"`
	Size        int64         `json:"size"`
	Modified    time.Time     `json:"modified_at,omitzero"`
	Created     time.Time     `json:"created_at,omitzero"`
	LastRefresh time.Time     `json:"last_refresh,omitzero"`
	NextRetry   time.Time     `json:"next_retry_at,omitzero"`
	Priority    *int64        `json:"priority"`
	Weight      *int64        `json:"weight"`
	Requests    requestCounts `json:"requests"`
}

func detailsForFile(entry pluginapi.HostAuthFileEntry, priority, weight *int64) fileDetails {
	return fileDetails{
		Name: entry.Name, Provider: entry.Provider, Status: fileStatus(entry), Size: entry.Size, Modified: entry.ModTime,
		Created: entry.CreatedAt, LastRefresh: entry.LastRefresh, NextRetry: entry.NextRetryAfter,
		Priority: priority, Weight: weight, Requests: requestHistory(entry),
	}
}

func (p *Plugin) accountDetails(index string) pluginapi.ManagementResponse {
	if index == "" || len(index) > 128 {
		return managementError(http.StatusBadRequest, "bps_invalid_account")
	}
	req := pluginapi.HostAuthGetRequest{AuthIndex: index}
	runtime, err := hostResult[pluginapi.HostAuthGetRuntimeResponse](p, pluginabi.MethodHostAuthGetRuntime, req)
	native := runtime.Auth
	if err != nil || !isCodexFile(native) {
		return managementError(http.StatusNotFound, "bps_account_missing")
	}
	var metadata struct {
		Priority json.RawMessage `json:"priority"`
		Weight   json.RawMessage `json:"weight"`
	}
	if doc, err := hostResult[pluginapi.HostAuthGetResponse](p, pluginabi.MethodHostAuthGet, req); err == nil {
		_ = json.Unmarshal(doc.JSON, &metadata)
	}
	priority := routingValue(metadata.Priority)
	if priority == nil && native.Priority != 0 {
		value := int64(native.Priority)
		priority = &value
	}
	response := struct {
		Email          string       `json:"email,omitempty"`
		AccountType    string       `json:"account_type,omitempty"`
		Native         fileDetails  `json:"native"`
		BPS            *fileDetails `json:"bps,omitempty"`
		Expires        time.Time    `json:"expires_at,omitzero"`
		CatalogUpdated time.Time    `json:"catalog_updated_at,omitzero"`
	}{Email: native.Email, AccountType: native.AccountType, Native: detailsForFile(native, priority, routingValue(metadata.Weight))}
	entries, err := p.authFiles()
	if err != nil {
		return managementError(http.StatusServiceUnavailable, "host_auth_list_unavailable")
	}
	if entry, ok := bpsFileIndex(entries)[credentialFilename(index)]; ok {
		cred, err := p.credentialByIndex(entry.AuthIndex, index)
		if err != nil && !errors.Is(err, errBindingMissing) {
			return managementError(http.StatusServiceUnavailable, "bps_binding_unavailable")
		}
		if err == nil {
			details := detailsForFile(entry, routingValue(cred.Priority), routingValue(cred.Weight))
			response.BPS, response.Expires = &details, cred.Expires
			if cred.Catalog != nil {
				response.CatalogUpdated = cred.Catalog.FetchedAt
			}
		}
	}
	return managementJSON(http.StatusOK, response)
}

func isCodexFile(entry pluginapi.HostAuthFileEntry) bool {
	return !entry.RuntimeOnly && entry.Source == "file" && strings.EqualFold(entry.Provider, codex)
}

func bpsFileIndex(entries []pluginapi.HostAuthFileEntry) map[string]pluginapi.HostAuthFileEntry {
	files := make(map[string]pluginapi.HostAuthFileEntry)
	for _, entry := range entries {
		if entry.Provider == provider && entry.Source == "file" && !entry.RuntimeOnly && entry.AuthIndex != "" {
			files[entry.Name] = entry
		}
	}
	return files
}

func routingValue(raw json.RawMessage) *int64 {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	var text string
	if raw[0] == '"' {
		if json.Unmarshal(raw, &text) != nil {
			return nil
		}
	} else {
		text = string(raw)
	}
	whole, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err == nil {
		return &whole
	}
	// The host also accepts whole JSON numbers written with a decimal or exponent.
	if raw[0] != '"' {
		number, err := strconv.ParseFloat(text, 64)
		if err == nil && number == math.Trunc(number) && math.Abs(number) <= maxSafeInteger {
			value := int64(number)
			return &value
		}
	}
	return nil
}

func validRoutingUpdate(raw json.RawMessage, maximum int64) bool {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return true
	}
	var value int64
	return json.Unmarshal(raw, &value) == nil && value >= -maxSafeInteger && value <= maximum
}

func (p *Plugin) updateRouting(raw []byte) pluginapi.ManagementResponse {
	var input struct {
		Index    string          `json:"auth_index"`
		Priority json.RawMessage `json:"priority"`
		Weight   json.RawMessage `json:"weight"`
	}
	if len(raw) > 4096 || json.Unmarshal(raw, &input) != nil || input.Index == "" || len(input.Index) > 128 ||
		len(input.Priority)+len(input.Weight) == 0 || !validRoutingUpdate(input.Priority, maxSafeInteger) ||
		!validRoutingUpdate(input.Weight, maxRoutingWeight) {
		return managementError(http.StatusBadRequest, "bps_invalid_routing_fields")
	}
	p.bindingMu.Lock()
	defer p.bindingMu.Unlock()
	runtime, err := hostResult[pluginapi.HostAuthGetRuntimeResponse](p, pluginabi.MethodHostAuthGetRuntime, pluginapi.HostAuthGetRequest{AuthIndex: input.Index})
	if err != nil || !isCodexFile(runtime.Auth) {
		return managementError(http.StatusNotFound, "bps_account_missing")
	}
	cred, err := p.credentialFor(input.Index)
	if errors.Is(err, errBindingMissing) {
		return managementError(http.StatusNotFound, "bps_binding_missing")
	}
	if err != nil {
		return managementError(http.StatusServiceUnavailable, "bps_binding_unavailable")
	}
	if len(input.Priority) != 0 {
		cred.Priority = input.Priority
		if bytes.Equal(cred.Priority, []byte("null")) {
			cred.Priority = nil
		}
	}
	if len(input.Weight) != 0 {
		cred.Weight = input.Weight
		if bytes.Equal(cred.Weight, []byte("null")) {
			cred.Weight = nil
		}
	}
	if p.writeCredential(cred) != nil {
		return managementError(http.StatusServiceUnavailable, "bps_credential_save_failed")
	}
	return managementJSON(http.StatusOK, map[string]any{"priority": routingValue(cred.Priority), "weight": routingValue(cred.Weight)})
}
