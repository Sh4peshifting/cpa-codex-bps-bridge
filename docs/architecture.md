# 架构与路由

## 独立 BPS Provider

在 CLIProxyAPI v8.1.15 中，`ModelRouter` 在选定认证账号之前运行。选中账号后的拦截器不提供替换执行器的返回值。本项目使用独立 `cpa-bps` Provider，由专用 CPA Key 在选择账号前确定路径。 [CPA 模型路由源码](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.15/sdk/api/handlers/handlers_routing.go#L420) · [注册与拦截接口](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.15/sdk/pluginapi/types.go#L1580)

1. 客户端照常发送 `POST /v1/responses` 以及原模型名。插件校验专用 Bearer Key 的 SHA-256 摘要，经由 CPA 前端鉴权取得不透明调用方身份。普通 Key 由宿主鉴权。
2. 路由器仅为专用身份选择 `cpa-bps` Provider，并把请求锁定到该 Provider 公布的内部模型标识。前置拦截器验证模型、身份及最终路线。若 CPA 因 Provider 暂不可用而尝试解析为同名的原生模型，前置拦截器结束请求。
3. CPA 在独立的 BPS 凭据池中选取凭据。执行器再次核对身份、模型、配置及 Codex 文件绑定，并使用独立 BPS Token 与上游建立 WebSocket。模型值以客户端请求原样发送。
4. 官方宿主回调承载 SSE、取消及配置生命周期。一次请求在写入上游后最多执行一次。模型、状态及可用的用量字段来自上游响应。

BPS 开关和账号开关默认关闭。已选择 BPS 的请求在开关关闭、授权缺失或模型不可用时明确失败。既有原生 Codex Key 和认证文件继续使用原生执行器。

## 授权与凭据

设备码入口只要求 OAuth 策略完整、所选 Codex 文件可用。默认预设使用固定 HTTPS 端点完成 PKCE 交换，按 Codex-Manager 的规则读取返回的凭据声明并与所选账号比对。自定义集成可选择签名 JWT 或 Introspection。检查通过后，插件将独立 BPS 认证记录存入宿主管理的认证目录。绑定和重新授权后默认停用该账号。

转发要求专用 Key 摘要、模型和获准的 WebSocket 地址。Key 和模型设置可以在授权之后保存，凭据继续使用原来的验证策略。第一次启用时，插件将尚未指定的转发地址写入凭据。已经绑定的地址或 Token 验证策略变更时，需要重新授权。执行器再次校验凭据的转发地址。

## 客户端函数

插件用 BPS `run_officejs` 的 JSON 信封承载单次客户端函数调用。只向客户端返回完整的 JSON 对象参数以及当前请求中声明的函数。SSE 增量等到完整参数通过校验后一并发送。后续请求要发送完整历史，包含原 `function_call` 和使用同一个 `call_id` 的文本 `function_call_output`。插件据此重建上游历史，函数由客户端执行。

## macOS 加载

基线故障堆栈显示，两个 Go 运行时在同一线程经过 C ABI 直接交叉进入时，插件的栈扩展遇到了来自宿主映像的返回地址。macOS 的 Go 运行时使用固定的线程本地槽读取当前 goroutine。动态库由纯 C 接进入口转发 Go RPC，并在未携带另一个 Go 运行时状态的 C 线程上执行回调。宿主仍提供原有 ABI，按原分配方释放缓冲区。兼容性以对应平台的真实宿主结果为准。 [原始失败日志](https://github.com/bul1horn/cpa-codex-bps-bridge/actions/runs/47189795941/job/144551798868) · [Go AMD64 回调](https://github.com/golang/go/blob/go1.26.10/src/runtime/asm_amd64.s#L1063) · [Go ARM64 TLS](https://github.com/golang/go/blob/go1.26.10/src/runtime/tls_arm64.s#L22)
