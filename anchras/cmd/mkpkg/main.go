// Copyright (c) Tailscale Inc & contributors
// SPDX-License-Identifier: BSD-3-Clause

// mkpkg builds the anchras-node Linux packages (deb, rpm and a tarball) from
// a built daemon and CLI. Its layout installs beside an official Tailscale
// package without touching its files, socket, state, port or interface.
package main

import (
	"archive/tar"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/goreleaser/nfpm/v2"
	_ "github.com/goreleaser/nfpm/v2/deb"
	"github.com/goreleaser/nfpm/v2/files"
	_ "github.com/goreleaser/nfpm/v2/rpm"
)

const name = "anchras-node"

// file is one installed file.
type file struct {
	src, dst string
	mode     os.FileMode
	config   bool // user-editable; an upgrade keeps local changes
}

func layout(daemon, cli, pkgDir string) []file {
	return []file{
		{src: daemon, dst: "/usr/sbin/anchras-node", mode: 0o755},
		{src: cli, dst: "/usr/libexec/anchras-node/cli", mode: 0o755},
		{src: filepath.Join(pkgDir, "anchras-node-cli"), dst: "/usr/bin/anchras-node-cli", mode: 0o755},
		{src: filepath.Join(pkgDir, "anchras-node.service"), dst: "/lib/systemd/system/anchras-node.service", mode: 0o644},
		{src: filepath.Join(pkgDir, "anchras-node.defaults"), dst: "/etc/default/anchras-node", mode: 0o644, config: true},
	}
}

func main() {
	var (
		goarch  = flag.String("arch", "", "GOARCH the binaries are for")
		version = flag.String("version", "", "package version")
		daemon  = flag.String("daemon", "", "the built daemon (cmd/tailscaled)")
		cli     = flag.String("cli", "", "the built CLI (cmd/tailscale)")
		pkgDir  = flag.String("pkgdir", "anchras/packaging", "directory with the service, defaults and scripts")
		out     = flag.String("out", "dist/linux", "output directory")
	)
	flag.Parse()
	if *goarch == "" || *version == "" || *daemon == "" || *cli == "" {
		log.Fatal("mkpkg: -arch, -version, -daemon and -cli are required")
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	fs := layout(*daemon, *cli, *pkgDir)
	for _, typ := range []string{"deb", "rpm"} {
		p, err := buildPackage(typ, *goarch, *version, *pkgDir, *out, fs)
		if err != nil {
			log.Fatalf("mkpkg: %s: %v", typ, err)
		}
		fmt.Println(p)
	}
	p, err := buildTarball(*goarch, *version, *out, fs)
	if err != nil {
		log.Fatalf("mkpkg: tarball: %v", err)
	}
	fmt.Println(p)
}

func buildPackage(typ, goarch, version, pkgDir, out string, fs []file) (string, error) {
	var contents files.Contents
	for _, f := range fs {
		t := files.TypeFile
		if f.config {
			t = files.TypeConfigNoReplace
		}
		contents = append(contents, &files.Content{
			Type: t, Source: f.src, Destination: f.dst,
			FileInfo: &files.ContentFileInfo{Mode: f.mode},
		})
	}
	contents, err := files.PrepareForPackager(contents, 0, typ, false)
	if err != nil {
		return "", err
	}
	info := nfpm.WithDefaults(&nfpm.Info{
		Name:        name,
		Arch:        goarch,
		Platform:    "linux",
		Version:     version,
		Maintainer:  "Anchras <support@anchras.com>",
		Description: "The Anchras node: puts this machine on an Anchras private network",
		Homepage:    "https://anchras.com",
		License:     "BSD-3-Clause",
		Overridables: nfpm.Overridables{
			Contents: contents,
			Scripts: nfpm.Scripts{
				PostInstall: filepath.Join(pkgDir, typ+".postinst.sh"),
				PreRemove:   filepath.Join(pkgDir, typ+".prerm.sh"),
				PostRemove:  filepath.Join(pkgDir, typ+".postrm.sh"),
			},
			// As upstream's packages: iptables is nearly always needed for
			// subnet routing and the netfilter rules.
			Depends:    []string{"iptables"},
			Recommends: []string{"iproute2"},
		},
	})
	switch typ {
	case "deb":
		info.Section = "net"
		info.Priority = "extra"
	case "rpm":
		info.Overridables.Recommends = nil // rpm has no iproute2 by that name everywhere
		info.Overridables.RPM.Group = "Network"
	}
	pkg, err := nfpm.Get(typ)
	if err != nil {
		return "", err
	}
	path := filepath.Join(out, pkg.ConventionalFileName(info))
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := pkg.Package(info, f); err != nil {
		return "", err
	}
	return path, f.Close()
}

// buildTarball writes the same files under anchras-node_<version>_<arch>/,
// for systems without deb or rpm.
func buildTarball(goarch, version, out string, fs []file) (string, error) {
	base := fmt.Sprintf("%s_%s_%s", name, version, goarch)
	path := filepath.Join(out, base+".tgz")
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, fl := range fs {
		if err := addFile(tw, filepath.Join(base, fl.dst), fl.src, fl.mode); err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	return path, f.Close()
}

func addFile(tw *tar.Writer, name, src string, mode os.FileMode) error {
	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	fi, err := r.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{
		Name: name, Mode: int64(mode), Size: fi.Size(), ModTime: fi.ModTime(),
		Typeflag: tar.TypeReg, Uname: "root", Gname: "root",
	}); err != nil {
		return err
	}
	_, err = io.Copy(tw, r)
	return err
}
