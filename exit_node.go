package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"

	"github.com/tailscale/tailcat"
)

func runExitNodeService(ctx context.Context, ready func(tailcat.Addr)) error {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return fmt.Errorf("讀取 Tailcat 設定目錄失敗：%w", err)
	}
	path := filepath.Join(configDir, "tailcat", "keys", "default.private.json")
	key, err := loadOrCreateExitNodeKey(path)
	if err != nil {
		return err
	}

	info := key.Public
	embedRegion := len(info.Region) > 0
	if !embedRegion && info.RegionID == 0 {
		info.RegionID = -1
	}
	if err := info.Expand(ctx, tailcat.ExpandForServer); err != nil {
		return fmt.Errorf("選擇 Tailcat 中繼站失敗：%w", err)
	}
	if len(info.Region) == 0 || len(info.Region[0].Nodes) == 0 {
		return fmt.Errorf("Tailcat default 伺服器金鑰缺少中繼站設定")
	}
	region := info.Region[0]
	server := &tailcat.Server{
		Key:                 key.Private,
		PresharedKey:        info.PresharedKey,
		DisablePresharedKey: info.PresharedKey.IsZero(),
		Region:              region,
		OnTCP: func(port uint16) func(net.Conn) {
			return exitNodeTCPForward(ctx, net.JoinHostPort("localhost", strconv.Itoa(int(port))))
		},
		OnTCPForward: func(dst netip.AddrPort) func(net.Conn) {
			return exitNodeTCPForward(ctx, dst.String())
		},
		OnUDPForward: func(dst netip.AddrPort) func(tailcat.ConnPacketConn) {
			return func(peer tailcat.ConnPacketConn) {
				local, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(dst))
				if err != nil {
					peer.Close()
					return
				}
				stop := context.AfterFunc(ctx, func() { local.Close() })
				defer stop()
				tailcat.ProxyPacketConns(peer, local)
			}
		},
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := server.Start(); err != nil {
		return fmt.Errorf("啟動 Tailcat Exit Node 失敗：%w", err)
	}
	defer server.Close()

	address := server.TailcatAddr()
	if !embedRegion {
		// Match the CLI's compact address for a region in the public DERP map.
		address = (&tailcat.ConnInfo{
			ServerPublic:      tailcat.NodePublic{NodePublic: key.Private.Public()},
			ServerDiscoPublic: tailcat.DiscoPublicForNode(key.Private),
			PresharedKey:      info.PresharedKey,
			RegionID:          region.RegionID,
		}).Addr()
	}
	ready(address)
	<-ctx.Done()
	return nil
}

func exitNodeTCPForward(ctx context.Context, address string) func(net.Conn) {
	return func(peer net.Conn) {
		local, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
		if err != nil {
			peer.Close()
			return
		}
		stop := context.AfterFunc(ctx, func() { local.Close() })
		defer stop()
		tailcat.ProxyConns(peer, local)
	}
}

// loadOrCreateExitNodeKey loads the Tailcat default server key from path,
// generating and persisting a new key only when the file does not exist.
func loadOrCreateExitNodeKey(path string) (*tailcat.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return createExitNodeKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("讀取 Tailcat default 伺服器金鑰失敗：%w", err)
	}
	return parseExitNodeKey(data)
}

func createExitNodeKey(path string) (*tailcat.PrivateKey, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("建立 Tailcat 金鑰目錄失敗：%w", err)
	}
	generated := tailcat.NewPrivateKey()
	generated.Public.RegionID = -1
	encoded, err := json.MarshalIndent(generated, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("編碼 Tailcat default 伺服器金鑰失敗：%w", err)
	}
	encoded = append(encoded, '\n')

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, fmt.Errorf("讀取 Tailcat default 伺服器金鑰失敗：%w", readErr)
		}
		return parseExitNodeKey(data)
	}
	if err != nil {
		return nil, fmt.Errorf("建立 Tailcat default 伺服器金鑰失敗：%w", err)
	}
	_, writeErr := f.Write(encoded)
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("寫入 Tailcat default 伺服器金鑰失敗：%w", writeErr)
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("儲存 Tailcat default 伺服器金鑰失敗：%w", closeErr)
	}
	return generated, nil
}

func parseExitNodeKey(data []byte) (*tailcat.PrivateKey, error) {
	var key tailcat.PrivateKey
	if err := json.Unmarshal(data, &key); err != nil {
		return nil, fmt.Errorf("解析 Tailcat default 伺服器金鑰失敗：%w", err)
	}
	if key.Private.IsZero() {
		return nil, fmt.Errorf("Tailcat default 伺服器金鑰缺少私密金鑰")
	}
	return &key, nil
}
