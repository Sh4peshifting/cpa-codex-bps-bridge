# 架构与路由

## 独立 BPS Provider

在 CLIProxyAPI v8.1.18 中，`ModelRouter` 在选定认证账号之前运行。选中账号后的拦截器不提供替换执行器的返回值。本项目使用独立 `cpa-bps` Provider，由专用 CPA Key 在选择账号前确定路径。 [CPA 模型路由源码](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.18/sdk/api/handlers/handlers_routing.go#L420) · [注册与拦截接口](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.18/sdk/pluginapi/types.go#L1580)

1. 客户端可以使用 HTTP Responses、Responses WebSocket 或 HTTP Chat Completions。插件校验专用 Bearer Key 的 SHA-256 摘要，经由 CPA 前端鉴权取得不透明调用方身份。普通 Key 由宿主鉴权。
2. 路由器仅为专用身份选择 `cpa-bps` Provider，并把请求锁定到该 Provider 公布的内部模型标识。前置拦截器验证模型、身份及最终路线。若 CPA 因 Provider 暂不可用而尝试解析为同名的原生模型，前置拦截器结束请求。
3. CPA 在独立的 BPS 凭据池中选取凭据。执行器再次核对身份、模型、配置及 Codex 文件绑定，并使用独立 BPS Token 与上游建立 WebSocket。模型映射在选路前转换为内部目标 ID，并在执行器内按所选账号再次核对。
4. 官方宿主回调承载 SSE、取消及配置生命周期。插件实例最多持有 64 个执行槽，每秒允许 8 次连接启动，瞬时突发上限为 2 次。只对 502、503、504 或特定连接中断进行最多两次握手重试。写入生成帧后不重试。模型、状态及可用的用量字段来自上游响应。

BPS 开关和账号开关默认关闭。已选择 BPS 的请求在开关关闭、授权缺失或模型不可用时明确失败。既有原生 Codex Key 和认证文件继续使用原生执行器。

## 授权与凭据

设备码与粘贴浏览器回调使用固定的 BPS OAuth Client ID 和地址。Token 从内置端点直接交换，登录流程对照 CPA 原生账号记录核对客户端、账号、工作区、可用的用户身份及过期时间。通过后经宿主认证回调保存独立凭据。授权成功后账号默认停用。

模型同步在插件启动、BPS 授权完成以及周期检查时触发，使用已绑定账号的原生 OAuth Access Token 查询固定的 Codex 模型目录。后台任务在宿主 quiesce 时取消并等待退出。候选随 BPS 凭据持久化，CPA 为该账号登记 `cpa-bps/<上游模型>`。普通目录隐藏内部模型标识。专用密钥获得 BPS 模型和别名，并支持原生 Codex 的 `client_version` 目录格式。模型映射和推理强度映射通过 CPA 的原生管理配置热生效。插件的凭据写入保留 `priority` 和 `weight` 的原始 JSON 值。更新 BPS 调度时通过宿主认证回调保存文件，CPA 应用新调度参数。

## 协议适配

- CPA 在同一 Responses WebSocket 内处理续接并展开历史。插件验证已建立的连接和调用方，每轮使用 CPA 调度的独立凭据。加密 reasoning 和 compaction 通过有界的会话内指纹索引绑定到生成它们的账号。切换到其他账号时可继续发送完整文本和工具历史。连接记录闲置一小时后过期。上游仍是每轮独立 WSS，已发送的生成帧保持一次投递。
- Chat Completions 请求转换为同一 Responses 校验路径，响应交由 CPA 的 Codex → Chat 转换器处理。Chat 支持一个 choice 和串行函数，更多选项应改用支持对应语义的 Provider。
- BPS 的 `run_officejs` 承载客户端工具。函数用 JSON 信封传递声明的名称和 JSON 对象参数。Custom 工具用约定的 summary 标记和原始文本。命名空间限定目录中的工具名称。插件先校验终止事件中的完整工具调用，再发送 SSE 工具事件。支持显式要求工具或选择已声明的名称。后续历史须包含原调用和相同 `call_id` 的对应文本结果。每轮最多发出一个工具调用，工具由客户端执行。Custom grammar 用于描述输入格式。
- 用户消息可包含带 `detail` 的 HTTPS 图片地址。插件直接把 URL 交给 BPS。Responses 加密历史接受上游提供的 `reasoning.encrypted_content`，作为不透明数据传递。允许显式设置正数的 compaction 阈值。按调用方和账号为任务及轮次派生稳定标识，并统计当前轮次的串行工具结果。
- `json_object` 校验结果是否为单个 JSON 对象。`json_schema` 进一步使用本地编译的 schema 校验，支持文档内引用。流式事件在完整响应和各文本表示一致并通过校验后发送。无效结果返回 502。

## macOS 加载

基线故障堆栈显示，两个 Go 运行时在同一线程经过 C ABI 直接交叉进入时，插件的栈扩展遇到了来自宿主映像的返回地址。macOS 的 Go 运行时使用固定的线程本地槽读取当前 goroutine。动态库由纯 C 接进入口转发 Go RPC，并在未携带另一个 Go 运行时状态的 C 线程上执行回调。宿主仍提供原有 ABI，按原分配方释放缓冲区。兼容性以对应平台的真实宿主结果为准。 [原始失败日志](https://github.com/bul1horn/cpa-codex-bps-bridge/actions/runs/47189795941/job/144551798868) · [Go AMD64 回调](https://github.com/golang/go/blob/go1.26.10/src/runtime/asm_amd64.s#L1063) · [Go ARM64 TLS](https://github.com/golang/go/blob/go1.26.10/src/runtime/tls_arm64.s#L22)
