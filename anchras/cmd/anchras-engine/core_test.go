// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tailscale.com/anchras/engine"
	"tailscale.com/net/tstun"
)

func configJSON(t *testing.T) string {
	d, err := os.MkdirTemp("", "ae")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	b, _ := json.Marshal(map[string]any{
		"socketPath": filepath.Join(d, "e.sock"),
		"stateDir":   filepath.Join(d, "state"),
		"app":        "anchras-test",
	})
	return string(b)
}

func TestStartStop(t *testing.T) {
	// hostLog serializes the calls, so the callback needs no lock: under
	// -race this test also checks that.
	var lines []string
	if err := start(configJSON(t), tstun.NewFake(), func(string) int32 { return 0 }, func(s string) { lines = append(lines, s) }); err != nil {
		t.Fatal(err)
	}
	if err := start(configJSON(t), tstun.NewFake(), func(string) int32 { return 0 }, nil); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("second start: err = %v; want already running", err)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if err := stop(); err != nil {
		t.Errorf("stop with nothing running: %v", err)
	}
	// It can start again after a stop.
	if err := start(configJSON(t), tstun.NewFake(), func(string) int32 { return 0 }, nil); err != nil {
		t.Fatal(err)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		if strings.HasSuffix(line, "\n") {
			t.Fatalf("log line %q ends in a newline", line)
		}
	}
}

func TestStartRejectsBadConfig(t *testing.T) {
	for _, c := range []string{`{`, `{"socketPath":"/x","stateDir":"/y","tunnelName":"z"}`, `{"stateDir":"/y"}`} {
		if err := start(c, tstun.NewFake(), func(string) int32 { return 0 }, nil); err == nil {
			stop()
			t.Errorf("start(%s) succeeded; want an error", c)
		}
	}
}

// TestSettingsJSON pins the JSON field names that include/AnchrasEngine.h
// documents and the Swift side decodes.
func TestSettingsJSON(t *testing.T) {
	var got string
	h := funcHost(func(s string) int32 { got = s; return 0 })
	err := h.SetNetworkSettings(engine.NetworkSettings{
		Addresses: []netip.Prefix{netip.MustParsePrefix("100.64.0.1/32")},
		Routes:    []netip.Prefix{netip.MustParsePrefix("100.100.100.100/32")},
		MTU:       1280,
		DNS: &engine.DNSSettings{
			Servers:       []netip.Addr{netip.MustParseAddr("100.100.100.100")},
			SearchDomains: []string{"example.ts.net"},
			MatchDomains:  []string{"example.ts.net"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"addresses":["100.64.0.1/32"],"routes":["100.100.100.100/32"],"excludedRoutes":null,"mtu":1280,` +
		`"dns":{"servers":["100.100.100.100"],"searchDomains":["example.ts.net"],"matchDomains":["example.ts.net"]}}`
	if got != want {
		t.Errorf("settings JSON:\n got %s\nwant %s", got, want)
	}

	refuse := funcHost(func(string) int32 { return 7 })
	if err := refuse.SetNetworkSettings(engine.NetworkSettings{}); err == nil || !strings.Contains(err.Error(), fmt.Sprint(7)) {
		t.Errorf("a refusing host: err = %v; want its code", err)
	}
}
