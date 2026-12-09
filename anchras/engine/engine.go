// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

// Package engine runs a node on a TUN device that its host owns, for hosts
// that cannot let the daemon configure the OS network stack itself: a macOS
// NEPacketTunnelProvider system extension is the first.
//
// It is tailscaled without the OS integration. The host hands over the TUN
// device (on macOS, the utun file descriptor behind the provider's packet
// flow) and gets the node's addresses, routes and DNS back through
// [Host.SetNetworkSettings], which it applies with the OS's own API
// (setTunnelNetworkSettings on macOS). Everything else goes through the
// LocalAPI on [Config.SocketPath], the same API the CLI uses, so the agent,
// the app and the CLI drive this node exactly as they drive tailscaled.
//
// The engine uploads no logs anywhere: lines go to [Config.Logf].
package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/tailscale/wireguard-go/tun"

	"tailscale.com/control/controlclient"
	"tailscale.com/envknob"
	_ "tailscale.com/feature/condregister"
	"tailscale.com/hostinfo"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnlocal"
	"tailscale.com/ipn/ipnserver"
	"tailscale.com/ipn/store"
	"tailscale.com/net/dns"
	"tailscale.com/net/netmon"
	"tailscale.com/net/tsdial"
	"tailscale.com/safesocket"
	"tailscale.com/tsd"
	"tailscale.com/types/logger"
	"tailscale.com/types/logid"
	"tailscale.com/wgengine"
	"tailscale.com/wgengine/netstack"
	"tailscale.com/wgengine/router"
)

// Config is what the host tells the engine at start.
type Config struct {
	// SocketPath is where the LocalAPI listens (a Unix socket). Required.
	SocketPath string `json:"socketPath"`
	// StateDir holds the node's state file and its other files. Required.
	StateDir string `json:"stateDir"`
	// Port is the UDP port for WireGuard and peer-to-peer traffic; 0 picks
	// one.
	Port uint16 `json:"port,omitempty"`
	// App is reported to the control server as Hostinfo.App; empty means
	// [DefaultApp]. An Anchras coordination server gives network flow
	// logging only to a node whose App starts with "anchras".
	App string `json:"app,omitempty"`

	// Logf receives the engine's log lines. Nil discards them.
	Logf logger.Logf `json:"-"`
}

// Host is the side that owns the OS network configuration.
type Host interface {
	// SetNetworkSettings applies s to the tunnel. Each call carries the
	// whole configuration, not a delta. It is called from the engine's own
	// goroutines and should return once the settings are in effect, or
	// with the error that stopped them.
	SetNetworkSettings(s NetworkSettings) error
}

// NetworkSettings is the tunnel configuration the host applies. Its JSON form
// is what the C API hands to the network extension.
type NetworkSettings struct {
	// Addresses are this node's own addresses on the tunnel.
	Addresses []netip.Prefix `json:"addresses"`
	// Routes go into the tunnel.
	Routes []netip.Prefix `json:"routes"`
	// ExcludedRoutes must not go into the tunnel even if Routes cover them.
	ExcludedRoutes []netip.Prefix `json:"excludedRoutes"`
	// MTU is the tunnel MTU, or 0 to leave it unchanged.
	MTU int `json:"mtu,omitempty"`
	// DNS is the resolver configuration, or nil for none.
	DNS *DNSSettings `json:"dns,omitempty"`
}

// DNSSettings is the resolver part of [NetworkSettings].
type DNSSettings struct {
	Servers       []netip.Addr `json:"servers"`
	SearchDomains []string     `json:"searchDomains"`
	// MatchDomains, if non-empty, limits Servers to these suffixes (split
	// DNS). Empty means Servers resolve every name.
	MatchDomains []string `json:"matchDomains"`
}

// DefaultApp is the Hostinfo.App the engine reports when [Config.App] is
// empty.
const DefaultApp = "anchras-engine"

// Engine is a running node.
type Engine struct {
	logf   logger.Logf
	cancel context.CancelFunc
	done   chan struct{}
	err    error // set before done is closed

	sys *tsd.System
	lb  *ipnlocal.LocalBackend
}

// Start starts a node on dev and serves its LocalAPI on c.SocketPath. The
// engine owns dev from here on and closes it on [Engine.Close].
func Start(c Config, dev tun.Device, host Host) (_ *Engine, reterr error) {
	if c.SocketPath == "" {
		return nil, errors.New("engine: SocketPath is required")
	}
	if c.StateDir == "" {
		return nil, errors.New("engine: StateDir is required")
	}
	if dev == nil || host == nil {
		return nil, errors.New("engine: a TUN device and a host are required")
	}
	logf := c.Logf
	if logf == nil {
		logf = logger.Discard
	}
	if err := os.MkdirAll(c.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("engine: state directory: %w", err)
	}
	// No log uploads: this process has no logtail, and nothing else may
	// start one behind its back.
	envknob.SetNoLogsNoSupport()
	hostinfo.SetApp(cmp.Or(c.App, DefaultApp))

	var cleanup []func()
	defer func() {
		if reterr != nil {
			for _, f := range slices.Backward(cleanup) {
				f()
			}
		}
	}()

	sys := tsd.NewSystem()
	sys.SocketPath = c.SocketPath

	netMon, err := netmon.New(sys.Bus.Get(), logf)
	if err != nil {
		dev.Close()
		return nil, fmt.Errorf("engine: netmon: %w", err)
	}
	cleanup = append(cleanup, func() { netMon.Close() })
	sys.Set(netMon)

	if name, err := dev.Name(); err == nil {
		netmon.SetTailscaleInterfaceProps(name, 0)
	}

	dialer := &tsdial.Dialer{Logf: logf}
	dialer.SetBus(sys.Bus.Get())
	sys.Set(dialer)

	cfg := &hostConfig{host: host}
	e, err := wgengine.NewUserspaceEngine(logf, wgengine.Config{
		Tun:           dev,
		Router:        (*hostRouter)(cfg),
		DNS:           (*hostDNS)(cfg),
		ListenPort:    c.Port,
		NetMon:        netMon,
		HealthTracker: sys.HealthTracker.Get(),
		Metrics:       sys.UserMetricsRegistry(),
		Dialer:        dialer,
		SetSubsystem:  sys.Set,
		ControlKnobs:  sys.ControlKnobs(),
		EventBus:      sys.Bus.Get(),
		ExtraRootCAs:  sys.ExtraRootCAs,
	})
	if err != nil {
		dev.Close()
		return nil, fmt.Errorf("engine: %w", err)
	}
	e = wgengine.NewWatchdog(e)
	cleanup = append(cleanup, e.Close)
	sys.Set(e)
	sys.HealthTracker.Get().SetMetricsRegistry(sys.UserMetricsRegistry())

	ns, err := netstack.Create(logf, sys.Tun.Get(), e, sys.MagicSock.Get(), dialer, sys.DNSManager.Get(), sys.ProxyMapper())
	if err != nil {
		return nil, fmt.Errorf("engine: netstack: %w", err)
	}
	sys.Set(ns)
	// As tailscaled on macOS does: the node's own addresses are the host's
	// (the tunnel), but when this node is a subnet router, netstack forwards
	// for the subnets, because a utun cannot.
	ns.ProcessLocalIPs = false
	ns.ProcessSubnets = true
	sys.NetstackRouter.Set(true)

	st, err := store.New(logf, filepath.Join(c.StateDir, "tailscaled.state"))
	if err != nil {
		return nil, fmt.Errorf("engine: state store: %w", err)
	}
	sys.Set(st)
	sys.Tun.Get().Start()

	lb, err := ipnlocal.NewLocalBackend(logf, logid.PublicID{}, sys, controlclient.LocalBackendStartKeyOSNeutral)
	if err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}
	cleanup = append(cleanup, lb.Shutdown)
	lb.SetVarRoot(c.StateDir)
	if err := ns.Start(lb); err != nil {
		return nil, fmt.Errorf("engine: netstack start: %w", err)
	}
	if lb.Prefs().Valid() {
		if err := lb.Start(ipn.Options{}); err != nil {
			return nil, fmt.Errorf("engine: %w", err)
		}
	}

	// A socket left by a previous run would make Listen fail.
	os.Remove(c.SocketPath)
	ln, err := safesocket.Listen(c.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("engine: LocalAPI socket: %w", err)
	}
	srv := ipnserver.New(logf, logid.PublicID{}, sys.Bus.Get(), netMon)
	srv.SetLocalBackend(lb)

	ctx, cancel := context.WithCancel(context.Background())
	eng := &Engine{logf: logf, cancel: cancel, done: make(chan struct{}), sys: sys, lb: lb}
	go func() {
		defer close(eng.done)
		err := srv.Run(ctx, ln)
		if err != nil && !errors.Is(err, context.Canceled) {
			eng.err = err
		}
		for _, f := range slices.Backward(cleanup) {
			f()
		}
		os.Remove(c.SocketPath)
	}()
	go func() {
		// The engine can die on its own (its watchdog, a TUN read error);
		// the LocalAPI goes with it.
		select {
		case <-e.Done():
			logf("engine: wgengine closed; stopping")
			cancel()
		case <-ctx.Done():
		}
	}()
	return eng, nil
}

// Done is closed once the engine has stopped.
func (e *Engine) Done() <-chan struct{} { return e.done }

// Close stops the node and waits for it. It returns the error, if any, that
// the LocalAPI server stopped with.
func (e *Engine) Close() error {
	e.cancel()
	<-e.done
	return e.err
}

// hostConfig merges what wgengine reports through its Router and its DNS
// configurator into one [NetworkSettings] for the host, because a network
// extension replaces its whole configuration on every change.
type hostConfig struct {
	host Host

	mu     sync.Mutex
	router *router.Config
	dns    *dns.OSConfig
	last   *NetworkSettings
}

func (h *hostConfig) apply() error {
	var s NetworkSettings
	if r := h.router; r != nil {
		s.Addresses = slices.Clone(r.LocalAddrs)
		s.Routes = slices.Clone(r.Routes)
		s.ExcludedRoutes = slices.Clone(r.LocalRoutes)
		s.MTU = r.NewMTU
	}
	if d := h.dns; d != nil && (len(d.Nameservers) > 0 || len(d.SearchDomains) > 0) {
		ds := &DNSSettings{Servers: slices.Clone(d.Nameservers)}
		for _, n := range d.SearchDomains {
			ds.SearchDomains = append(ds.SearchDomains, n.WithoutTrailingDot())
		}
		for _, n := range d.MatchDomains {
			ds.MatchDomains = append(ds.MatchDomains, n.WithoutTrailingDot())
		}
		s.DNS = ds
	}
	if h.last != nil && s.equal(h.last) {
		return nil
	}
	if err := h.host.SetNetworkSettings(s); err != nil {
		return err
	}
	h.last = &s
	return nil
}

func (s *NetworkSettings) equal(o *NetworkSettings) bool {
	if !slices.Equal(s.Addresses, o.Addresses) || !slices.Equal(s.Routes, o.Routes) ||
		!slices.Equal(s.ExcludedRoutes, o.ExcludedRoutes) || s.MTU != o.MTU {
		return false
	}
	if (s.DNS == nil) != (o.DNS == nil) {
		return false
	}
	if s.DNS == nil {
		return true
	}
	return slices.Equal(s.DNS.Servers, o.DNS.Servers) &&
		slices.Equal(s.DNS.SearchDomains, o.DNS.SearchDomains) &&
		slices.Equal(s.DNS.MatchDomains, o.DNS.MatchDomains)
}

// hostRouter is the [router.Router] half of hostConfig.
type hostRouter hostConfig

func (r *hostRouter) Up() error { return nil }

func (r *hostRouter) Set(c *router.Config) error {
	h := (*hostConfig)(r)
	h.mu.Lock()
	defer h.mu.Unlock()
	if c == nil {
		c = new(router.Config)
	}
	h.router = c
	return h.apply()
}

func (r *hostRouter) Close() error { return nil }

// hostDNS is the [dns.OSConfigurator] half of hostConfig.
type hostDNS hostConfig

func (d *hostDNS) SetDNS(c dns.OSConfig) error {
	h := (*hostConfig)(d)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dns = &c
	return h.apply()
}

// SupportsSplitDNS is true: a network extension's DNS settings take match
// domains.
func (d *hostDNS) SupportsSplitDNS() bool { return true }

func (d *hostDNS) GetBaseConfig() (dns.OSConfig, error) {
	return dns.OSConfig{}, dns.ErrGetBaseConfigNotSupported
}

func (d *hostDNS) Close() error { return nil }
