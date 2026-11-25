# miaupaso

A lightweight desktop and system tray manager for [Tailcat](https://github.com/tailscale/tailcat) Exit Nodes and SOCKS5 proxies, built with Go and [NSGo](https://github.com/nsgo-dev/nsgo).

## Install (Windows)

Using [Scoop](https://scoop.sh):

```sh
scoop install https://github.com/znbang/miaupaso/releases/latest/download/miaupaso.json
```

Or download the zip archive from [GitHub Releases](https://github.com/znbang/miaupaso/releases/latest).

## Features

- **Tailcat Exit Node**
  - Automatically generates and persists a local server key (`default.private.json`) on first start.
  - Displays the active `tc-addr` with a one-click Copy button.
- **SOCKS5 Proxies**
  - Add, edit, delete, start, and stop SOCKS5 proxy endpoints (with delete confirmation and duplicate-name checks).
  - Choose `localhost`, `any`, or any active local interface IPv4/IPv6 address, and enter a port number (auto-detects the next available port starting from `1080` when adding).
  - Validates `tc-addr` syntax and verifies peer reachability (`Ping`) on startup, surfacing connection errors inline.
  - Batch **Start All / Stop All** for configured SOCKS5 proxies.
- **System Tray & Config**
  - Closing the window hides it to the system tray; toggle Exit Node and configured SOCKS5 proxies directly from the tray menu.
  - One-click **Open Config Folder** button in the main window.

## Configuration & Keys

All configuration and key files live in NSGo's app data directory (`cx.DataDir()`, on Windows: `%AppData%\dev.nsgo.miaupaso`):

- `config.json`: Saved SOCKS5 proxy list (`name`, `listen_addr`, `target_addr`).
- `default.private.json`: Auto-generated Exit Node server key.
- `client-default.private.json` *(optional)*: Tailcat client key used when dialing SOCKS5 targets.

## Build & Test

Requires Go (`1.27+`) and GNU Make (on Windows, `Makefile` uses `cmd.exe`):

```sh
# Run tests
go test ./...

# Build Windows x64 package (default target)
make

# Build and copy miaupaso.exe to C:\winapp\bin\ (override with INSTALL_DIR=...)
make install

# Clean build artifacts
make clean
```
