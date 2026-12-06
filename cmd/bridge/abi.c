#include "abi.h"

#include <stdlib.h>
#if defined(__APPLE__) || defined(BRIDGE_ISOLATED_THREADS)
#include <pthread.h>
#endif

extern int cliproxyPluginCall(char *, uint8_t *, size_t, cliproxy_buffer *);

static cliproxy_host_api host_api;

/*
 * Darwin's Go runtimes share the OS thread slot that holds g. A Go host may
 * leave that slot populated while calling through C. Enter the other runtime
 * on a C-created thread, without inheriting either runtime's Go TLS state.
 */
static int invoke(void *(*run)(void *), void *args) {
#if defined(__APPLE__) || defined(BRIDGE_ISOLATED_THREADS)
    pthread_t thread;
    if (pthread_create(&thread, NULL, run, args) != 0) {
        return 1;
    }
    if (pthread_join(thread, NULL) != 0) {
        abort();
    }
#else
    run(args);
#endif
    return 0;
}

typedef struct {
    char *method;
    uint8_t *request;
    size_t length;
    cliproxy_buffer *response;
    int code;
} bridge_call;

static void *run_plugin_call(void *input) {
    bridge_call *call = input;
    call->code = cliproxyPluginCall(call->method, call->request, call->length, call->response);
    return NULL;
}

static int plugin_call(char *method, uint8_t *request, size_t length, cliproxy_buffer *response) {
    if (!response) {
        return 1;
    }
    *response = (cliproxy_buffer){0};
    bridge_call call = { .method = method, .request = request, .length = length, .response = response };
    return invoke(run_plugin_call, &call) ? 1 : call.code;
}

static void plugin_free(void *ptr, size_t len) {
    (void)len;
    free(ptr);
}

static void plugin_shutdown(void) {
    /* The host calls plugin.quiesce before it disconnects the RPC client. */
}

int bridge_init(const cliproxy_host_api *host, cliproxy_plugin_api *plugin, uint32_t version) {
    if (!host || !plugin || host->abi_version != version || !host->call || !host->free_buffer) {
        return 1;
    }
    host_api = *host;
    *plugin = (cliproxy_plugin_api){
        .abi_version = version,
        .call = plugin_call,
        .free_buffer = plugin_free,
        .shutdown = plugin_shutdown,
    };
    return 0;
}

#ifdef __APPLE__
/* The loader must enter C directly. A cgo export would enter Go before invoke(). */
__attribute__((visibility("default")))
int cliproxy_plugin_init(const cliproxy_host_api *host, cliproxy_plugin_api *plugin) {
    return bridge_init(host, plugin, 1);
}
#endif

static void *run_host_call(void *input) {
    bridge_call *call = input;
    call->code = host_api.call(host_api.host_ctx, call->method, call->request, call->length, call->response);
    return NULL;
}

int bridge_host_call(char *method, uint8_t *request, size_t length, cliproxy_buffer *response) {
    bridge_call call = { .method = method, .request = request, .length = length, .response = response };
    return invoke(run_host_call, &call) ? 1 : call.code;
}

static void *run_host_free(void *input) {
    cliproxy_buffer *buffer = input;
    host_api.free_buffer(buffer->ptr, buffer->len);
    return NULL;
}

void bridge_host_free(cliproxy_buffer buffer) {
    if (buffer.ptr) {
        /* Allocation ownership remains with CPA, including across library runtimes. */
        invoke(run_host_free, &buffer);
    }
}
