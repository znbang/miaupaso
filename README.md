# miaupaso

Simple GUI for [Tailcat](https://github.com/tailscale/tailcat) exit node and SOCKS5 proxies, built with Go and [NSGo](https://github.com/nsgo-dev/nsgo).

## Usage

Connect through a remote **Tailcat Exit Node** using a local **SOCKS5 Proxy**.

1. **Exit Node (remote)**: Turn on **Tailcat Exit Node** and click **Copy** to get its `tc-addr`.
2. **SOCKS5 Proxy (local)**: Click **Add**, paste that `tc-addr`, start the proxy, and point your apps to `socks5://localhost:1080` (or the address and port you chose).

## Install (Windows)

Using [Scoop](https://scoop.sh):

```sh
scoop install https://github.com/znbang/miaupaso/releases/latest/download/miaupaso.json
```

Or download the zip archive from [GitHub Releases](https://github.com/znbang/miaupaso/releases/latest).

## Configuration & Keys

Stored in NSGo's app data directory (`%AppData%\dev.nsgo.miaupaso` on Windows, accessible via **Open Config Folder**):

- `config.json`: Saved SOCKS5 proxies (`name`, `listen_addr`, `target_addr`).
- `default.private.json`: Auto-generated Exit Node server key.
- `client-default.private.json` *(optional)*: Tailcat client key.

## Build & Test

```sh
go test ./...
make          # build dist\miaupaso-<version>-windows_x64
make install  # build and copy miaupaso.exe to C:\winapp\bin\
make clean
```
