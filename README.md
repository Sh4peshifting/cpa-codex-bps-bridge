# CPA Codex BPS Bridge

CLIProxyAPI 原生插件。在同一个 CPA 地址上，用专用 Bearer Key 将 HTTP Responses 请求送到独立 BPS Provider，客户端保留原来的 Codex 模型名。普通 CPA Key 使用原生路由。BPS 账号由 CPA 在独立凭据池中调度。

## 配置与使用

1. 在支持动态插件的 CLIProxyAPI v8.1.15 中安装插件，然后打开管理面板的 **CPA Codex BPS Bridge** 菜单。首次进入会展开设置。
2. 选择设备码预设或自定义，填入服务方批准的参数和原模型名。生成并复制专用 CPA Key，点击「保存并验证生效」。CPA 只保存 Key 的 SHA-256 摘要。商店安装后的首次授权和调用可全程在页面完成。
3. 为对应的 Codex 文件授权并启用。插件验证 JWT 签名或查询受信任的 Introspection 端点，并核对账号、用户和工作区。验证成功后保存独立 BPS 凭据。
4. 用页面的「测试 BPS 调用」发出 SSE 请求。也可从客户端继续调用 `POST /v1/responses`，使用原模型名和专用 Bearer Key。

内置预设提供协议模板。服务方批准的客户端、端点、验证信任配置及模型清单需由管理员提供。部署需要服务方许可。真实 BPS 授权和生成需另行验证。 [运维与兼容性](docs/operations.md) · [可选的 YAML 配置示例](config.example.yaml)

当前支持 HTTP Responses 的流式 SSE、非流式 JSON、文本及函数结果的完整历史、instructions、reasoning effort 和单次客户端函数调用。支持请求 `include: ["reasoning.encrypted_content"]`，客户端仅在上游实际返回时收到该字段。托管工具、并行工具、图片、结构化输出、客户端 WebSocket 和跨请求引用会明确拒绝。 [架构](docs/architecture.md)

## 构建

需要 Go 1.26.10 和 C 编译器。页面资源嵌入库内。

```sh
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o dist/cpa-codex-bps-bridge.so ./cmd/bridge
```

Linux 发布构建使用 manylinux2014 工具链。各平台的宿主实测状态见 [验证与兼容性](docs/verification.md)。正式发布由通过验证的 `vX.Y.Z` tag 触发，产生平台 ZIP 和 `checksums.txt`。 [插件源草稿](docs/store/submission.md)

本项目使用 MIT 许可。 [LICENSE](LICENSE) · [NOTICE](NOTICE) · [上游源码与版本](docs/upstream.md)
