# CPA Codex BPS Bridge

CLIProxyAPI 原生动态插件。它使用独立的 BPS 授权，把支持的 Codex 请求转发至 ChatGPT Excel / Basispoints。普通 CPA 客户端继续使用原生 Codex 路由。使用功能需要服务方允许对应客户端、账号及工作区访问 BPS。

## 快速开始

1. 在支持动态插件的 CLIProxyAPI v8.1.18 中安装插件，打开管理面板的 **CPA Codex BPS Bridge**。
2. 在「认证文件」选择 Codex 账号并打开「授权」弹窗。设备码授权位于首选位置。浏览器授权可打开授权地址并粘贴完整回调 URL。
3. 打开「设置」。在「API 密钥」添加或生成专用 Bearer Key，可为客户端模型 ID 和思考强度添加映射。已授权账号的候选模型会自动同步，并在「模型与配置」页显示。
4. 打开「启用 BPS 转发」，并启用相应认证卡片上的账号。客户端保留原 CPA 地址和 API 路径，使用设置页管理的 BPS 密钥。可在「测试 BPS 调用」发送 SSE 测试。

「模型与配置」页提供模型目录和只读 BPS 配置信息。认证卡片的「详情」显示原生 Codex 和 BPS 文件元数据及近期请求统计，并可编辑 BPS 的优先级和权重。原生 Codex 后端提供候选模型及其目录信息。BPS 实际可用范围以独立 BPS 授权及上游响应为准。 [安装、升级和排障](docs/operations.md)

## 客户端兼容性

| 能力 | 支持范围 |
| --- | --- |
| HTTP Responses | 流式 SSE 和非流式 JSON，文本及完整多轮历史。 |
| Responses WebSocket | 由 CPA 在连接内展开历史。普通文本和工具历史可跟随 CPA 切换账号。加密 reasoning 及压缩状态只能发给原账号。 |
| Chat Completions | 流式和非流式，单 choice。CPA 处理响应转换。 |
| 模型与思考强度 | 按账号登记候选模型，支持客户端模型 ID 到上游 ID，以及请求强度到上游强度的显式映射。 |
| 工具 | 已声明的 function、custom 和 namespace。支持 auto、none、required 和指定工具。每轮至多一个经校验的客户端调用，支持随完整历史返回工具结果。 |
| 图片、结构化输出 | 支持公开 HTTPS 图片 URL、本地校验的 JSON 对象和 JSON Schema。 |
| 续接与限制 | HTTP 的远端续接 ID、跨连接引用、托管工具、并行执行、内联图片、文件 ID 和自动刷新暂未开放。 |

浏览器授权使用 BPS 已登记的 HTTPS 回调。公开参考中没有 BPS 客户端可用的固定 loopback 回调。CPA 原生 Codex 的 localhost 回调绑定的是另一个 OAuth 客户端。如果浏览器未保留含授权码和 state 的完整 HTTPS 回调地址，请使用设备码。 [浏览器授权说明](docs/operations.md#浏览器授权)

Linux amd64 使用官方 CPA v8.1.18 和本地 OAuth / WSS fixture 验证。真实 BPS、原生 Codex 上游目录和 Cloudflare Access 仍待授权环境验证。 [验证记录](docs/verification.md)

## 开发和发布

`go vet ./...`、`go test -race ./...`、`npm ci`、`npm run lint`、`npm test`。官方宿主、管理面板及集成测试入口见 [验证说明](docs/verification.md)。正式 tag 的 CI 构建并核验商店 ZIP 和校验和。

MIT。第三方声明见 [NOTICE](NOTICE)。
