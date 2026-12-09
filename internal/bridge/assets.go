package bridge

import (
	"embed"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

//go:embed web
var webAssets embed.FS

var resources = []pluginapi.ResourceRoute{
	{Path: "/index.html", Menu: Name, Description: "查看 Codex 认证文件及 BPS 执行状态。"},
	{Path: "/settings.html"},
	{Path: "/models.html"},
	{Path: "/accounts.js"},
	{Path: "/catalog.js"},
	{Path: "/app.css"},
	{Path: "/app.js"},
	{Path: "/session.js"},
	{Path: "/setup.js"},
}

func serveResource(path string) pluginapi.ManagementResponse {
	var contentType string
	switch path {
	case "index.html", "settings.html", "models.html":
		path = "index.html"
		contentType = "text/html; charset=utf-8"
	case "app.css":
		contentType = "text/css; charset=utf-8"
	case "app.js", "session.js", "setup.js", "accounts.js", "catalog.js":
		contentType = "text/javascript; charset=utf-8"
	default:
		return managementError(http.StatusNotFound, "not_found")
	}
	body, err := webAssets.ReadFile("web/" + path)
	if err != nil {
		return managementError(http.StatusInternalServerError, "resource_unavailable")
	}
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers: http.Header{
			"Content-Type":           {contentType},
			"Cache-Control":          {"no-store"},
			"X-Content-Type-Options": {"nosniff"},
			"Referrer-Policy":        {"no-referrer"},
			"Content-Security-Policy": {"default-src 'none'; script-src 'self'; style-src 'self'; " +
				"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"},
		},
		Body: body,
	}
}
