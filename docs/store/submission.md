# CLIProxyAPI Plugins Store 收录草稿

状态为未提交。正式 Release 和上游仓库中的可访问资产都是提交前提。

## PR 标题

Add CPA Codex BPS Bridge to the plugin registry

## PR 正文

CPA Codex BPS Bridge provides an independent native BPS Provider for CPA
v8.1.15. A dedicated caller key selects BPS for supported Codex model names.
It also includes management diagnostics, separate device OAuth binding and
text Responses and client function conversion. The upstream interface requires an approved
OAuth client, endpoint and account permission.

Repository and author metadata use the upstream project. The candidate
registry entry is in [registry.candidate.json](registry.candidate.json). When
submitting, append that entry to the official `registry.json` without
changing other entries. [Repository](https://github.com/Sh4peshifting/cpa-codex-bps-bridge)

### Evidence to include after authorization

- Actual `vX.Y.Z` tag and published Release URL.
- The corresponding `cpa-codex-bps-bridge_X.Y.Z_GOOS_GOARCH.zip` assets and `checksums.txt`.
- The CI run that verifies the asset names, version and checksum, plus a real CPA installation and loading result.
- Confirm the shipped platform list, supported features and service-side authorization requirements.
