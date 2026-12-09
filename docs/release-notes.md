# CPA Codex BPS Bridge

Requires a CLIProxyAPI v8.1.18 build with native plugin support.

- Add credential cards and details with CPA request activity and editable BPS scheduling priority and weight. Preserve both fields on credential updates.
- Automatically refresh model catalogs for BPS-bound accounts. Show the catalog and read-only BPS configuration on their own page. Settings holds API keys and model and reasoning effort mappings.
- Use the built-in BPS OAuth client for device-code authorization and manual browser callback. Present authorization in a dialog and status messages as toasts.
- Let portable Responses WebSocket history follow the account selected by CPA. Keep opaque reasoning and compaction data tied to its original account.
- Expand serial client-tool support with required and named choices, and validate calls against the completed upstream response.

Existing hashed BPS keys and compatible BPS bindings continue to work. Bindings created with custom OAuth require reauthorization. The model catalog provides native Codex candidates. The service controls actual BPS availability. See the [upgrade and operational guide](https://github.com/bul1horn/cpa-codex-bps-bridge/blob/master/docs/operations.md).
