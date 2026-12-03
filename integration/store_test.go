// These tests drive the official store client against a synthetic GitHub Release.
package integration

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Sh4peshifting/cpa-codex-bps-bridge/internal/bridge"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginstore"
)

var (
	packages = flag.String("packages", "", "directory containing packaged release assets")
	version  = flag.String("version", "", "packaged plugin version")
	install  = flag.String("install", "", "plugin directory for the real-host load test")
	previous = flag.String("previous", "", "directory containing 0.0.0 packages for the upgrade scenario")
)

type localReleases struct {
	version   string
	directory string
	badHash   bool
}

func (repo *localReleases) Do(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet {
		return nil, fmt.Errorf("unexpected store request: %s", req.Method)
	}
	archive := fmt.Sprintf("%s_%s_%s_%s.zip", bridge.ID, repo.version, runtime.GOOS, runtime.GOARCH)
	var data []byte
	var err error
	switch {
	case req.URL.Host == "api.github.com" &&
		strings.HasPrefix(req.URL.Path, "/repos/Sh4peshifting/"+bridge.ID+"/releases/"):
		if !strings.HasSuffix(req.URL.Path, "/latest") && !strings.HasSuffix(req.URL.Path, "/tags/v"+repo.version) {
			return nil, fmt.Errorf("unexpected release request: %s", req.URL.Path)
		}
		data, err = json.Marshal(pluginstore.Release{
			TagName: "v" + repo.version,
			Assets: []pluginstore.ReleaseAsset{
				{Name: archive, BrowserDownloadURL: "https://fixture.example.invalid/" + archive},
				{Name: "checksums.txt", BrowserDownloadURL: "https://fixture.example.invalid/checksums.txt"},
			},
		})
	case req.URL.Host == "fixture.example.invalid" && req.URL.Path == "/registry.json":
		data, err = os.ReadFile("../docs/store/registry.candidate.json")
	case req.URL.Host == "fixture.example.invalid":
		name := path.Base(req.URL.Path)
		if name != archive && name != "checksums.txt" {
			return nil, fmt.Errorf("unexpected asset: %s", name)
		}
		data, err = os.ReadFile(filepath.Join(repo.directory, name))
		if name == "checksums.txt" && repo.badHash {
			data = fmt.Appendf(nil, "%064d  %s\n", 0, archive)
		}
	default:
		return nil, fmt.Errorf("unexpected store host: %s", req.URL.Host)
	}
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func TestStoreInstall(t *testing.T) {
	if *packages == "" || *version == "" || *install == "" {
		t.Skip("run with packaged binaries")
	}
	repo := &localReleases{version: *version, directory: *packages}
	client := pluginstore.NewClient(repo, "https://fixture.example.invalid/registry.json")
	registry, err := client.FetchRegistry(t.Context())
	if err != nil || len(registry.Plugins) != 1 {
		t.Fatalf("invalid registry candidate: %v", err)
	}
	entry := registry.Plugins[0]
	if entry.ID != bridge.ID || entry.Repository != bridge.Repository {
		t.Fatalf("incorrect registry identity: %s %s", entry.ID, entry.Repository)
	}

	options := pluginstore.InstallOptions{PluginsDir: *install, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	result, err := client.Install(t.Context(), entry, options)
	if err != nil || result.Version != *version || result.ReleaseTag != "v"+*version {
		t.Fatalf("install failed: %+v %v", result, err)
	}

	repo.badHash = true
	corrupt := options
	corrupt.PluginsDir = t.TempDir()
	if _, err := client.Install(t.Context(), entry, corrupt); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("corrupt assets must fail checksum verification: %v", err)
	}
	repo.badHash = false

	if *previous == "" {
		return
	}
	if !pluginstore.UpdateAvailable("0.0.0", *version) {
		t.Fatal("upgrade fixture must be newer than 0.0.0")
	}
	repo.version, repo.directory = "0.0.0", *previous
	upgrade := options
	before, err := client.InstallVersion(t.Context(), entry, "v0.0.0", "0.0.0", upgrade)
	if err != nil {
		t.Fatal(err)
	}
	repo.version, repo.directory = *version, *packages
	after, err := client.Install(t.Context(), entry, upgrade)
	if err != nil || after.Version != *version || after.Path == before.Path {
		t.Fatalf("upgrade failed: %+v %v", after, err)
	}
}
