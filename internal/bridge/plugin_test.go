package bridge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func encode(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var result T
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return result
}

func lifecycle(t *testing.T, p *Plugin, method string, schema uint32, config string) envelope {
	t.Helper()
	req := lifecycleRequest{SchemaVersion: schema, ConfigYAML: []byte(config)}
	return decode[envelope](t, p.Call(method, encode(t, req)))
}

func TestLifecycle(t *testing.T) {
	p := New("0.3.2", nil)
	old := lifecycle(t, p, pluginabi.MethodPluginRegister, 5, "")
	if old.OK || old.Error == nil || old.Error.Code != "unsupported_host" {
		t.Fatalf("old host result: %+v", old)
	}
	good := lifecycle(t, p, pluginabi.MethodPluginRegister, 11, "enabled: true\npriority: 10\n")
	if !good.OK {
		t.Fatalf("registration: %+v", good.Error)
	}
	meta := decode[registration](t, good.Result)
	if meta.Metadata.Version != "0.3.2" || meta.Metadata.Author != "Sh4peshifting" ||
		meta.Metadata.GitHubRepository != Repository || meta.SchemaVersion != 11 ||
		meta.Capabilities["management_api"] != true {
		t.Fatalf("registration: %+v", meta)
	}
	changed := lifecycle(t, p, pluginabi.MethodPluginReconfigure, 11, "page-size: 7\n")
	if !changed.OK || p.settings.Load().pageSize != 7 {
		t.Fatalf("valid reconfigure: %+v", changed)
	}
	for _, config := range []string{"page-size: 101", "page-size: 0", "page-size: 2.0", "page-size: '4'", "page-size: null", "bps-enabled: 'false'", "page-size: 2\npage-size: 3"} {
		t.Run(config, func(t *testing.T) {
			bad := lifecycle(t, p, pluginabi.MethodPluginReconfigure, 11, config)
			if bad.OK || p.settings.Load().pageSize != 7 {
				t.Fatalf("invalid configuration accepted: %+v", bad)
			}
		})
	}
	result := lifecycle(t, p, pluginabi.MethodPluginReconfigure, 11, "bps-enabled: false")
	if !result.OK || p.settings.Load().pageSize != defaultPerPage {
		t.Fatalf("defaults on config removal: %+v", result)
	}
}

func TestConcurrentConfigurationAndStatus(t *testing.T) {
	p := New("0.0.0", nil)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			request, _ := json.Marshal(lifecycleRequest{SchemaVersion: 11, ConfigYAML: fmt.Appendf(nil, "page-size: %d", i+1)})
			response := decode[envelope](t, p.Call(pluginabi.MethodPluginReconfigure, request))
			if !response.OK {
				t.Errorf("configure: %+v", response.Error)
			}
			status := p.manage(pluginapi.ManagementRequest{Method: http.MethodGet, Path: management + "/status"})
			page := decode[struct {
				PageSize int `json:"page_size"`
			}](t, status.Body)
			if page.PageSize < 1 || page.PageSize > 20 {
				t.Errorf("unexpected page size: %d", page.PageSize)
			}
		})
	}
	wg.Wait()
}

func TestManagementDispatch(t *testing.T) {
	hostSummary := []pluginapi.HostAuthFileEntry{{
		Name: "z<&>.json", ID: "internal-id", Provider: "codex", Source: "file",
		Status: "active", Email: "hidden@example.invalid", Path: "/hidden/path", StatusMessage: "private detail",
	}, {
		Name: "a.json", Provider: "codex", Source: "file", Disabled: true,
	}, {
		Name: "A.json", Provider: "codex", Source: "file", Unavailable: true,
	}, {
		Name: "runtime.json", Provider: "codex", Source: "memory", RuntimeOnly: true,
	}, {
		Name: "other.json", Provider: "another", Source: "file",
	}}
	p := New("0.0.0", func(method string, _ []byte) ([]byte, error) {
		if method != pluginabi.MethodHostAuthList {
			t.Fatalf("unexpected callback %s", method)
		}
		return success(map[string]any{"files": hostSummary}), nil
	})
	req := pluginapi.ManagementRequest{Method: http.MethodGet, Path: management + "/accounts", Query: url.Values{"page_size": {"2"}}}
	response := decode[envelope](t, p.Call(pluginabi.MethodManagementHandle, encode(t, req)))
	res := decode[pluginapi.ManagementResponse](t, response.Result)
	page := decode[accountPage](t, res.Body)
	if res.StatusCode != 200 || res.Headers.Get("Cache-Control") != "no-store" ||
		page.Total != 3 || page.Pages != 2 || len(page.Accounts) != 2 ||
		page.Accounts[0].Name != "A.json" || page.Accounts[0].Status != "unavailable" ||
		page.Accounts[1].Name != "a.json" || page.Accounts[1].Status != "disabled" {
		t.Fatalf("first page: %+v", page)
	}
	req.Query.Set("page", "99")
	res = p.manage(req)
	page = decode[accountPage](t, res.Body)
	if page.Page != 2 || len(page.Accounts) != 1 || page.Accounts[0].Name != "z<&>.json" || page.Accounts[0].Email != "hidden@example.invalid" {
		t.Fatalf("clamped page: %+v", page)
	}
	for _, needle := range []string{"internal-id", "/hidden/", "private detail"} {
		if strings.Contains(string(res.Body), needle) {
			t.Errorf("response includes %q", needle)
		}
	}
	req.Query = url.Values{"page": {"7"}, "q": {" A.JSON "}, "status": {"disabled"}}
	page = decode[accountPage](t, p.manage(req).Body)
	if page.Page != 1 || page.Total != 1 || page.Accounts[0].Name != "a.json" {
		t.Fatalf("filtered page: %+v", page)
	}
	req.Query.Set("q", "missing")
	page = decode[accountPage](t, p.manage(req).Body)
	if page.Page != 1 || page.Pages != 1 || page.Total != 0 || page.Accounts == nil || len(page.Accounts) != 0 {
		t.Fatalf("empty page: %+v", page)
	}
}

func TestManagementErrors(t *testing.T) {
	calls := 0
	p := New("0.0.0", func(string, []byte) ([]byte, error) {
		calls++
		return ErrorEnvelope("callback_error", "raw private error"), nil
	})
	for _, query := range []url.Values{
		{"page": {"0"}}, {"page": {"9999999999999999999999"}}, {"page": {"1", "2"}},
		{"page_size": {"101"}}, {"status": {"unexpected"}}, {"q": {strings.Repeat("中", 201)}},
		{"unknown": {"value"}},
	} {
		res := p.manage(pluginapi.ManagementRequest{Method: http.MethodGet, Path: management + "/accounts", Query: query})
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("query %v returned %d", query, res.StatusCode)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid query invoked the host")
	}
	req := pluginapi.ManagementRequest{Method: http.MethodGet, Path: management + "/accounts"}
	res := p.manage(req)
	if res.StatusCode != http.StatusServiceUnavailable || strings.Contains(string(res.Body), "private") {
		t.Fatalf("unexpected error: %d %s", res.StatusCode, res.Body)
	}
}
