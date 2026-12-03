# 验证与兼容性

| 目标 | 当前覆盖 |
| --- | --- |
| Linux amd64 | 官方 CPA v8.1.14 动态库加载、热配置、停用，原生 Responses 流经本地模拟 Codex 上游。已检查 Linux 安装包使用的 GLIBC 符号版本。 |
| Linux arm64、macOS amd64/arm64、Windows amd64/arm64 | 需要对应平台上的原生构建、加载和生命周期测试。当前发布矩阵只有 Linux amd64。 |
| 管理面板 v1.29.5 | Chromium 验证真实面板插件菜单、自动和手动登录、密钥错误与退出、桌面和移动端尺寸、明暗主题、分页与搜索，并通过原生配置弹窗验证分页设置热生效。 |
| Cloudflare Access | 浏览器测试模拟 HTML 登录页、HttpOnly 会话 Cookie 和跨源 302。真实 Access 部署尚未验证。 |
| CPA 早期及未来版本、no-plugin 构建 | 除 v8.1.14 外未声明兼容。注册检查原生 C ABI 1 和管理 schema 6 及以上，no-plugin 构建不能加载。 |

Responses 的协议转换和功能矩阵仍受宿主执行入口及 BPS 授权阻塞。当前测试只验证原生 HTTP Responses SSE 不受诊断插件影响。BPS 流式和非流式、WebSocket、工具、结构化输出、图片、跨轮次引用以及用量均未验证。

## 本地运行

```sh
go vet ./...
go test -race ./...
npm ci
npm run lint
npm test
npx playwright install chromium

python3 scripts/fetch_test_dependencies.py dist/test-host --panel
bash scripts/build-linux.sh dist/lib 0.0.1 dist/previous-lib
python3 scripts/package.py package --dir dist/release --version 0.0.1 \
  --platform linux/amd64 --library dist/lib/cpa-codex-bps-bridge.so
python3 scripts/package.py checksums --dir dist/release --version 0.0.1 --platform linux/amd64
python3 scripts/package.py verify --dir dist/release --version 0.0.1 --platform linux/amd64
go test ./integration -run '^TestStoreInstall$' -count=1 -args \
  -packages "$PWD/dist/release" -version 0.0.1 -install "$PWD/dist/installed"
python3 scripts/cpa_smoke.py --cpa dist/test-host/cli-proxy-api \
  --plugins dist/installed --version 0.0.1 --panel dist/test-host/management.html --browser
```

打包命令将产物写入新 ZIP，重跑时请使用新的输出目录。CI 另外构建模拟的 `0.0.0` 版本，使用官方插件商店 SDK 安装和更新，校验损坏哈希会被拒绝，再用真实宿主加载已安装版本。GitHub Release 元数据及下载在本地测试中使用替身，真实官方商店安装待发布后验证。

Release 流水线校验上传草稿中的资产与本地验证结果完全相同，再公开发布。发布步骤失败可能保留未公开的草稿。排查其资产及校验结果后再决定如何重试。流水线不会自动覆盖已有 Release。

## 2026-12-04 开发验证

| 阶段 | 提交 | 通过的检查 |
| --- | --- | --- |
| 上游核对 | `8111096` | 比对 v8.1.14 正式 Release、ABI、模型路由、认证选取和面板源码。 |
| 原生管理能力 | `0791474` | Go 单元测试、并发运行配置检查、分页边界及管理响应脱敏。 |
| 管理页面 | `671287c` | Node 存储契约测试、Chromium 浏览器测试及官方宿主加载。 |
| 打包和流水线 | `c21cee0` | actionlint，manylinux2014 本地构建，官方商店 SDK 验证 ZIP、校验和、模拟安装与升级。真实 v8.1.14 加载升级后的库。 |

本地验证包 `cpa-codex-bps-bridge_0.0.1_linux_amd64.zip` 的 SHA-256 为
`67707395cf530b27d901c24f89d790a7dffb55c2ce1c1c44b61a410d3cf53388`。
它是模拟发布验证产物。公开发布流程需要最终 tag 和 GitHub 上的发布权限。
