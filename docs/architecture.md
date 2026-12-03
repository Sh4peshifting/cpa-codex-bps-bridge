# 架构与路由可行性

## v8.1.14 的调用顺序

1. HTTP Responses 请求先经原生接入和模型路由处理。`ModelRouter` 的输入明确属于 provider/auth 选择之前。目标为 `self` 或 `executor` 时，流式处理直接进入插件执行路径。目标为 `provider` 时，进入该 provider 的认证管理器。参见 [模型路由](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/sdk/api/handlers/handlers_routing.go#L421) 与 [流式入口](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/sdk/api/handlers/handlers_stream.go#L378)。
2. 认证管理器结合模型、账号可用性、优先级和亲和性选出账号及执行器。`Scheduler` 只能选择候选认证或弃权。`SchedulerContinuity` 提供等待决定。两者都不返回执行器替换。参见 [SDK 类型](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/sdk/pluginapi/types.go#L592) 与 [执行管理器](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/sdk/cliproxy/auth/conductor_execution.go#L2619)。
3. 选中账号后，宿主调用 after-auth 拦截器，然后调用已经选中的执行器。拦截器可改写路径、请求头和正文，或终止请求。结果结构没有替换执行器或返回真实流的字段。终止并附带正文只能返回即时响应。参见 [拦截器结果](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/sdk/pluginapi/types.go#L1577)、[适配器](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/sdk/api/handlers/handlers_interceptors.go#L640) 与 [流式执行](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/sdk/cliproxy/auth/conductor_stream.go#L686)。

插件可注册独立 Provider，但其凭据池和模型路由属于该 Provider，无法实现「先选原生 Codex 账号，再看该账号的 BPS 开关」。原生执行器优先。Home 工作模式允许向明确选择的插件执行器提供指定 provider 的已选账号，这个能力不能替代普通 CPA 自托管模式下的 after-auth 切换。另行调用 `host.model.execute_stream` 会重新进入执行流程，也无法给原来选中的执行器换路。参见 [注册适配器](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/internal/pluginhost/adapters_executors.go#L134)、[Home 执行器解析](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/internal/pluginhost/executor_route.go) 与 [宿主模型回调](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.14/sdk/pluginapi/types.go#L1012)。

## 此阶段的插件能力

插件声明管理 API 和资源菜单。诊断页列出本机 Codex 认证文件和宿主状态，服务端搜索、筛选、稳定排序及分页，共享 CPA 管理鉴权。请求路径无需安装插件即可保持原生行为。插件没有注册模型、执行器、调度器或拦截器。

`host.auth.list` 不支持分页参数。插件从宿主取得认证摘要，在服务端投影筛选并返回一页，不读取认证 JSON。宿主内部仍枚举本机记录，浏览器一次只收到当前页。列表不会返回 Token、邮箱、账号 ID、原错误详情或绝对路径。

## 上游接口草案

为本地认证管理器增加可选的「已选凭据执行器」扩展点。先完成原生账号与模型选择，在开放上游连接前向插件传入不可变的认证句柄、provider、已解析模型及请求上下文。宿主使用显式能力位协商，插件返回「弃权」或「接管」。接管后的流生命周期由宿主负责。

- 执行保留选中账号，维持代理与 TLS 策略、取消、会话隔离、请求日志、限流以及真实用量归因。插件只需要认证句柄和网络策略，宿主不向插件传入原生 OAuth Token。
- 接管后，即使出错也结束当前 BPS 请求。插件可以携带真实状态和 Retry-After。BPS 的失效、冷却和重试状态归属于独立凭据，不能修改原生账号的可用性、刷新状态或限额。有上游副作用或已有输出后禁止重放。
- 宿主需提供经策略约束的 WebSocket 传输，或提供保留账号代理及 TLS 策略的连接原语，并定义流的关闭和取消协议。初次扩展只覆盖 HTTP Responses SSE，独立验证其他入口。
- 上游 PR 测试应固定三类行为，覆盖弃权后原生结果一致、接管后没有原生重试或降级，以及关闭插件或无能力协商时只运行原生路径。还需覆盖亲和性、代理、关闭竞态和 BPS 失败对 Codex 状态的隔离。

BPS 授权需要独立的服务方许可和身份验证。确认后可在单独凭据存储中以宿主认证记录及经验证的账号、用户和工作区绑定，并在删除或解绑时核对清理。端到端协议及兼容性测试需针对获准的接口合同编写。
