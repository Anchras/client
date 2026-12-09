// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

// The anchras-engine command is not a program: built with
// -buildmode=c-archive it is libanchrasengine.a, the node engine that the
// Anchras Mac app's network extension links (see anchras/README.md). Its C
// API is in include/AnchrasEngine.h.
package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef int32_t (*AnchrasEngineSettingsFunc)(void *ctx, const char *settings_json);
typedef void (*AnchrasEngineLogFunc)(void *ctx, const char *line);

static inline int32_t anchras_call_settings(AnchrasEngineSettingsFunc f, void *ctx, const char *s) {
	return f(ctx, s);
}
static inline void anchras_call_log(AnchrasEngineLogFunc f, void *ctx, const char *s) {
	if (f) f(ctx, s);
}
*/
import "C"

import (
	"errors"
	"os"
	"unsafe"

	"github.com/tailscale/wireguard-go/tun"

	"tailscale.com/net/tstun"
	"tailscale.com/version"
)

func main() {}

func cError(err error) *C.char {
	if err == nil {
		return nil
	}
	return C.CString(err.Error())
}

// AnchrasEngineStart starts the node on the TUN file descriptor tunFD, which
// the engine owns from then on. See include/AnchrasEngine.h.
//
//export AnchrasEngineStart
func AnchrasEngineStart(configJSON *C.char, tunFD C.int32_t, settings C.AnchrasEngineSettingsFunc, logFn C.AnchrasEngineLogFunc, ctx unsafe.Pointer) *C.char {
	if configJSON == nil || settings == nil {
		return cError(errors.New("AnchrasEngineStart: configuration and settings callback are required"))
	}
	if tunFD < 0 {
		return cError(errors.New("AnchrasEngineStart: no TUN file descriptor"))
	}
	dev, err := tun.CreateTUNFromFile(os.NewFile(uintptr(tunFD), "utun"), int(tstun.DefaultTUNMTU()))
	if err != nil {
		return cError(err)
	}
	apply := func(s string) int32 {
		cs := C.CString(s)
		defer C.free(unsafe.Pointer(cs))
		return int32(C.anchras_call_settings(settings, ctx, cs))
	}
	var logLine func(string)
	if logFn != nil {
		logLine = func(s string) {
			cs := C.CString(s)
			defer C.free(unsafe.Pointer(cs))
			C.anchras_call_log(logFn, ctx, cs)
		}
	}
	return cError(start(C.GoString(configJSON), dev, apply, logLine))
}

// AnchrasEngineStop stops the node and waits for it.
//
//export AnchrasEngineStop
func AnchrasEngineStop() *C.char {
	return cError(stop())
}

// AnchrasEngineVersion returns the engine's version string.
//
//export AnchrasEngineVersion
func AnchrasEngineVersion() *C.char {
	return C.CString(version.Long())
}

// AnchrasEngineFreeString frees a string this library returned.
//
//export AnchrasEngineFreeString
func AnchrasEngineFreeString(s *C.char) {
	C.free(unsafe.Pointer(s))
}
