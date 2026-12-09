// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

//go:build !ts_omit_netlog && !ts_omit_logtail

package netlog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"tailscale.com/types/ipproto"
	"tailscale.com/types/logid"
)

// TestStartupUploadsToBaseURL checks that flow logs are uploaded to the
// base URL the control server named, and that the logger refuses to start
// without one rather than fall back to log.tailscale.com.
func TestStartupUploadsToBaseURL(t *testing.T) {
	var (
		mu       sync.Mutex
		paths    []string
		query    []string
		uploaded = make(chan struct{}, 1)
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		query = append(query, r.URL.Query().Get("copyId"))
		mu.Unlock()
		select {
		case uploaded <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()
	testClient = srv.Client()
	t.Cleanup(func() { testClient = nil })

	nodeID, err := logid.NewPrivateID()
	if err != nil {
		t.Fatal(err)
	}
	domainID, err := logid.NewPrivateID()
	if err != nil {
		t.Fatal(err)
	}

	var nl Logger
	for _, bad := range []string{"", "ftp://logs.example.com", "/relative"} {
		if err := nl.Startup(t.Logf, nil, nodeID, domainID, bad, nil, nil, nil, nil, nil, false); err == nil {
			t.Errorf("Startup(baseURL=%q) succeeded, want error", bad)
		}
		if nl.Running() {
			t.Fatalf("Startup(baseURL=%q) left the logger running", bad)
		}
	}

	base := srv.URL + "/flowlogs/v1/tn/node"
	if err := nl.Startup(t.Logf, nil, nodeID, domainID, base, nil, nil, nil, nil, nil, false); err != nil {
		t.Fatalf("Startup: %v", err)
	}
	// Physical traffic (WireGuard packets to a peer's endpoint) is
	// recorded whatever the netmap says.
	src := netip.MustParseAddrPort("100.64.0.1:0")
	dst := netip.MustParseAddrPort("192.0.2.1:41641")
	nl.updatePhysConn(ipproto.UDP, src, dst, 1, 100, false)
	// Wait for an upload rather than rely on Shutdown to flush: logtail's
	// shutdown drain is best-effort.
	select {
	case <-uploaded:
	case <-time.After(30 * time.Second):
		t.Fatal("no upload reached the base URL")
	}
	if err := nl.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	wantPath := "/flowlogs/v1/tn/node/c/tailtraffic.log.tailscale.io/" + nodeID.String()
	for i, p := range paths {
		if p != wantPath {
			t.Errorf("upload %d path = %q, want %q", i, p, wantPath)
		}
		if query[i] != domainID.String() {
			t.Errorf("upload %d copyId = %q, want the domain log ID", i, query[i])
		}
	}
}
