# 配置、安装与排障

## 安装和更新

1. 使用支持动态插件的 CLIProxyAPI v8.1.18。管理 API 的 `X-CPA-SUPPORT-PLUGIN` 应为 `1`。
2. 通过商店安装，或将经 `checksums.txt` 核验的库放入插件目录。Linux 用 `.so`，Windows 用 `.dll`，macOS 用 `.dylib`。Docker 需持久化配置、认证和插件目录。
3. 在「认证文件」为所选 Codex 文件授权。在「设置」添加 API 密钥，并打开 BPS 转发。授权完成后会自动同步该账号的模型目录。回到认证卡片启用账号。设置页也可用输入的专用密钥发送 SSE 测试。 [文件配置示例](../config.example.yaml)
4. 升级后，旧版内置授权和旧版 `bps-key-sha256` 仍可使用。旧密钥只保存了摘要，如需复制，使用设置页重新添加已知的同一密钥或创建一个新密钥，再删除旧摘要。首次成功自动同步后，账号使用目录快照，替代旧版 `bps-models` 的迁移回退。
5. 旧 OAuth 自定义字段仍可能出现在原有 YAML。新版本只使用内置客户端和端点，旧自定义凭据需重新授权。确认新流程后，可以清理旧预设、客户端、OAuth 端点、验证字段和 WSS 地址。
6. 卸载前解绑相应 BPS 账号，或在 CPA 停止后清除插件生成的 `cpa-bps-*.json`。随后移除插件库和本插件配置块。

## API 密钥、模型与思考强度

「设置 → API 密钥」支持添加、生成、复制、编辑和删除，可同时保留多把密钥。支持 32 至 256 位字母、数字或 URL 安全字符。新密钥经宿主受保护的插件配置接口保存，和 CPA 原生密钥一样可由管理员重新读取。配置文件及其备份会持有密钥明文。请限制这些文件的访问权限，并让普通 CPA 密钥和 BPS 密钥保持独立。编辑或删除生效后，原值无法继续使用 BPS。正在执行的请求可按原配置自然结束。

「模型与配置」页汇总已授权账号的模型目录和只读 BPS 配置信息。插件在启动、授权成功及后台检查时读取已绑定账号的原生 Codex Access Token，访问固定的 ChatGPT Codex 目录。单个快照在 30 分钟后可刷新，失败保留上一次成功的快照并退避。无需选择账号或点刷新。候选模型无需手工写白名单。发现的模型可用于 BPS 选路，实际 BPS 权限和强度支持由 BPS 决定。映射可为原有模型 ID 指定其他上游 ID，或新增面向客户端的别名。思考强度映射是全局的，例如将 `xhigh` 映射为 `high`。一次请求只应用一层映射。BPS 的最低强度为 `low`，`none` 和 `minimal` 归入此档。BPS 响应使用上游实际返回的模型和用量。

```sh
curl --no-buffer "$CPA_BASE/v1/responses" \
  -H "Authorization: Bearer $CPA_BPS_KEY" \
  -H "Content-Type: application/json" \
  --data '{"model":"<模型 ID>","input":"只回复 OK","stream":true}'
```

## 认证文件详情与调度

认证文件卡片显示账号、文件名、最近修改时间和请求成功 / 失败数。详情中可分别查看原生 Codex 文件和独立 BPS 文件的元数据，以及 CPA 最近 20 个十分钟时间段的统计。请求统计来自 CPA 的运行时快照。

「详情 → BPS 调度」可修改独立 BPS 文件的 `priority` 和 `weight`。优先级越大越优先，缺省为 0。加权轮询时，权重决定同优先级账号的相对分配比例，缺省为 1。非正权重不参与加权选路，正权重上限为 1,000,000。输入框留空可清除对应字段。启停、同步目录和重新授权均保留已有 BPS 调度配置，原生 Codex 文件在插件页仅显示详情。

## 浏览器授权

在认证卡片选择「授权 → 浏览器授权」，在服务方页面确认，然后粘贴带有 `code` 和 `state` 的完整回调 URL。插件校验固定地址、一次性 state 和账号身份，用 S256 PKCE 交换授权码。会话最多保留 15 分钟，每次发起最多提交一次有效交换。

CPA 原生 Codex OAuth 的公开客户端注册了 `http://localhost:1455/auth/callback`。BPS 的 Excel 客户端使用另一个 Client ID，浏览器回调登记在 `https://bps.openai.com/basispoints/extension/…/auth/callback`，设备码使用自己的 HTTPS 交换回调。OAuth 回调按 Client ID 登记，CPA 的 localhost 地址不能替换到 BPS 流程。公开源码未提供 BPS 的固定 loopback 地址。手动流程取决于服务方是否将完整回调 URL 留在地址栏。如果页面继续跳转或省略参数，请改用设备码。服务方真实浏览器跳转待实测。 [CPA 和 BPS 回调来源](upstream.md#oauth-可行性)

两种授权都依赖内置 HTTPS Token 端点，核对客户端、账号、工作区、可用的用户声明和有效期。BPS Token 单独保存，原生 Codex Token 用于原生身份识别及所选账号的 Codex 目录。BPS 凭据到期须手动重新授权。

## 运行与排障

- OAuth、原生 Codex 模型发现和 WSS 依次采用 Codex 文件的 `proxy_url`、可选的 `bps-proxy-url` 或进程代理环境。指定 `bps-ca-file` 时仍校验 TLS 证书及主机。模型发现只向固定原生后端发送 Codex Token，HTTPS 重定向直接结束请求。
- 独立 BPS 记录由 CPA 的 `host.auth.save` 写入认证目录。CPA 以 `0600` 请求创建文件。绑定的原账号被删除后，执行器拒绝其新请求，管理列表读取会尝试清空孤立绑定。
- 插件页复用同源管理面板 v1.29.5 的已记住会话，手动管理密钥留在页面内存。反向代理应保留 `X-CPA-VERSION` 并保护管理路由。Cloudflare Access 检测到重定向后使用顶层页面恢复会话。
- BPS 请求返回 503 时，检查转发开关、账号启用状态、授权有效期和自动同步的模型目录。目录 401/403 时，在 CPA 确认该原生 Codex 登录有效。
- 如果 WebSocket 后续轮次收到 `bps_websocket_history_unavailable`，在现有连接上重发包含必要文本和工具结果的完整历史，移除无法转移的加密状态。新的 BPS 账号由宿主调度。
- 若保存后状态未变，检查 CPA 的插件热配置日志。无效配置会保留上一份有效运行配置。
