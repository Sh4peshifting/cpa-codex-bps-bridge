package main

/*
#include <stdlib.h>
#include "abi.h"
*/
import "C"

import (
	"errors"
	"unsafe"

	"github.com/Sh4peshifting/cpa-codex-bps-bridge/internal/bridge"
)

const (
	maxRequestBytes = 4 << 20
	maxHostBytes    = 64 << 20
)

var version = "0.0.0"
var plugin = bridge.New(version, callHost)

func main() {}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, length C.size_t, response *C.cliproxy_buffer) (code C.int) {
	if response == nil {
		return 1
	}
	*response = C.cliproxy_buffer{}
	defer func() {
		if recover() != nil {
			C.free(response.ptr)
			writeResponse(response, bridge.ErrorEnvelope("internal_error", "plugin method failed"))
			code = 0
		}
	}()
	if method == nil || length > maxRequestBytes || (length != 0 && request == nil) {
		writeResponse(response, bridge.ErrorEnvelope("invalid_request", "invalid ABI request"))
		return 0
	}
	var body []byte
	if length != 0 {
		body = C.GoBytes(unsafe.Pointer(request), C.int(length))
	}
	writeResponse(response, plugin.Call(C.GoString(method), body))
	return 0
}

func writeResponse(response *C.cliproxy_buffer, body []byte) {
	response.ptr = C.CBytes(body)
	response.len = C.size_t(len(body))
}

func callHost(method string, body []byte) ([]byte, error) {
	name := C.CString(method)
	defer C.free(unsafe.Pointer(name))
	var request unsafe.Pointer
	if len(body) > 0 {
		request = C.CBytes(body)
		defer C.free(request)
	}
	var response C.cliproxy_buffer
	code := C.bridge_host_call(name, (*C.uint8_t)(request), C.size_t(len(body)), &response)
	defer C.bridge_host_free(response)
	if code != 0 || response.ptr == nil || response.len == 0 || response.len > maxHostBytes {
		return nil, errors.New("host callback unavailable")
	}
	return C.GoBytes(response.ptr, C.int(response.len)), nil
}
