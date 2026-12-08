# 上游基线

2026-12-04（台北时间）核对 GitHub 的 latest 正式 Release。CPA 为 v8.1.15。管理面板单独更新，核对版本为 v1.29.5。

| 项目 | 版本或提交 | 许可证及参考范围 |
| --- | --- | --- |
| CLIProxyAPI | [v8.1.15 · 720de54](https://github.com/router-for-me/CLIProxyAPI/tree/720de54a1f26acd9dc50b08ae7132ba5ba2fbc80) | MIT。参考 ABI、管理鉴权、SIWC、调度、安装器及原生插件示例。模块固定为 `github.com/router-for-me/CLIProxyAPI/v8 v8.1.15`。 |
| Cli-Proxy-API-Management-Center | [v1.29.5 · d4c948e](https://github.com/router-for-me/Cli-Proxy-API-Management-Center/tree/d4c948e95278cd73f8b9f9a1d949bb43f90cdd3d) | MIT。参考资源 iframe、主题、记住密钥的登录流程、请求头和实例地址。 |
| CLIProxyAPI-Plugins-Store | [2742bb5](https://github.com/router-for-me/CLIProxyAPI-Plugins-Store/tree/2742bb5777a563da66f0653b6c3aaf237fe9b5ec) | MIT。参考 schema v1、资产命名、ZIP、校验和及收录要求。 |
| bps-local-public | [c66fb41](https://github.com/sunboyzoey/bps-local-public/tree/c66fb41006baf7ede70af69a3e2f81af6a6c246b) | 基线 Unlicense。仓库明确说明 `internal/basispoints` 的完整版权、许可文本及中间修改许可未核实。仅参考公开的接口行为，未复制该组件。 |
| Codex-Manager | [0dafb64](https://github.com/qxcnm/Codex-Manager/tree/0dafb64bc782281b891e66cb583b7588fa7f903a) | MIT。参考独立凭据、账号校验、实验性 BPS 路由及授权边界，不复制实现。 |
| golang-jwt/jwt | [v5.4.0](https://github.com/golang-jwt/jwt/tree/v5.4.0) | MIT。用于 RSA 签名及注册声明的 JWT 验证。 |

CPA C ABI 版本为 1。SDK RPC schema 版本为 11，schema 6 起支持无 HTML 转义的管理 JSON 响应。跨版本和跨平台的加载能力分别验证，单看 ABI 数字无法证明兼容。

## OAuth 可行性

- CPA 的 SIWC 有专用授权及刷新实现，并有针对 `siwc` 字段的刷新持久化回归测试。这些保证只针对 SIWC。不能据此往 Codex 文件写入 BPS 扩展字段。参见 [SIWC 源码](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.15/internal/auth/codex/siwc_auth.go) 和 [文件存储测试](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.15/sdk/auth/filestore_test.go)。
- bps-local-public 描述设备码和本地交互浏览器两条独立登录路径，标明 BPS 是内部产品接口。它的 `--check` 和成功登录均无法证明生成权限，CLI 不自动刷新。参见 [使用说明](https://github.com/sunboyzoey/bps-local-public/blob/c66fb41006baf7ede70af69a3e2f81af6a6c246b/docs/USAGE.md)。
- Codex-Manager 有独立的 BPS 绑定、代理和上游 ID 检查，也把转发标为实验功能。参考实现无法提供服务方对本插件的授权，亦不能把本地解析的 JWT 声明当作签名、受众或生成权限的验证。参见 [实验功能说明](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/docs/en/bps-forwarding.md) 和 [账号实现](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/account/bps.rs)。
- 设备码适合无桌面部署，但仍需服务方允许该客户端和部署场景。浏览器备选方案需注册适用的回调，并处理 OAuth state、PKCE 和工作区确认。两种方式都需要上游提供可验证的签发主体、受众、账号、用户、工作区及有效期。此阶段没有执行真实 BPS 登录、生成或刷新。

## BPS 默认预设验收

| 项目 | 固定版本源码提供的信息 | 发布前仍需确认 |
| --- | --- | --- |
| OAuth Client ID | Codex-Manager 引用一个 BPS 客户端 ID | 服务方批准本插件使用的 ID 及对应权限 |
| 设备码、轮询和浏览器确认 | `/api/accounts/deviceauth/usercode`、`/api/accounts/deviceauth/token`、`/api/accounts/deviceauth/authorize`。确认页使用 Client ID 查询参数 | 与获准客户端配套的实际端点 |
| PKCE 回调和 Token 交换 | `/basispoints/deviceauth/callback` 和 `/oauth/token?unified=true`。轮询返回授权码、verifier、S256 challenge | 获准的回调和 Token 交换地址 |
| JWT | 参考实现读取 `client_id`、账号、用户和 `exp` | 可作为本插件信任配置的 Issuer、Audience、JWKS，以及账号代表工作区时的签发方声明约定 |
| BPS WSS | Codex-Manager 明确配置 `wss://bps.openai.com/basispoints/api/responses`，两项目验证相同传输路径 | 确认客户端及获准模型的真实生成权限 |
| 真实验收 | 本地 fixture 可验证协议和签名失败路径 | 获准的测试账号由用户亲自确认设备码，随后验证批准的 WSS 地址和模型能返回完整 SSE |

插件内的 `codex-manager-bps` 参考配置预填两项目共用的 Excel Client ID，以及设备码申请、轮询、确认页、回调和 Token 交换地址。修改 Client ID 时，预设确认页上的 `client_id` 随之更新。WSS 采用 Codex-Manager 的 `WS_URL`。 [Codex-Manager 设备码实现](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/account/bps.rs) · [Codex-Manager BPS 执行器](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/gateway/upstream/executor/bps.rs) · [bps-local-public 设备码实现](https://github.com/sunboyzoey/bps-local-public/blob/c66fb41006baf7ede70af69a3e2f81af6a6c246b/internal/auth/device.go)

参考项目的 JWT 读取逻辑提供 `client_id`、账号、用户和 `exp` 的比对方式。插件的签名路径仍要求配置 Issuer、Audience 和 JWKS。`gpt-6.2-astra`、`gpt-6.2-sol` 作为模型输入提示，管理员选定的模型才写入白名单。 [Codex-Manager 凭据读取](https://github.com/qxcnm/Codex-Manager/blob/0dafb64bc782281b891e66cb583b7588fa7f903a/crates/service/src/account/bps.rs#L518) · [bps-local-public 模型兼容说明](https://github.com/sunboyzoey/bps-local-public/blob/c66fb41006baf7ede70af69a3e2f81af6a6c246b/docs/USAGE.md)
