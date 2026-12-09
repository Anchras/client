// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

package ipnlocal

import (
	"testing"

	"tailscale.com/control/controlclient"
	"tailscale.com/envknob"
	"tailscale.com/ipn"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"tailscale.com/types/netmap"
	"tailscale.com/types/persist"
	"tailscale.com/util/set"
)

func selfWithAuditLogCap(value string) tailcfg.NodeView {
	n := &tailcfg.Node{ID: 1, StableID: "n1", Name: "self.example.ts.net."}
	vals := []tailcfg.RawMessage{}
	if value != "" {
		vals = append(vals, tailcfg.RawMessage(value))
	}
	n.CapMap = tailcfg.NodeCapMap{tailcfg.CapabilityDataPlaneAuditLogs: vals}
	return n.View()
}

const testFlowLogTarget = `{"url":"https://control.example.com/flowlogs/v1/t/n"}`

func TestNoLogsAllowsNetworkLogs(t *testing.T) {
	tests := []struct {
		name       string
		controlURL string
		value      string
		want       bool
	}{
		{"self-hosted-with-url", "https://control.example.com", testFlowLogTarget, true},
		{"self-hosted-trailing-slash", "https://control.example.com/", testFlowLogTarget, true},
		{"self-hosted-without-url", "https://control.example.com", "", false},
		{"self-hosted-bad-url", "https://control.example.com", `{"url":"ftp://x"}`, false},
		{"tailscale-control", ipn.DefaultControlURL, testFlowLogTarget, false},
		{"tailscale-login", "https://login.tailscale.com/", testFlowLogTarget, false},
		{"empty-control-url", "", testFlowLogTarget, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := noLogsAllowsNetworkLogs(tt.controlURL, selfWithAuditLogCap(tt.value)); got != tt.want {
				t.Errorf("noLogsAllowsNetworkLogs(%q) = %v, want %v", tt.controlURL, got, tt.want)
			}
		})
	}
}

// TestNoLogsNoSupportNetworkLogCap checks that a node in no-logs-no-support
// mode keeps running while it holds the data-plane audit log capability
// only when a self-hosted control server named where flow logs go.
func TestNoLogsNoSupportNetworkLogCap(t *testing.T) {
	envknob.Setenv("TS_NO_LOGS_NO_SUPPORT", "true")
	t.Cleanup(func() { envknob.Setenv("TS_NO_LOGS_NO_SUPPORT", "") })

	tests := []struct {
		name        string
		controlURL  string
		value       string
		wantRunning bool
	}{
		{"self-hosted-with-url-stays-up", "https://control.example.com", testFlowLogTarget, true},
		{"self-hosted-without-url-stops", "https://control.example.com", "", false},
		{"tailscale-control-stops", ipn.DefaultControlURL, testFlowLogTarget, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTestLocalBackend(t)
			prefs := ipn.NewPrefs()
			prefs.ControlURL = tt.controlURL
			prefs.WantRunning = true
			prefs.Persist = &persist.Persist{PrivateNodeKey: key.NewNode()}
			// SetPrefsForTest keeps the current Persist, so store it first.
			if err := b.pm.SetPrefs(prefs.View(), ipn.NetworkProfile{}); err != nil {
				t.Fatal(err)
			}
			b.SetPrefsForTest(prefs)

			nm := &netmap.NetworkMap{
				SelfNode: selfWithAuditLogCap(tt.value),
				AllCaps:  set.Of(tailcfg.CapabilityDataPlaneAuditLogs),
			}
			b.SetControlClientStatus(b.cc, controlclient.Status{NetMap: nm})

			if got := b.Prefs().WantRunning(); got != tt.wantRunning {
				t.Errorf("WantRunning = %v, want %v", got, tt.wantRunning)
			}
		})
	}
}
