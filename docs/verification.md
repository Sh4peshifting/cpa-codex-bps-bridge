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

第二阶段在 Linux amd64 使用官方 CPA 动态宿主、商店 SDK 安装包和本地 OAuth/WSS 服务验证。协议测试覆盖 HTTP Responses SSE 与 JSON、Responses WebSocket 两轮历史展开、Chat Completions 流式与非流式、函数调用及结果、专用与普通 Key 同名模型隔离、HTTPS 图片、上游加密 reasoning 回传与重发、串行 Custom 和命名空间工具、结构化输出成功与失败、断开取消及凭据清理。Go 测试另覆盖 WebSocket 拒绝更换已绑定账号、本地 JSON Schema 引用、外部引用拒绝、结构化 SSE 一致性、启动限速截止时间、502/503/504 类握手重试，以及 401 和 429 直接结束。

浏览器 OAuth 用真实 CPA HTTPS 回调和本地授权服务验证。测试覆盖错误 state 拒绝、S256 PKCE、同源回调、已绑定凭据默认停用，以及拒绝重复交换。默认预设继续走设备码。此轮在 Linux amd64 验证了新增功能，其他平台沿用上表对应的既有安装和加载记录。

另在官方宿主开启一个 Responses WebSocket 会话，完成首轮后停用原 BPS 凭据并启用第二个。普通转发成功使用第二个凭据，先前会话的续接收到 409，上游未收到该轮历史。

首次设置浏览器测试通过商店 SDK 安装包启动真实 CPA。先在高级设置填写授权 fixture，在专用 Key、模型、WSS 地址和转发开关均未设置时取得设备码。模拟服务方确认后，测试保存原凭据并在页面生成 Key、选择模型、启用转发，随后调用真实的 CPA `/v1/responses`。本地 RSA JWKS 覆盖错误签名、错误受众、过期和工作区不匹配。也验证浏览器读取轮询限速、配置热加载拒绝及重试、商店元数据保留、普通 Key 原生路由、非空 SSE 成功条件，以及重开页面输入已有专用 Key。

常规安装包在全新 CPA 中验证默认配置自动加载并提供可授权的账号列表。在测试构建中将内置端点替换为本地 HTTPS/WSS fixture，完整验证设备码、PKCE、Codex-Manager 身份比对、最小配置保存、专用 Key 的 BPS SSE 和普通 Key 的原生 Codex SSE。用户、账号、客户端或有效期错误的 Token 由 Go 测试覆盖。真实 BPS 服务未参与这些测试。

设备码兼容测试覆盖顶层和嵌套的错误码。浏览器测试确认授权确认前进入等待、轮询收到限速时退避，以及 PKCE Token 交换收到限速后终止当前设备会话。账户可重新开始授权。

真实 BPS 设备授权、生成和浏览器客户端注册均未实测。HTTP 续接 ID、跨连接引用、托管和并行工具、内联图片、文件 ID 与 Token 自动刷新仍未开放。 [客户端兼容范围](../README.md#客户端兼容性)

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
