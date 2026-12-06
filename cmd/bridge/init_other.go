//go:build !darwin

package main

/*
#include "abi.h"
*/
import "C"

import "github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, api *C.cliproxy_plugin_api) C.int {
	return C.bridge_init(host, api, C.uint32_t(pluginabi.ABIVersion))
}
