// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

package main

// main is never called: the package is built with -buildmode=c-archive and
// the host calls the exported functions in cabi.go. It sits outside cabi.go
// so that the package still builds with cgo off, which drops that file.
func main() {}
