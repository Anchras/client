// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

// Smoke.swift imports the AnchrasEngine module from the xcframework, as the
// network extension does, and calls into it. build.sh compiles and runs it.
import AnchrasEngine

guard let v = AnchrasEngineVersion() else { fatalError("no version") }
print("ok: Swift sees engine version \(String(cString: v))")
AnchrasEngineFreeString(v)
if let err = AnchrasEngineStop() {
    fatalError("stop with nothing running: \(String(cString: err))")
}
print("ok: Swift stop")
