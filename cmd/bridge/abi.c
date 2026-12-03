#include "abi.h"

extern int cliproxyPluginCall(char *, uint8_t *, size_t, cliproxy_buffer *);
extern void cliproxyPluginFree(void *, size_t);
extern void cliproxyPluginShutdown(void);

static cliproxy_host_api host_api;

int bridge_init(const cliproxy_host_api *host, cliproxy_plugin_api *plugin, uint32_t version) {
    if (!host || !plugin || host->abi_version != version || !host->call || !host->free_buffer) {
        return 1;
    }
    host_api = *host;
    *plugin = (cliproxy_plugin_api){
        .abi_version = version,
        .call = cliproxyPluginCall,
        .free_buffer = cliproxyPluginFree,
        .shutdown = cliproxyPluginShutdown,
    };
    return 0;
}

int bridge_host_call(const char *method, cliproxy_buffer *response) {
    return host_api.call(host_api.host_ctx, method, NULL, 0, response);
}

void bridge_host_free(cliproxy_buffer buffer) {
    if (buffer.ptr) {
        host_api.free_buffer(buffer.ptr, buffer.len);
    }
}
