# CPA Codex BPS Bridge

CLIProxyAPI 原生插件。在同一个 CPA 地址上，用专用 Bearer Key 将 HTTP Responses 请求送到独立 BPS Provider，客户端保留原来的 Codex 模型名。普通 CPA Key 使用原生路由。BPS 账号由 CPA 在独立凭据池中调度。

## 配置与使用

1. 使用支持动态插件的 CLIProxyAPI v8.1.15，将插件库放入宿主的插件目录，再合并 [配置示例](config.example.yaml)。
2. 为 BPS 生成一个独立的高熵 CPA 调用 Key，将其 SHA-256 十六进制摘要填入 `bps-key-sha256`。配置服务方批准的 OAuth 客户端、设备与 Token 端点、身份验证端点、BPS WebSocket 地址和允许使用的原模型名。专用 Key 只用于插件鉴权，务必与普通 CPA Key 分开配置。
3. 在管理面板的 **CPA Codex BPS Bridge** 菜单中为相应 Codex 账号完成独立 BPS 设备码授权。插件核对账号、用户和工作区，将 BPS 凭据写入单独的宿主认证文件。授权完成后单独启用该账号，再通过插件配置开启 `bps-enabled`。
4. 客户端继续调用现有 `POST /v1/responses`，请求的 `model` 保持原值，将客户端 Bearer Key 换成专用 BPS Key。BPS 请求在关闭、过期、模型不可用或上游失败时返回错误。

当前支持 HTTP Responses 的流式 SSE、非流式 JSON、完整历史、instructions、指定 reasoning effort，以及由客户端执行的单次函数调用和文本结果回传。托管工具、并行工具、图片、结构化输出、客户端 WebSocket 和跨请求引用会明确拒绝。部署需要服务方对客户端、接口和账号用法的许可。真实 BPS 授权和生成需另行验证。 [运维与兼容性](docs/operations.md) · [架构](docs/architecture.md)

## 构建

需要 Go 1.26.10 和 C 编译器。页面资源嵌入库内。

```sh
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o dist/cpa-codex-bps-bridge.so ./cmd/bridge
```

Linux 发布构建使用 manylinux2014 工具链。各平台的宿主实测状态见 [验证与兼容性](docs/verification.md)。正式发布由通过验证的 `vX.Y.Z` tag 触发，产生平台 ZIP 和 `checksums.txt`。 [插件源草稿](docs/store/submission.md)

本项目使用 MIT 许可。 [LICENSE](LICENSE) · [NOTICE](NOTICE) · [上游源码与版本](docs/upstream.md)
