// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

// AnchrasEngine is the node engine of the Anchras client fork, for a host
// that owns the TUN device and the OS network configuration: the Anchras Mac
// app's NEPacketTunnelProvider system extension.
//
// One engine runs per process. Everything after start goes through the
// LocalAPI on the configured Unix socket, as with tailscaled.
//
// Strings this library returns are heap-allocated: free them with
// AnchrasEngineFreeString. A NULL return from Start or Stop means success.

#ifndef ANCHRAS_ENGINE_H
#define ANCHRAS_ENGINE_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

// AnchrasEngineSettingsFunc receives the whole tunnel configuration as JSON
// each time it changes:
//
//   {"addresses": ["100.64.0.1/32", "fd7a:115c:a1e0::1/128"],
//    "routes": ["100.100.100.100/32", ...],
//    "excludedRoutes": [...],
//    "mtu": 1280,                                   (omitted: unchanged)
//    "dns": {"servers": ["100.100.100.100"],        (omitted: no DNS)
//            "searchDomains": ["example.ts.net"],
//            "matchDomains": ["example.ts.net"]}}   (empty: all names)
//
// It is called on an engine thread. Apply the settings (on macOS,
// setTunnelNetworkSettings) and return 0 once they are in effect, or
// non-zero if they could not be applied.
typedef int32_t (*AnchrasEngineSettingsFunc)(void *ctx, const char *settings_json);

// AnchrasEngineLogFunc receives one log line, without a trailing newline.
// The engine uploads no logs; this is where they go. Calls come from engine
// threads one at a time, never two at once, and none after
// AnchrasEngineStop returns.
typedef void (*AnchrasEngineLogFunc)(void *ctx, const char *line);

// AnchrasEngineStart starts the node.
//
// config_json: {"socketPath": "<LocalAPI Unix socket>",
//               "stateDir": "<directory for the node's state>",
//               "port": <UDP port, 0 = any>,
//               "app": "<Hostinfo.App>"}  (default "anchras-engine"; keep the
//               "anchras" prefix, which the coordination server's flow-log
//               gate requires)
// tun_fd:      the utun file descriptor behind the provider's packet flow.
//              The engine owns it from here on and closes it on stop.
// settings:    required. log: optional (NULL discards).
// ctx:         passed back to both callbacks unchanged.
//
// Returns NULL on success, or an error message.
char *AnchrasEngineStart(const char *config_json, int32_t tun_fd,
                         AnchrasEngineSettingsFunc settings,
                         AnchrasEngineLogFunc log, void *ctx);

// AnchrasEngineStop stops the node and waits for it. Returns NULL on
// success (also when no engine runs), or an error message.
char *AnchrasEngineStop(void);

// AnchrasEngineVersion returns the engine's version.
char *AnchrasEngineVersion(void);

// AnchrasEngineFreeString frees a string returned by this library.
void AnchrasEngineFreeString(char *s);

#ifdef __cplusplus
}
#endif

#endif // ANCHRAS_ENGINE_H
