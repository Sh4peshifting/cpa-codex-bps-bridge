# CPA Codex BPS Bridge

CLIProxyAPI 原生插件。在同一个 CPA 地址上，用专用 Bearer Key 将 HTTP Responses 请求送到独立 BPS Provider，客户端保留原来的 Codex 模型名。普通 CPA Key 使用原生路由。BPS 账号由 CPA 在独立凭据池中调度。

## 配置与使用

1. 在支持动态插件的 CLIProxyAPI v8.1.15 中安装插件，然后打开管理面板的 **CPA Codex BPS Bridge** 菜单。选择已有 Codex 账号，发起设备码授权并在服务方页面确认。
2. 授权验证成功后，在「配置 BPS 转发」中生成并复制专用 CPA Key，选择获准模型。点击「保存并启用转发」。CPA 只保存 Key 的 SHA-256 摘要，并在热加载生效后启用选中账号。
3. 用页面的「测试 BPS 调用」发出 SSE 请求。收到非空文本和成功完成事件后，页面显示测试完成。客户端也可通过原模型名和专用 Bearer Key 调用 `POST /v1/responses`。

当前随安装包提供的是协议模板。开箱授权仍缺少本插件获准的客户端及端点、Issuer、Audience、JWKS 和真实上游验收。有获准参数的部署可在「高级设置 / 自定义 OAuth」保存授权配置，再从账号列表开始。 [参数来源与缺项](docs/upstream.md) · [运维说明](docs/operations.md)

当前支持 HTTP Responses 的流式 SSE、非流式 JSON、文本及函数结果的完整历史、instructions、reasoning effort 和单次客户端函数调用。支持请求 `include: ["reasoning.encrypted_content"]`，客户端仅在上游实际返回时收到该字段。托管工具、并行工具、图片、结构化输出、客户端 WebSocket 和跨请求引用会明确拒绝。 [架构](docs/architecture.md)

## 构建

需要 Go 1.26.10 和 C 编译器。页面资源嵌入库内。

```sh
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o dist/cpa-codex-bps-bridge.so ./cmd/bridge
```

Linux 发布构建使用 manylinux2014 工具链。各平台的宿主实测状态见 [验证与兼容性](docs/verification.md)。正式发布由通过验证的 `vX.Y.Z` tag 触发，产生平台 ZIP 和 `checksums.txt`。 [插件源草稿](docs/store/submission.md)

本项目使用 MIT 许可。 [LICENSE](LICENSE) · [NOTICE](NOTICE) · [上游源码与版本](docs/upstream.md)
