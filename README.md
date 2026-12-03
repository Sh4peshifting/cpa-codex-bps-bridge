# CPA Codex BPS Bridge

这是一个使用 CLIProxyAPI 原生 C ABI 的 Go 动态库插件。当前阶段提供 **Codex 认证文件诊断**，支持官方管理面板、宿主管理鉴权、服务端搜索与分页，以及配置热更新。

**BPS 转换尚不可用。** CLIProxyAPI v8.1.14 的本地认证管理器缺少选中原生 Codex 账号后接管执行的扩展点。独立 BPS OAuth 还需要服务方许可及可验证的身份接口。当前插件不接入模型请求，不读取认证 JSON，不保存 BPS 凭据。上游调用顺序、替代方案和接口草案见 [架构](docs/architecture.md)。

## 使用

- 已在带原生插件支持的 CLIProxyAPI **v8.1.14** 上验证 **Linux 和 Windows 的 amd64、arm64**，浏览器测试使用管理面板 **v1.29.5**。Linux 发布构建使用 manylinux2014 工具链，并检查 GLIBC 版本要求不高于 2.17。
- 需要本地安装时，从源码构建库，放到 CPA 配置的插件目录，并将 [配置示例](config.example.yaml) 合并到现有 YAML。打开管理面板，在侧边栏选择 **CPA Codex BPS Bridge**。
- 如果当前同源 CPA 面板启用了「记住密码」，插件会验证面板保存的登录信息。否则在插件页输入当前 CPA 管理密钥。密钥验证、Access 登录和 Codex 账号状态是不同的状态。
- 在原生插件配置弹窗中可设置 `page-size`。默认 20，范围 1 至 100，下一次列表请求生效。宿主的 `plugins.enabled` 和 `plugins.configs.cpa-codex-bps-bridge.enabled` 控制动态库加载。
- Access 代理应按同一站点保护管理面板、`/v0/resource/plugins/` 和 `/v0/management/`。看到 Access 登录提示时，使用页面的「重新登录 Cloudflare Access」按钮恢复顶层浏览会话。

## 从源码构建

需要 Go 1.26.10 和 C 编译器。JavaScript 和 CSS 直接嵌入，部署不需 Node.js 或额外服务。

```sh
mkdir -p dist
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared \
  -o dist/cpa-codex-bps-bridge.so ./cmd/bridge
```

本机构建的 GLIBC 要求取决于本地工具链。复现 Linux 发布构建、打包或运行真实宿主测试，见 [验证与兼容性](docs/verification.md)。安装、升级、卸载、凭据安全和排查见 [运维指南](docs/operations.md)。

## 版本及插件源

GitHub Actions 对普通 push 和 PR 执行验证。正式 `vX.Y.Z` tag 在通过全部构建和验证后才发布 Release，并提供 ZIP 和 `checksums.txt`。当前提交交付源码和流水线，正式 Release 与官方插件源收录仍待完成。候选条目及草稿见 [收录材料](docs/store/submission.md)。

本项目使用 MIT 许可。参见 [LICENSE](LICENSE)、[NOTICE](NOTICE) 和 [上游基线](docs/upstream.md)。
