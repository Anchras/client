// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

package nmcfg

import (
	"testing"

	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"tailscale.com/types/logid"
	"tailscale.com/types/netmap"
)

func selfWithNetworkLogValues(values ...string) *tailcfg.Node {
	n := &tailcfg.Node{ID: 1, StableID: "n1"}
	if values != nil {
		raw := make([]tailcfg.RawMessage, len(values))
		for i, v := range values {
			raw[i] = tailcfg.RawMessage(v)
		}
		n.CapMap = tailcfg.NodeCapMap{tailcfg.CapabilityDataPlaneAuditLogs: raw}
	}
	return n
}

func TestNetworkLogBaseURL(t *testing.T) {
	tests := []struct {
		name   string
		values []string // nil: no capability
		want   string
	}{
		{"no-capability", nil, ""},
		{"capability-without-value", []string{}, ""},
		{"https", []string{`{"url":"https://control.example.com/flowlogs/v1/t/n"}`}, "https://control.example.com/flowlogs/v1/t/n"},
		{"http", []string{`{"url":"http://127.0.0.1:8082/flowlogs/v1/t/n"}`}, "http://127.0.0.1:8082/flowlogs/v1/t/n"},
		{"trailing-slash", []string{`{"url":"https://control.example.com/flowlogs/"}`}, "https://control.example.com/flowlogs"},
		{"first-value-wins", []string{`{"url":"https://a.example.com"}`, `{"url":"https://b.example.com"}`}, "https://a.example.com"},
		{"empty-url", []string{`{}`}, ""},
		{"not-json", []string{`"https://control.example.com"`}, ""},
		{"bad-scheme", []string{`{"url":"ftp://control.example.com"}`}, ""},
		{"relative", []string{`{"url":"/flowlogs"}`}, ""},
		{"no-host", []string{`{"url":"https:///flowlogs"}`}, ""},
		{"query", []string{`{"url":"https://control.example.com/?a=b"}`}, ""},
		{"fragment", []string{`{"url":"https://control.example.com/#f"}`}, ""},
		{"user-info", []string{`{"url":"https://u:p@control.example.com/"}`}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NetworkLogBaseURL(selfWithNetworkLogValues(tt.values...).View()); got != tt.want {
				t.Errorf("NetworkLogBaseURL = %q, want %q", got, tt.want)
			}
		})
	}
	if got := NetworkLogBaseURL(tailcfg.NodeView{}); got != "" {
		t.Errorf("NetworkLogBaseURL(invalid view) = %q, want empty", got)
	}
}

// TestWGCfgNetworkLogging checks that network logging is configured only
// when the capability names an upload URL.
func TestWGCfgNetworkLogging(t *testing.T) {
	nodeID, err := logid.NewPrivateID()
	if err != nil {
		t.Fatal(err)
	}
	domainID, err := logid.NewPrivateID()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name    string
		values  []string
		wantURL string
	}{
		{"with-url", []string{`{"url":"https://control.example.com/flowlogs/v1/t/n"}`}, "https://control.example.com/flowlogs/v1/t/n"},
		{"without-url", []string{}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			self := selfWithNetworkLogValues(tt.values...)
			self.DataPlaneAuditLogID = nodeID.String()
			nm := &netmap.NetworkMap{SelfNode: self.View(), DomainAuditLogID: domainID.String()}
			cfg, err := WGCfg(key.NewNode(), nm, t.Logf, 0, "")
			if err != nil {
				t.Fatal(err)
			}
			got := cfg.NetworkLogging
			if got.BaseURL != tt.wantURL {
				t.Errorf("BaseURL = %q, want %q", got.BaseURL, tt.wantURL)
			}
			wantIDs := tt.wantURL != ""
			if hasIDs := !got.NodeID.IsZero() && !got.DomainID.IsZero(); hasIDs != wantIDs {
				t.Errorf("log IDs set = %v, want %v", hasIDs, wantIDs)
			}
		})
	}
}
