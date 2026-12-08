# 上游基线

2026-12-09（台北时间）核对 GitHub 的 latest 正式 Release。CPA 为 v8.1.18。管理面板单独更新，核对版本为 v1.29.5。

| 项目 | 版本或提交 | 许可证及参考范围 |
| --- | --- | --- |
| CLIProxyAPI | [v8.1.18 · 4b6f627](https://github.com/router-for-me/CLIProxyAPI/tree/4b6f627dd4bd86c76248fd5f3e1fbbc01545bdc2) | MIT。参考 ABI、管理鉴权、SIWC、调度、安装器及原生插件示例。模块固定为 `github.com/router-for-me/CLIProxyAPI/v8 v8.1.18`。 |
| Cli-Proxy-API-Management-Center | [v1.29.5 · d4c948e](https://github.com/router-for-me/Cli-Proxy-API-Management-Center/tree/d4c948e95278cd73f8b9f9a1d949bb43f90cdd3d) | MIT。参考资源 iframe、主题、登录态、通知浮层、授权弹窗、凭据卡片、请求统计、详情面板和 API 密钥管理。 |
| CLIProxyAPI-Plugins-Store | [2742bb5](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store/tree/2742bb5777a563da66f0653b6c3aaf237fe9b5ec) | MIT。参考 schema v1、资产命名、ZIP、校验和及收录要求。 |
| bps-local-public | [c66fb41](https://github.com/sunboyzoey/bps-local-public/tree/c66fb41006baf7ede70af69a3e2f81af6a6c246b) | 基线 Unlicense。仓库明确说明 `internal/basispoints` 的完整版权、许可文本及中间修改许可未核实。仅参考公开的接口行为，未复制该组件。 |
| Codex-Manager | [0dafb64](https://github.com/qxcnm/Codex-Manager/tree/0dafb64bc782281b891e66cb583b7588fa7f903a) | MIT。参考独立凭据、账号校验、实验性 BPS 路由及授权边界，不复制实现。 |
| jsonschema | [v6.0.3](https://github.com/santhosh-tekuri/jsonschema/tree/v6.0.3) | Apache-2.0。本地编译和校验 JSON Schema，禁用外部资源加载。 |
| golang.org/x/time | [v0.14.0](https://github.com/golang/time/tree/v0.14.0) | BSD-3-Clause。用于带取消和截止时间的启动限速。 |

CPA C ABI 版本为 1。SDK RPC schema 版本为 11，schema 6 起支持无 HTML 转义的管理 JSON 响应。跨版本和跨平台的加载能力分别验证，单看 ABI 数字无法证明兼容。

## OAuth 可行性

- CPA 的 SIWC 有专用授权及刷新实现，并有针对 `siwc` 字段的刷新持久化回归测试。这些保证只针对 SIWC。不能据此往 Codex 文件写入 BPS 扩展字段。参见 [SIWC 源码](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.18/internal/auth/codex/siwc_auth.go) 和 [文件存储测试](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.18/sdk/auth/filestore_test.go)。
- bps-local-public 描述设备码和本地交互浏览器两条独立登录路径，标明 BPS 是内部产品接口。它的 `--check` 和成功登录均无法证明生成权限，CLI 不自动刷新。参见 [使用说明](https://github.com/sunboyzoey/bps-local-public/blob/c66fb41006baf7ede70af69a3e2f81af6a6c246b/docs/USAGE.md)。
- Codex-Manager 有独立的 BPS 绑定、代理和上游 ID 检查，也把转发标为实验功能。参考实现无法提供服务方对本插件的授权，亦不能把本地解析的 JWT 声明当作签名、受众或生成权限的验证。参见 [实验功能说明](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/docs/en/bps-forwarding.md) 和 [账号实现](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/account/bps.rs)。
- 设备码适合无桌面部署，但仍需服务方允许该客户端和部署场景。CPA 原生 Codex 客户端登记 `http://localhost:1455/auth/callback`。BPS 浏览器客户端登记独立的 HTTPS 扩展回调。公开源码未提供 BPS loopback。插件执行 S256 PKCE、一次性 state 和账号校验。 [CPA 客户端与回调](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.18/internal/auth/codex/openai_auth.go) · [BPS 浏览器回调](https://github.com/sunboyzoey/bps-local-public/blob/c66fb41006baf7ede70af69a3e2f81af6a6c246b/internal/auth/browser.go)两种方式都需要上游提供可验证的签发主体、受众、账号、用户、工作区及有效期。此阶段没有执行真实 BPS 登录、生成或刷新。

## BPS 默认预设

| 项目 | 固定版本源码提供的信息 | 插件使用方式 |
| --- | --- | --- |
| OAuth Client ID | 两个项目引用同一 Excel 应用客户端 ID | 内置预设使用该 ID，保存凭据前比对返回的 `client_id` |
| 设备码、轮询和浏览器确认 | `/api/accounts/deviceauth/usercode`、`/api/accounts/deviceauth/token`、`/api/accounts/deviceauth/authorize` | 使用源码中的 HTTPS 地址与 Client ID 查询参数 |
| PKCE 回调和 Token 交换 | `/basispoints/deviceauth/callback` 和 `/oauth/token?unified=true`。轮询返回授权码、verifier、S256 challenge | 校验 PKCE 后，仅从内置的 HTTPS 端点交换 Token |
| JWT 声明 | 参考实现读取 `client_id`、账号、用户和 `exp` | 默认模式采用相同的身份比对及过期计算，信任直接从内置端点完成的交换 |
| BPS WSS | Codex-Manager 定义 `wss://bps.openai.com/basispoints/api/responses` | 内置到预设并随凭据绑定 |

`codex-manager-bps` 是新安装的默认预设。真实上游的客户端授权与账号生成权限仍以服务方响应为准。 [Codex-Manager 设备码实现](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/account/bps.rs) · [Codex-Manager BPS 执行器](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/gateway/upstream/executor/bps.rs) · [bps-local-public 设备码实现](https://github.com/sunboyzoey/bps-local-public/blob/c66fb41006baf7ede70af69a3e2f81af6a6c246b/internal/auth/device.go)

## 客户端协议和模型目录

- Codex-Manager 从原生 `/backend-api/codex/models?client_version=...` 按账号读取候选，账号和代理由已选 Codex 认证决定。插件读取 slug / ID、显示名称和响应中的思考级别。目录无法证明 BPS 生成权限。 [账号模型实现](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/account/account_models.rs)
- 参考 Codex-Manager 的历史转换、压缩参数、工具选择和完整工具调用验证。CPA 提供 Responses WebSocket 历史展开及 Codex → Chat 响应转换。服务方控制实际生成能力。 [BPS 协议实现](https://github.com/qxcnm/Codex-Manager/tree/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/gateway/bps_protocol) · [CPA WebSocket 处理器](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.18/sdk/api/handlers/openai/openai_responses_websocket.go)
- 管理交互参考 CPA 管理面板 v1.29.5 的通知、授权对话框和凭据卡片。插件静态资源随库打包。 [管理面板源代码](https://github.com/router-for-me/Cli-Proxy-API-Management-Center/tree/v1.29.5/src)

- CPA 的认证文件回调公开运行时成功 / 失败计数和近期时间段。插件保存文件时，CPA 按元数据设置优先级和调度权重。 [认证文件回调](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.18/internal/pluginhost/auth_callbacks.go) · [认证文件卡片与详情](https://github.com/router-for-me/Cli-Proxy-API-Management-Center/tree/v1.29.5/src/features/authFiles/components)
