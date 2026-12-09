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
	mu      sync.Mutex
	running *engine.Engine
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
	if logLine != nil {
		c.Logf = func(format string, args ...any) {
			logLine(strings.TrimSuffix(fmt.Sprintf(format, args...), "\n"))
		}
	}
	e, err := engine.Start(c, dev, funcHost(settings))
	if err != nil {
		return err
	}
	running = e
	go func() {
		<-e.Done()
		mu.Lock()
		if running == e {
			running = nil
		}
		mu.Unlock()
	}()
	return nil
}

// stop stops the engine, if one runs, and waits for it.
func stop() error {
	mu.Lock()
	e := running
	running = nil
	mu.Unlock()
	if e == nil {
		return nil
	}
	return e.Close()
}
