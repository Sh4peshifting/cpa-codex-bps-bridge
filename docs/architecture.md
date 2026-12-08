# 架构与路由

## 独立 BPS Provider

在 CLIProxyAPI v8.1.15 中，`ModelRouter` 在选定认证账号之前运行。选中账号后的拦截器不提供替换执行器的返回值。本项目使用独立 `cpa-bps` Provider，由专用 CPA Key 在选择账号前确定路径。 [CPA 模型路由源码](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.15/sdk/api/handlers/handlers_routing.go#L420) · [注册与拦截接口](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.15/sdk/pluginapi/types.go#L1580)

1. 客户端可以使用 HTTP Responses、Responses WebSocket 或 HTTP Chat Completions，并保留原模型名。插件校验专用 Bearer Key 的 SHA-256 摘要，经由 CPA 前端鉴权取得不透明调用方身份。普通 Key 由宿主鉴权。
2. 路由器仅为专用身份选择 `cpa-bps` Provider，并把请求锁定到该 Provider 公布的内部模型标识。前置拦截器验证模型、身份及最终路线。若 CPA 因 Provider 暂不可用而尝试解析为同名的原生模型，前置拦截器结束请求。
3. CPA 在独立的 BPS 凭据池中选取凭据。执行器再次核对身份、模型、配置及 Codex 文件绑定，并使用独立 BPS Token 与上游建立 WebSocket。模型值以客户端请求原样发送。
4. 官方宿主回调承载 SSE、取消及配置生命周期。插件实例最多持有 64 个执行槽，每秒允许 8 次连接启动，瞬时突发上限为 2 次。只对 502、503、504 或特定连接中断进行最多两次握手重试。写入生成帧后不重试。模型、状态及可用的用量字段来自上游响应。

BPS 开关和账号开关默认关闭。已选择 BPS 的请求在开关关闭、授权缺失或模型不可用时明确失败。既有原生 Codex Key 和认证文件继续使用原生执行器。

## 授权与凭据

设备码入口只要求 OAuth 策略完整、所选 Codex 文件可用。默认预设使用固定 HTTPS 端点完成 PKCE 交换，按 Codex-Manager 的规则读取返回的凭据声明并与所选账号比对。自定义集成可选择签名 JWT 或 Introspection。检查通过后，插件将独立 BPS 认证记录存入宿主管理的认证目录。绑定和重新授权后默认停用该账号。

转发要求专用 Key 摘要、模型和获准的 WebSocket 地址。Key 和模型设置可以在授权之后保存，凭据继续使用原来的验证策略。第一次启用时，插件将尚未指定的转发地址写入凭据。已经绑定的地址或 Token 验证策略变更时，需要重新授权。执行器再次校验凭据的转发地址。

## 协议适配

- CPA 的 Responses WebSocket 在同一连接内处理会话续接并展开历史。插件按连接记录首轮选中的已授权账号。若 CPA 在后续轮次改选账号，插件在发送前结束该轮，请求方需新建连接。连接记录闲置一小时后过期。HTTP 请求可以直接提供完整历史。
- Chat Completions 请求转换为同一 Responses 校验路径，响应交由 CPA 的 Codex → Chat 转换器处理。Chat 支持一个 choice 和串行函数，更多选项应改用支持对应语义的 Provider。
- BPS 的 `run_officejs` 承载客户端工具。函数用 JSON 信封传递声明的名称和 JSON 对象参数。Custom 工具用约定的 summary 标记和原始文本。命名空间限定目录中的工具名称。插件校验完整调用后才发送 SSE 工具事件。后续历史须包含原调用和相同 `call_id` 的对应文本结果。每轮最多发出一个工具调用，工具由客户端执行。Custom grammar 用于描述输入格式。
- 用户消息可包含带 `detail` 的 HTTPS 图片地址。插件直接把 URL 交给 BPS。Responses 加密历史接受上游提供的 `reasoning.encrypted_content`，作为不透明数据传递。
- `json_object` 校验结果是否为单个 JSON 对象。`json_schema` 进一步使用本地编译的 schema 校验，支持文档内引用。流式事件在完整响应和各文本表示一致并通过校验后发送。无效结果返回 502。

## macOS 加载

基线故障堆栈显示，两个 Go 运行时在同一线程经过 C ABI 直接交叉进入时，插件的栈扩展遇到了来自宿主映像的返回地址。macOS 的 Go 运行时使用固定的线程本地槽读取当前 goroutine。动态库由纯 C 接进入口转发 Go RPC，并在未携带另一个 Go 运行时状态的 C 线程上执行回调。宿主仍提供原有 ABI，按原分配方释放缓冲区。兼容性以对应平台的真实宿主结果为准。 [原始失败日志](https://github.com/bul1horn/cpa-codex-bps-bridge/actions/runs/47189795941/job/144551798868) · [Go AMD64 回调](https://github.com/golang/go/blob/go1.26.10/src/runtime/asm_amd64.s#L1063) · [Go ARM64 TLS](https://github.com/golang/go/blob/go1.26.10/src/runtime/tls_arm64.s#L22)
