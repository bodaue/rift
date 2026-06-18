<div align="center">
  <img src="cmd/gui/build/appicon.svg" width="96" alt="Rift" />
  <h1>Rift</h1>
  <p>A desktop proxy client for Linux, built on the <a href="https://github.com/SagerNet/sing-box">sing-box</a> core.</p>
  <img src="https://img.shields.io/badge/license-MIT-d6a86a" alt="MIT" />
  <img src="https://img.shields.io/badge/Go-1.26+-00ADD8" alt="Go" />
</div>

## Features

- **Protocols** — VLESS, Reality, TLS, Vision and WebSocket via sing-box.
- **System-wide TUN** — routes all traffic through the tunnel (gVisor stack, auto-route), not just the browser.
- **Split routing** — send selected regions directly, bypassing the proxy.
- **DNS** — DNS-over-HTTPS through the proxy with FakeIP, plus a direct resolver.
- **Live stats** — real-time throughput and a per-connection inspector (host, destination, route).
- **Profiles** — import nodes from `vless://` links; profiles and settings are persisted.
- **Launch on login** with optional auto-connect.

## Requirements

- A Linux desktop with **GTK 4** and **WebKitGTK 6.0** runtime libraries.
- To build from source: **Go 1.26+**, **Node 20+**, [Task](https://taskfile.dev), `buf` and `wails3`, plus the GTK 4 / WebKitGTK 6.0 development headers (`libgtk-4-dev`, `libwebkitgtk-6.0-dev`).

## Installation

Build from source:

```sh
git clone https://github.com/bodaue/rift.git
cd rift
task build      # builds the daemon and the GUI into ./bin
task install    # installs the binaries, app launcher and icon
```

Then launch **Rift** from the application menu.

## Development

```sh
task proto      # regenerate Go code from .proto
task bindings   # regenerate the Wails TypeScript bindings
task daemon     # build the daemon
task gui        # build the GUI
task icon       # render icons from appicon.svg
```

Project layout:

| Path | Description |
|------|-------------|
| `cmd/riftd`       | privileged daemon: TUN + sing-box core + RPC server |
| `cmd/gui`         | Wails desktop client; manages the daemon as a child process |
| `internal/core`   | sing-box lifecycle and configuration |
| `internal/config` | share-link parsing |
| `internal/store`  | profile and settings persistence |
| `internal/ipc`    | ConnectRPC code generated from `proto/` |

## Built with

[Go](https://go.dev) · [sing-box](https://github.com/SagerNet/sing-box) · [Wails v3](https://github.com/wailsapp/wails) · [Svelte 5](https://svelte.dev) · [ConnectRPC](https://connectrpc.com)

## License

[MIT](LICENSE)
