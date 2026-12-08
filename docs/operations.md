# 配置、安装与排障

## 安装和更新

1. 使用支持动态插件的 CLIProxyAPI v8.1.15。管理 API 的 `X-CPA-SUPPORT-PLUGIN` 应为 `1`。
2. 使用支持该插件的商店源安装。手动安装时，将源码构建的库或经 `checksums.txt` 核验的 ZIP 中的库放入宿主插件目录。Linux 用 `.so`，Windows 用 `.dll`，macOS 用 `.dylib`。Docker 需要让 CPA 持续读取配置、认证和库的挂载卷。
3. 打开同源管理面板的 **CPA Codex BPS Bridge** 页面，从账号列表开始授权。授权完成后，生成专用 Key、选择模型、保存并启用账号，然后测试 SSE。页面通过 CPA 的配置 `PATCH` 保存模型、Key 摘要及开关并确认热加载。 [可选的文件配置](../config.example.yaml)
4. 卸载前解绑相应 BPS 账号，或在 CPA 停止后清除本插件生成的 `cpa-bps-*.json`。关闭和移除插件库及配置块。宿主的原生 Codex 认证文件可继续用作原生凭据。

## 专用 CPA 调用 Key

从设置页生成专用 Bearer Key 并复制保管。页面在复制或隐藏后清除明文显示，并可在本次页面会话内用它测试。配置文件只保存 SHA-256 十六进制摘要。页面重开后可输入已有 Key。请从普通 `access.api-keys` 中排除这个 Key。客户端使用原来的 CPA 地址、路径和 `model`，只替换客户端授权 Key。专用 Key 可查看 `GET /v1/models`，列表中的 BPS 模型使用原名。

在账号完成绑定并启用后，可用你获准的模型做一次文本验证。

```sh
curl --no-buffer "$CPA_BASE/v1/responses" \
  -H "Authorization: Bearer $CPA_BPS_KEY" \
  -H "Content-Type: application/json" \
  --data '{"model":"<原模型名>","input":"只回复 OK","stream":true}'
```

为每个实际可用的原模型名建立 `bps-models` 白名单。插件将 `cpa-bps/` 作为内部模型 ID 前缀，留给 BPS Provider 使用。修改普通 Key 或这些专用配置之前先验证租户、允许模型和账号边界。

函数调用使用 `tools` 中的 `type: "function"`、`tool_choice: "auto"` 和 `parallel_tool_calls: false`。客户端收到 `function_call` 后，可执行函数并发起下一次请求，在完整历史中带上函数调用和对应 `call_id` 的 `function_call_output`。结果可用字符串或 `input_text` 片段。`tool_choice: "none"` 可停用新调用。托管工具、自定义输入工具、强制选定函数和 `strict: true` 暂不支持。

## OAuth 与传输

- 新安装使用 `codex-manager-bps`。这种模式的信任来源是内置的 HTTPS Token 交换端点。插件在完成设备码和 PKCE 后比对返回的 `client_id`、账号、可用的用户身份及 `exp`，用 `expires_in` 缩短有效期。不另行执行 JWT 验签，也不使用 Issuer、Audience 或 JWKS 配置。使用自定义 OAuth 或 WSS 端点时，在高级设置选择签名 JWT 或 Introspection。 [配置来源](upstream.md)
- JWT 验证使用配置指定的 HTTPS JWKS 中匹配 `kid` 的 RSA 公钥校验 RS256 签名，然后核对 `iss`、`aud`、`exp`、可选 `nbf`、`sub` 和 `client_id` / `azp`。账号、用户、工作区可来自顶层 `account_id`、`user_id`、`workspace_id` 或 `https://api.openai.com/auth` 下的 `chatgpt_account_id`、`chatgpt_user_id`、`workspace_id`。同一身份的两种声明若冲突会拒绝。
- Introspection 保留已有配置和不透明 Token 支持。端点应返回 `active`、`client_id`、`aud`、`sub`、`exp` 及顶层三个身份字段。配置了预期 Issuer 时，返回的 `iss` 也须一致。验证成功的账号进入「已授权，未启用」。
- 只有签发方明确约定账号 ID 即工作区 ID 时，才使用 `bps-jwt-workspace-claim: account`。插件在验签后按此约定映射，并继续比对所选 Codex 文件的账号、用户和工作区。显式冲突的工作区声明会拒绝。
- 默认预设自带 WSS 地址。自定义模式可在授权完成后填写获准的 WSS 地址，首次启用会将地址绑定到独立凭据。更换已经绑定的地址需要重新授权。握手使用独立 Bearer Token、选中账号和本插件真实 User-Agent。
- OAuth 和 WSS 优先使用绑定 Codex 文件中显式的 `proxy_url`。没有该字段时使用可选的 `bps-proxy-url`，两者都没有时遵循进程代理环境。可通过 `bps-ca-file` 提供批准的 PEM CA，用于私有证书链。全部请求仍校验证书和服务主机。
- 本插件通过 CPA 的 `host.auth.save` 保存独立 BPS 记录。CPA 以 `0600` 请求创建新文件。v8.1.15 的回调采用直接文件写入，部署应备份并保持宿主目录访问受限。浏览器 API 返回账号状态、到期时间和一次性授权提示。BPS 没有开启自动刷新，到期后重新授权。
- 删除原文件后，执行器立即拒绝已有绑定。下一次管理列表读取会尝试把孤立 BPS 记录替换为停用的空凭据，保留宿主可识别的停用记录。管理接口也可以主动解绑。

## 浏览器授权

服务方需允许自定义公开客户端使用 Authorization Code + S256 PKCE 和 `openid email profile organization.read` 范围。回调注册为 `https://<CPA 管理面板域名>/v0/resource/plugins/cpa-codex-bps-bridge/oauth-callback.html`，与插件页使用相同的协议、主机名和端口。

在「高级设置 / 自定义 OAuth」使用自定义客户端，填写授权端点和已注册的 CPA 回调，并配置 Token 交换和 JWT 或 Introspection。保存后，对选中的 Codex 账号点「浏览器授权」，在服务方页面确认后回到 CPA 查看绑定。浏览器模式可独立于设备码使用。授权会话最多保留 15 分钟，授权码只交换一次。反向代理应避免把回调地址的查询参数写入日志。

内置设备码客户端使用参考项目的设备码回调。bps-local-public 的普通浏览器回调注册在服务方扩展上，CPA 的 HTTPS 地址需要单独注册。默认预设继续使用设备码。 [协议来源](upstream.md)


## 管理面板和诊断

插件只接受 CPA 宿主鉴权后的管理请求。面板 v1.29.5 已记住的登录状态可以在同源复用，手动密钥只留在页面内存。代理应保留 `X-CPA-VERSION` 响应头，同源保护管理页、`/v0/resource/plugins/` 和 `/v0/management/`。Access 跳转由顶层页面重新完成，Fetch 不跟随已携带管理密钥的请求重定向。

| 现象 | 排查 |
| --- | --- |
| 没有插件菜单 | 核对宿主版本、宿主插件开关、库架构、插件目录和 `X-CPA-SUPPORT-PLUGIN`。 |
| 列表为空或 BPS 请求 503 | 核对全局 BPS 开关、原模型名是否列入配置、账号是否启用以及凭据是否有效。 |
| OAuth 403 | 检查服务方是否允许对应客户端和工作区设备码登录，以及账号、用户、工作区和验证端点设置。 |
| 原生路由仍收到 BPS Key | 确认普通 CPA 的 Key 列表中没有配置该 Key。保持 BPS 模型的内部前缀独占。 |
| 代理或证书报错 | 查绑定账号的代理和插件备用代理。若使用私有 CA，检查 PEM 路径及服务域名。 |
| 保存配置后状态未变 | 检查宿主日志中的插件 reconfigure 结果。无效配置会保留上一份有效的运行时配置。 |

真实服务和真实 Cloudflare Access 仍需在获得授权后验证。使用模拟或真实环境时均应避免记录请求头、设备码、OAuth Token 和账号认证文件。
