# CPA Codex BPS Bridge

CLIProxyAPI 原生插件。在同一个 CPA 地址上，用专用 Bearer Key 将 Responses 和 Chat Completions 请求送到独立 BPS Provider，客户端保留原来的 Codex 模型名。普通 CPA Key 使用原生路由。BPS 账号由 CPA 在独立凭据池中调度。

## 配置与使用

1. 在支持动态插件的 CLIProxyAPI v8.1.15 中安装插件，然后打开管理面板的 **CPA Codex BPS Bridge** 菜单。选择已有 Codex 账号，发起设备码授权并在服务方页面确认。
2. 授权验证成功后，在「配置 BPS 转发」中生成并复制专用 CPA Key，选择获准模型。点击「保存并启用转发」。CPA 只保存 Key 的 SHA-256 摘要，并在热加载生效后启用选中账号。
3. 用页面的「测试 BPS 调用」发出 SSE 请求。收到非空文本和成功完成事件后，页面显示测试完成。客户端也可通过原模型名和专用 Bearer Key 调用 `POST /v1/responses`。

新安装自动使用内置的 **Codex-Manager / BPS 默认配置**。它通过固定的 HTTPS 端点交换设备码 Token，按 Codex-Manager 的规则比对客户端、账号、可用的用户身份及有效期。默认流程无需填写 OAuth、Issuer、Audience、JWKS 或 WSS。已有自定义签名 JWT 或 Introspection 配置可继续使用。 [配置来源](docs/upstream.md) · [运维说明](docs/operations.md)

## 客户端兼容性

| 入口 | 支持范围 |
| --- | --- |
| `POST /v1/responses` | SSE 和非流式 JSON。支持完整消息历史、HTTPS 图片 URL、`reasoning_effort`、客户端函数、`custom` 和命名空间工具。每轮最多发出一个客户端工具调用。 |
| `GET /v1/responses`（WebSocket） | 复用 CPA 的 Responses WebSocket。CPA 在同一连接内展开 `previous_response_id`，插件将展开后的历史发给 BPS。 |
| `POST /v1/chat/completions` | 流式与非流式文本、HTTPS 图片、串行客户端函数及函数结果。复用 CPA 的 Codex 到 Chat 响应转换。 |
| 结构化输出 | Responses 的 `text.format` 和 Chat 的 `response_format` 支持 `json_object` 和 `json_schema`。插件先缓冲事件，等完整结果通过本地校验后再发送。不能与本轮工具调用组合。 |

`include: ["reasoning.encrypted_content"]` 返回上游实际提供的加密内容。后续请求可原样传回带 `encrypted_content` 的 `reasoning` 项。图片由上游读取 HTTPS 地址。HTTP 续接 ID、跨连接引用、图片内联数据、文件 ID、并行工具和托管工具不受支持。 [架构与协议](docs/architecture.md)

自定义 OAuth 也可使用普通浏览器授权。先为自己的 OAuth 客户端注册 CPA 的同源 HTTPS 回调，随后在高级设置填写授权端点和回调地址。默认配置继续提供设备码授权。 [浏览器授权配置](docs/operations.md#浏览器授权)

Linux amd64 上使用 CPA v8.1.15、实际安装包和本地 OAuth/WSS 服务验证了上述流程。普通 CPA Key 的同名模型请求仍走原生 Codex。真实 BPS 未参与测试。 [验证记录](docs/verification.md)

## 构建

需要 Go 1.26.10 和 C 编译器。页面资源嵌入库内。

```sh
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o dist/cpa-codex-bps-bridge.so ./cmd/bridge
```

Linux 发布构建使用 manylinux2014 工具链。各平台的宿主实测状态见 [验证与兼容性](docs/verification.md)。正式发布由通过验证的 `vX.Y.Z` tag 触发，产生平台 ZIP 和 `checksums.txt`。 [插件源草稿](docs/store/submission.md)

本项目使用 MIT 许可。 [LICENSE](LICENSE) · [NOTICE](NOTICE) · [上游源码与版本](docs/upstream.md)
