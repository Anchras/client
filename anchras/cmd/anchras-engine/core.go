// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/tailscale/wireguard-go/tun"

	"tailscale.com/anchras/engine"
)

// The C layer (cabi.go) is a thin shim over these functions, so that they
// can be tested from Go: cgo is not allowed in test files.

var (
	mu         sync.Mutex
	running    *engine.Engine
	runningLog *hostLog // the running engine's log; closed by stop
)

// funcHost adapts the host's settings callback to [engine.Host].
type funcHost func(settingsJSON string) int32

func (f funcHost) SetNetworkSettings(s engine.NetworkSettings) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if code := f(string(b)); code != 0 {
		return fmt.Errorf("the host did not apply the network settings (code %d)", code)
	}
	return nil
}

// start starts the one engine of this process. configJSON is an
// [engine.Config] in JSON.
func start(configJSON string, dev tun.Device, settings func(string) int32, logLine func(string)) error {
	mu.Lock()
	defer mu.Unlock()
	if running != nil {
		dev.Close()
		return errors.New("the engine is already running")
	}
	var c engine.Config
	dec := json.NewDecoder(strings.NewReader(configJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		dev.Close()
		return fmt.Errorf("engine configuration: %w", err)
	}
	logs := &hostLog{f: logLine}
	if logLine != nil {
		c.Logf = func(format string, args ...any) {
			logs.line(strings.TrimSuffix(fmt.Sprintf(format, args...), "\n"))
		}
	}
	e, err := engine.Start(c, dev, funcHost(settings))
	if err != nil {
		logs.close()
		return err
	}
	running = e
	go func() {
		<-e.Done()
		mu.Lock()
		if running == e {
			running, runningLog = nil, nil
		}
		mu.Unlock()
		logs.close()
	}()
	runningLog = logs
	return nil
}

// hostLog hands log lines to the host's callback one at a time, so the host
// needs no locking of its own, and none after close: the engine's goroutines
// may still log while it shuts down.
type hostLog struct {
	mu sync.Mutex
	f  func(string)
}

func (h *hostLog) line(s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.f != nil {
		h.f(s)
	}
}

func (h *hostLog) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.f = nil
}

// stop stops the engine, if one runs, and waits for it.
func stop() error {
	mu.Lock()
	e, logs := running, runningLog
	running, runningLog = nil, nil
	mu.Unlock()
	if logs != nil {
		defer logs.close()
	}
	if e == nil {
		return nil
	}
	return e.Close()
}
