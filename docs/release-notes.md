# CPA Codex BPS Bridge

This version adds an independent BPS provider for CLIProxyAPI v8.1.15. The
dedicated CPA caller key selects BPS for supported model names. Existing
Codex model names are accepted for HTTP Responses requests.

- Includes independent device authorization, identity binding, text Responses
  and client function calls with text results over an approved BPS WebSocket transport.
- Tested with mock OAuth and WebSocket services. Live upstream access
  requires a service-approved client, endpoint and account permissions.
- Native packages include the plugin library, LICENSE and NOTICE. Verify
  every archive against `checksums.txt`.
- See [installation, upgrade and removal](https://github.com/Sh4peshifting/cpa-codex-bps-bridge/blob/HEAD/docs/operations.md).
