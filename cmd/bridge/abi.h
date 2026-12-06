/* CLIProxyAPI native ABI v1. Layout derived from the upstream Go example (MIT). */
#ifndef CPA_BPS_BRIDGE_ABI_H
#define CPA_BPS_BRIDGE_ABI_H

#include <stddef.h>
#include <stdint.h>

typedef struct {
    void *ptr;
    size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void *, const char *, const uint8_t *, size_t, cliproxy_buffer *);
typedef void (*cliproxy_host_free_fn)(void *, size_t);

typedef struct {
    uint32_t abi_version;
    void *host_ctx;
    cliproxy_host_call_fn call;
    cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char *, uint8_t *, size_t, cliproxy_buffer *);
typedef void (*cliproxy_plugin_free_fn)(void *, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
    uint32_t abi_version;
    cliproxy_plugin_call_fn call;
    cliproxy_plugin_free_fn free_buffer;
    cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

int bridge_init(const cliproxy_host_api *, cliproxy_plugin_api *, uint32_t);
int bridge_host_call(char *, uint8_t *, size_t, cliproxy_buffer *);
void bridge_host_free(cliproxy_buffer);

#endif
