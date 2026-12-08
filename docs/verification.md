# 验证与兼容性

本轮基线为 CPA **v8.1.18**、Go **1.26.10** 和 Management Center **v1.29.5**。

| 目标 | 本轮验证 |
| --- | --- |
| Linux amd64 | 下载并核对官方宿主与面板。构建原生动态库，验证加载、卸载、配置热生效、原生路径和 BPS 隔离。 |
| 模拟 OAuth / BPS / 原生目录 | 使用本地 TLS 测试上游及仅允许固定域名的 CONNECT 代理，生产 OAuth 和目录地址保持原样。核对设备码、PKCE、浏览器回调 state 和单次交换、身份和工作区错误、自动模型发现与映射。无需手动触发即可在授权后得到目录。 |
| BPS 认证调度 | 预置文件内的字符串优先级和整数权重，验证停用和重新启用保留原值。也覆盖编辑、清除与范围验证，以及实际生成后的宿主请求统计。 |
| Responses / Chat Completions | HTTP SSE 与 JSON、Chat 流式与非流式、串行函数和 Custom 工具、HTTPS 图片、加密推理、结构化输出、WS 握手重试、取消和解绑。 |
| Responses WebSocket 换号 | 首轮结束后停用第一账号并启用第二账号，同一连接发出 `previous_response_id` 续接。第二账号收到 CPA 展开的第一轮文本。Go 回归测试覆盖拒绝将加密历史交给其他账号。 |
| 管理 UI | Playwright 在实际宿主和官方面板中验证七个场景，包括手动及同源登录、账号分页、三套主题、桌面和移动端尺寸、Access 模拟跳转、授权弹窗、回调错误提示、密钥持久化和复制、模型与配置独立页面、认证详情、请求统计和调度编辑。 |
| Linux arm64、macOS、Windows | 保留现有发布验证矩阵。本轮本地验证限 Linux amd64。 |
| 真实上游 | 真实 BPS OAuth、生成、原生 Codex 模型目录供应及 Cloudflare Access 待授权环境验证。浏览器 HTTPS 回调是否保留完整地址以服务方实际跳转为准。 |

## 本地运行

```sh
go vet ./...
go test -race ./...
npm ci
npm run lint
npm test
npx playwright install chromium

python3 scripts/fetch_test_dependencies.py dist/test-host --panel
python3 scripts/test_platform.py --dir dist/check --version 0.1.0 --cpa dist/test-host/cli-proxy-api --panel dist/test-host/management.html
```

可用 `CPA_TEST_CHROMIUM` 指定已安装的 Chromium。Linux 发布构建需要 Docker 以复现 manylinux2014 和 GLIBC 2.17 基线。普通 push 只触发 CI 验证，正式 tag 才触发发布。 [客户端兼容范围](../README.md#客户端兼容性)
