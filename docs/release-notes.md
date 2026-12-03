# CPA Codex BPS Bridge

This version provides read-only Codex account diagnostics for CLIProxyAPI. It
includes server-side search and pagination, native management authentication,
and a same-origin resource page in Management Center.

- Tested host and panel are CLIProxyAPI v8.1.14 and Management Center v1.29.5.
- Linux and Windows support amd64 and arm64. The root-level plugin library
  is `cpa-codex-bps-bridge.so` on Linux and `cpa-codex-bps-bridge.dll` on
  Windows. Each bundle also includes LICENSE and NOTICE. Check the archive
  against `checksums.txt`.
- BPS requests and OAuth are unavailable. This version does not register
  a model, provider, scheduler or request interceptor.
- See [installation, upgrade, and removal](https://github.com/Sh4peshifting/cpa-codex-bps-bridge/blob/HEAD/docs/operations.md).
