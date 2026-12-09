# The Anchras client fork

This repository is `github.com/Anchras/client`, a fork of
[tailscale/tailscale](https://github.com/tailscale/tailscale). It builds the
node that Anchras machines and people's devices run on an Anchras private
network, as decided in Anchras Platform's ADR-075 §4. The fork keeps the BSD-3
licence and every upstream notice, and adds no copyleft code.

## Rules for the fork

- **The module path stays `tailscale.com`.** Anchras Platform's server and
  agent switch to the fork with one `replace tailscale.com =>
  github.com/Anchras/client <version>` line, and nothing else changes.
- **Patches stay small and upstream-shaped.** Each one is a single commit with
  a test that fails without it, so a rebase onto the next upstream release
  shows exactly what Anchras carries. A patch that would help everyone is
  offered upstream too.
- **Anchras-only code lives in `anchras/`** (plus
  `.github/workflows/anchras.yml`), so upstream files conflict only where a
  patch really changes them.

## Branches

| Branch | Holds |
| --- | --- |
| `main` | upstream's `main`, untouched (the fork's default branch) |
| `anchras/v<upstream release>` | the Anchras line for one qualified upstream release: upstream's tag plus the Anchras commits. `anchras/v1.98.10` is the first. |
| other `anchras/…` branches | work in progress, merged into the release line by pull request |

Nothing is pushed straight to a release line. To move to a new upstream
release: create `anchras/v<new>` from upstream's tag, cherry-pick the
Anchras commits of the previous line onto it, let CI qualify it, then point
Platform's `replace` at it.

## What CI builds

`.github/workflows/anchras.yml` runs on every pull request into an
`anchras/…` branch and on every push to a release line (`anchras/v…`), on
GitHub-hosted runners:

| Job | Does | Artifact |
| --- | --- | --- |
| `test` | the Anchras code and the packages the Anchras patches touch, plus the repository's licence and package-doc checks | none |
| `linux-packages` (amd64, arm64) | builds `anchras-node` deb, rpm and tgz, installs the deb on the runner, starts the service and checks that its LocalAPI answers; installs the rpm in a Fedora container (amd64) | `anchras-node-linux-<arch>` |
| `macos-engine` | builds `AnchrasEngine.xcframework` on an Intel macOS runner and links and runs the C and Swift smoke checks against its x86_64 slice (run `anchras/build-macos-engine.sh` on an Apple silicon Mac for the arm64 ones) | `anchras-engine-macos` |

Nothing is signed or notarized here. The Linux packages are unsigned and
served from no repository yet; the macOS library is signed as part of the app
extension that links it.

Locally:

```sh
anchras/build-linux-packages.sh amd64       # → dist/linux
anchras/build-macos-engine.sh               # → dist/macos (macOS with Xcode)
```

CI builds with the standard Go release that Anchras Platform pins (its
`go.work`), not Tailscale's patched toolchain in `./tool/go`, so the agent's
embedded node and these binaries come from one compiler.

## `anchras-node` on Linux

The packages install the upstream daemon and CLI under Anchras names, laid
out so that they run beside an official Tailscale install without touching
its files, socket, state, UDP port or interface:

| Path | Is |
| --- | --- |
| `/usr/sbin/anchras-node` | the daemon (`cmd/tailscaled`) |
| `/usr/bin/anchras-node-cli` | the CLI (`cmd/tailscale`, installed as `/usr/libexec/anchras-node/cli`), pointed at the daemon's socket |
| `/lib/systemd/system/anchras-node.service` | state in `/var/lib/anchras-node`, socket `/run/anchras-node/anchras-node.sock` |
| `/etc/default/anchras-node` | `PORT="41642"`, `TUN="anchras0"`, extra `FLAGS` |

As with upstream's deb, installing the package does not enable the service:
`systemctl enable --now anchras-node`, then
`anchras-node-cli up --login-server=<the Anchras coordination URL>`.

The CLI's own help text still says "tailscale": branding, the default
coordination URL and the `anchras` CLI's network subcommands are later
patches (ADR-075 §4), not part of this engine-only first step.

## The macOS engine: `AnchrasEngine.xcframework`

The Anchras Mac app's network extension (Platform ADR-082 §2, ADA-2397) is an
`NEPacketTunnelProvider` system extension that runs this fork's engine as the
Mac's one overlay node. The agent then attaches to the engine's LocalAPI
instead of starting its own `tsnet` (ADR-076 §7 case 1).

**The shape: a Go `c-archive` static library, universal (arm64 + x86_64),
wrapped in an xcframework with a C header and a Swift module map.** Why:

- **The engine has to run inside the extension's process.** A packet tunnel
  provider receives its packets on a utun file descriptor that exists only in
  its own process, and macOS applies the tunnel's addresses, routes and DNS
  only through that provider's `setTunnelNetworkSettings`. A separate
  `tailscaled` process cannot do either, so a daemon binary is the wrong
  artifact; a library the extension links is the right one.
- **A static library, not a framework or a dylib.** A Go `c-shared` dylib
  would need its own signing, embedding and load-path handling inside a
  system extension, for nothing gained: one Go runtime per process is all the
  extension needs. A static archive links into the extension's executable and
  is covered by the app's existing signing (`desktop/macos/SIGNING.md`).
- **An xcframework** is the container Xcode and SwiftPM take for a binary
  library (`.binaryTarget`), and it carries the header and module map, so the
  Swift side writes `import AnchrasEngine` and nothing else.
- **Not gomobile.** gomobile's bind output targets apps calling Go objects;
  this engine needs only four C functions, and a plain `c-archive` keeps the
  build to `go build` plus Xcode's standard tools.
- **Not upstream's macOS code.** Tailscale's own macOS network extension is
  closed source, so its Go-to-Swift bridge is not in this repository.
  `anchras/engine` is that bridge, written against the same open packages
  `tailscaled` uses (`wgengine`, `ipnlocal`, `ipnserver`, `netstack`).

What it does (`anchras/engine`, C API in
`anchras/cmd/anchras-engine/include/AnchrasEngine.h`):

- `AnchrasEngineStart(config_json, tun_fd, settings, log, ctx)` runs the node
  on the provider's utun descriptor and serves the LocalAPI on a Unix socket
  the agent can reach. The settings callback receives the whole tunnel
  configuration (addresses, routes, excluded routes, MTU, DNS servers, search
  and match domains) as JSON every time it changes, ready to become
  `NEPacketTunnelNetworkSettings`. Router and DNS changes are merged into one
  value, because the extension replaces its whole configuration on each call.
- `AnchrasEngineStop`, `AnchrasEngineVersion`, `AnchrasEngineFreeString`.
- It uploads no logs (`envknob.SetNoLogsNoSupport`); log lines go to the
  callback, for the extension's `os_log`.
- Login, prefs and everything else go through the LocalAPI, so the agent, the
  app and the CLI drive this node the way they drive `tailscaled`.

It links against `CoreFoundation`, `Security`, `IOKit` and `libresolv`; the
module map declares them. The minimum macOS is 14, matching the app.

`anchras/engine`'s tests run the engine against a test control server through
its LocalAPI only and check the settings the host receives; they run on Linux
and macOS. What they cannot check is a real utun: creating one needs a
provider (or root). The first real-Mac run of the extension is ADA-2397's.

## Licence

BSD-3-Clause, as upstream: see [LICENSE](../LICENSE). Anchras's additions
are under the same licence.
