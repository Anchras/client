// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

package engine

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/hostinfo"
	"tailscale.com/ipn"
	"tailscale.com/net/dns"
	"tailscale.com/net/netns"
	"tailscale.com/net/tsaddr"
	"tailscale.com/net/tstun"
	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
	"tailscale.com/util/dnsname"
	"tailscale.com/wgengine/router"
)

// recordingHost keeps every NetworkSettings the engine hands over.
type recordingHost struct {
	mu   sync.Mutex
	all  []NetworkSettings
	fail error
	ch   chan struct{}
}

func newRecordingHost() *recordingHost { return &recordingHost{ch: make(chan struct{}, 100)} }

func (h *recordingHost) SetNetworkSettings(s NetworkSettings) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fail != nil {
		return h.fail
	}
	h.all = append(h.all, s)
	select {
	case h.ch <- struct{}{}:
	default:
	}
	return nil
}

func (h *recordingHost) snapshot() []NetworkSettings {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.all)
}

// shortTempDir returns a directory whose paths fit in a Unix socket address
// (104 bytes on macOS, where t.TempDir is long).
func shortTempDir(t *testing.T) string {
	d, err := os.MkdirTemp("", "ae")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// TestEngineJoinsAndHandsSettingsToHost runs the engine against a test
// control server, drives it only through its LocalAPI as the agent does,
// and checks that the host receives the node's address, its route and the
// MagicDNS resolver as one settings value.
func TestEngineJoinsAndHandsSettingsToHost(t *testing.T) {
	netns.SetEnabled(false)
	t.Cleanup(func() { netns.SetEnabled(true) })

	derpMap := integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")
	control := &testcontrol.Server{
		DERPMap:        derpMap,
		DNSConfig:      &tailcfg.DNSConfig{Proxied: true},
		MagicDNSDomain: "tail-scale.ts.net",
		Logf:           t.Logf,
	}
	control.HTTPTestServer = httptest.NewUnstartedServer(control)
	control.HTTPTestServer.Start()
	t.Cleanup(control.HTTPTestServer.Close)

	dir := shortTempDir(t)
	sock := filepath.Join(dir, "engine.sock")
	host := newRecordingHost()
	eng, err := Start(Config{
		SocketPath: sock,
		StateDir:   filepath.Join(dir, "state"),
		Logf:       t.Logf,
	}, tstun.NewFake(), host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	lc := &local.Client{Socket: sock, UseSocketOnly: true}
	prefs := ipn.NewPrefs()
	prefs.ControlURL = control.HTTPTestServer.URL
	prefs.Hostname = "engine-test"
	prefs.WantRunning = true
	if err := lc.Start(ctx, ipn.Options{UpdatePrefs: prefs}); err != nil {
		t.Fatalf("LocalAPI start: %v", err)
	}
	if err := lc.StartLoginInteractive(ctx); err != nil {
		t.Fatalf("LocalAPI login: %v", err)
	}

	var self netip.Addr
	for {
		st, err := lc.Status(ctx)
		if err != nil {
			t.Fatalf("LocalAPI status: %v", err)
		}
		if st.BackendState == ipn.Running.String() && len(st.TailscaleIPs) > 0 {
			self = st.TailscaleIPs[0]
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("node never reached Running; last state %q", st.BackendState)
		case <-time.After(100 * time.Millisecond):
		}
	}
	if app := hostinfo.New().App; app != DefaultApp {
		t.Errorf("Hostinfo.App = %q; want %q", app, DefaultApp)
	}
	if !tsaddr.IsTailscaleIP(self) {
		t.Fatalf("node address %v is not a tailnet address", self)
	}

	// The settings for the node's address and its resolver arrive in one
	// value, not in two that each erase the other.
	want := netip.PrefixFrom(self, self.BitLen())
	for {
		for _, s := range host.snapshot() {
			if slices.Contains(s.Addresses, want) && s.DNS != nil &&
				slices.Contains(s.DNS.Servers, tsaddr.TailscaleServiceIP()) {
				// The resolver must be reachable through the tunnel.
				if !slices.ContainsFunc(s.Routes, func(p netip.Prefix) bool { return p.Contains(tsaddr.TailscaleServiceIP()) }) {
					t.Errorf("routes %v do not send the MagicDNS resolver into the tunnel", s.Routes)
				}
				if !slices.Contains(s.DNS.MatchDomains, "tail-scale.ts.net") {
					t.Errorf("DNS match domains = %q; want the MagicDNS domain", s.DNS.MatchDomains)
				}
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("host never got the node's address %v with MagicDNS; got %+v", want, host.snapshot())
		case <-host.ch:
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func TestEngineCloseRemovesSocket(t *testing.T) {
	dir := shortTempDir(t)
	sock := filepath.Join(dir, "engine.sock")
	eng, err := Start(Config{SocketPath: sock, StateDir: filepath.Join(dir, "state")}, tstun.NewFake(), newRecordingHost())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("LocalAPI socket missing while running: %v", err)
	}
	if err := eng.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-eng.Done():
	default:
		t.Fatal("Done not closed after Close")
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket still there after Close: %v", err)
	}
}

func TestStartRequiresConfig(t *testing.T) {
	for _, c := range []Config{{StateDir: "x"}, {SocketPath: "x"}} {
		if _, err := Start(c, tstun.NewFake(), newRecordingHost()); err == nil {
			t.Errorf("Start(%+v) succeeded; want an error", c)
		}
	}
}

// TestHostConfigMerges checks that router and DNS updates each carry the
// other's last value, that a repeat is not sent again, and that a failed
// apply is retried on the next update.
func TestHostConfigMerges(t *testing.T) {
	host := newRecordingHost()
	h := &hostConfig{host: host}
	r, d := (*hostRouter)(h), (*hostDNS)(h)

	addr := netip.MustParsePrefix("100.64.0.1/32")
	peer := netip.MustParsePrefix("100.64.0.2/32")
	rc := &router.Config{LocalAddrs: []netip.Prefix{addr}, Routes: []netip.Prefix{peer}}
	if err := r.Set(rc); err != nil {
		t.Fatal(err)
	}
	dc := dns.OSConfig{
		Nameservers:  []netip.Addr{netip.MustParseAddr("100.100.100.100")},
		MatchDomains: []dnsname.FQDN{"tail-scale.ts.net."},
	}
	if err := d.SetDNS(dc); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(rc); err != nil { // unchanged
		t.Fatal(err)
	}
	got := host.snapshot()
	if len(got) != 2 {
		t.Fatalf("host got %d settings; want 2 (the repeat is dropped): %+v", len(got), got)
	}
	last := got[1]
	if !slices.Equal(last.Addresses, []netip.Prefix{addr}) || last.DNS == nil ||
		!slices.Equal(last.DNS.MatchDomains, []string{"tail-scale.ts.net"}) {
		t.Fatalf("merged settings = %+v", last)
	}

	host.fail = errors.New("boom")
	rc2 := &router.Config{LocalAddrs: []netip.Prefix{addr}}
	if err := r.Set(rc2); err == nil {
		t.Fatal("Set succeeded although the host failed")
	}
	host.fail = nil
	if err := r.Set(rc2); err != nil {
		t.Fatal(err)
	}
	if got := host.snapshot(); len(got) != 3 || len(got[2].Routes) != 0 {
		t.Fatalf("after a failed apply the retry was not sent: %+v", got)
	}
	if !d.SupportsSplitDNS() {
		t.Error("SupportsSplitDNS = false; a network extension takes match domains")
	}
}
