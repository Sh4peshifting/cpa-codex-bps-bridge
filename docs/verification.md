# 验证与兼容性

本阶段固定 CPA **v8.1.15**、Go **1.26.10** 和 Management Center **v1.29.5**。

| 目标 | 当前覆盖 |
| --- | --- |
| Linux amd64、arm64 | 官方宿主加载、热配置、启停、原生 Codex 流和同名 BPS 路由。发布构建核验 GLIBC 版本上限 2.17。 |
| Windows amd64、arm64 | 原生 runner 上验证安装包与官方宿主加载、配置热生效和普通/专用 Key 隔离。 |
| macOS amd64 | 修复跨 Go 运行时的线程进入方式。官方宿主加载、回调与热配置已通过。 [初次修复验证](https://github.com/bul1horn/cpa-codex-bps-bridge/actions/runs/47342450577/job/145073500244) |
| macOS arm64 | Apple Silicon runner 验证安装包、官方 CPA 宿主加载与热配置，并纳入正式发布矩阵。 |
| CPA no-plugin 及其他版本 | 需要支持 C ABI 1 和 RPC schema 11 的宿主。正式支持的版本和平台以本阶段 CI 范围为准。 |
| 真实 BPS 与 Cloudflare Access | 使用本地 TLS、模拟 OAuth 与 BPS WebSocket。浏览器模拟 Access 登录页、HttpOnly 会话和跨源跳转。真实上游验证待服务方授权。 |

当前桥接支持 HTTP Responses SSE、非流式 JSON、instructions、完整历史、指定 reasoning effort 及单次客户端函数调用。客户端 WebSocket、图片、结构化输出、并行和托管工具、`previous_response_id` 和 `item_reference` 会明确拒绝。测试覆盖 PKCE、身份不一致、普通/专用 Key 同名模型选路、BPS 缺凭据停止、模型列表、函数转换、下一轮文本结果回传、未声明函数拒绝、客户端断开后的取消、绑定停用和原账号删除清理。转发经过 TLS，本地测试使用独立的临时 CA。

首次设置浏览器测试通过商店 SDK 安装包启动真实 CPA。先在高级设置填写授权 fixture，在专用 Key、模型、WSS 地址和转发开关均未设置时取得设备码。模拟服务方确认后，测试保存原凭据并在页面生成 Key、选择模型、启用转发，随后调用真实的 CPA `/v1/responses`。本地 RSA JWKS 覆盖错误签名、错误受众、过期和工作区不匹配。也验证浏览器读取轮询限速、配置热加载拒绝及重试、商店元数据保留、普通 Key 原生路由、非空 SSE 成功条件，以及重开页面输入已有专用 Key。

常规安装包在全新 CPA 中验证默认配置自动加载并提供可授权的账号列表。在测试构建中将内置端点替换为本地 HTTPS/WSS fixture，完整验证设备码、PKCE、Codex-Manager 身份比对、最小配置保存、专用 Key 的 BPS SSE 和普通 Key 的原生 Codex SSE。用户、账号、客户端或有效期错误的 Token 由 Go 测试覆盖。真实 BPS 服务未参与这些测试。

设备码兼容测试覆盖顶层和嵌套的错误码。浏览器测试确认授权确认前进入等待、轮询收到限速时退避，以及 PKCE Token 交换收到限速后终止当前设备会话。账户可重新开始授权。

HTTP Responses 接受 `include: ["reasoning.encrypted_content"]`。底层 BPS 请求保持原帧格式。若上游的 reasoning 项带 `encrypted_content`，客户端收到原字段及其值。上游未提供时不会生成该字段。当前完整输入历史仍限于受支持的消息和函数项。CPA v8.1.15 的原生 Chat Completions 转换以 `codex` 方言为目标，默认加入并行工具等字段。本插件的 `openai-response` 执行器尚未验证通过该方言的双向转换，专用 Key 仍使用 HTTP Responses。

## 本地运行

```sh
go vet ./...
go test -race ./...
npm ci
npm run lint
npm test
npx playwright install chromium

python3 scripts/fetch_test_dependencies.py dist/test-host --panel
python3 scripts/test_platform.py --dir dist/check --version 0.1.0 --cpa dist/test-host/cli-proxy-api --panel dist/test-host/management.html
```

浏览器测试使用锁定的 Playwright 版本，也可用 `CPA_TEST_CHROMIUM` 指定已安装的 Chromium。Linux 安装测试需要 Docker 来复现 manylinux2014 编译环境。测试工具使用 CPA 官方商店 SDK 对模拟 Release 做校验、安装与升级，再让真实宿主运行生成的动态库。

正式 tag 的发布流水线在验证全部发布平台后汇总哈希。GitHub Release 先创建为草稿，上传资产后重新下载核验，再公开发布。v0.1.0 已按此流程公开发布。
