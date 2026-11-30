package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/tailscale/tailcat"
)

type socksProxyConfig struct {
	ID         string `json:"-"`
	Name       string `json:"name"`
	ListenAddr string `json:"listen_addr"`
	TargetAddr string `json:"target_addr"`
	Enabled    bool   `json:"enabled,omitzero"`
}

type appConfig struct {
	ExitNodeEnabled bool               `json:"exit_node_enabled,omitzero"`
	SocksProxies    []socksProxyConfig `json:"socks_proxies"`
}

func defaultAppConfig() appConfig {
	return appConfig{
		SocksProxies: []socksProxyConfig{},
	}
}

func loadAppConfig(path string) (appConfig, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaultAppConfig(), nil
	}
	if err != nil {
		return defaultAppConfig(), err
	}
	var cfg appConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return defaultAppConfig(), err
	}
	if cfg.SocksProxies == nil {
		cfg.SocksProxies = []socksProxyConfig{}
	}
	return cfg, nil
}

func saveAppConfig(path string, cfg appConfig) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if cfg.SocksProxies == nil {
		cfg.SocksProxies = []socksProxyConfig{}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".config-*.json.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func normalizeSocksProxyConfig(name, listenAddr, targetAddr string) (socksProxyConfig, error) {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return socksProxyConfig{}, errors.New("請輸入代理名稱")
	}
	cleanListen, err := validateListenAddr(listenAddr)
	if err != nil {
		return socksProxyConfig{}, err
	}
	cleanTarget, err := validateTcAddr(targetAddr)
	if err != nil {
		return socksProxyConfig{}, err
	}
	return socksProxyConfig{
		Name:       cleanName,
		ListenAddr: cleanListen,
		TargetAddr: string(cleanTarget),
	}, nil
}

func validateListenAddr(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("請輸入監聽位址")
	}
	if _, err := strconv.ParseUint(trimmed, 10, 16); err == nil {
		trimmed = ":" + trimmed
	}
	_, portText, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", fmt.Errorf("監聽位址格式無效：%w", err)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return "", fmt.Errorf("監聽連接埠無效：%q", portText)
	}
	return trimmed, nil
}

func splitListenAddr(listenAddr string) (hostMode, port string) {
	host, portText, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return "localhost", ""
	}
	switch strings.ToLower(host) {
	case "":
		return "any", portText
	case "localhost":
		return "localhost", portText
	default:
		return host, portText
	}
}

func buildListenAddr(hostMode, portRaw string) (string, error) {
	portText := strings.TrimSpace(portRaw)
	if portText == "" {
		return "", errors.New("請輸入監聽連接埠")
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return "", errors.New("監聽連接埠無效（須為 1–65535）")
	}
	portStr := strconv.FormatUint(port, 10)
	switch hostMode {
	case "any":
		return ":" + portStr, nil
	case "", "localhost":
		return "localhost:" + portStr, nil
	default:
		return net.JoinHostPort(hostMode, portStr), nil
	}
}

func localListenIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var v4, v6 []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			s := addr.String()
			if _, exists := seen[s]; exists {
				continue
			}
			seen[s] = struct{}{}
			if addr.Is4() {
				v4 = append(v4, s)
			} else {
				v6 = append(v6, s)
			}
		}
	}
	slices.Sort(v4)
	slices.Sort(v6)
	return append(v4, v6...)
}

func findAvailableSocksPort(proxies []socksProxyConfig, start int) string {
	used := make(map[int]struct{}, len(proxies))
	for _, proxy := range proxies {
		_, portText := splitListenAddr(proxy.ListenAddr)
		if p, err := strconv.Atoi(portText); err == nil {
			used[p] = struct{}{}
		}
	}
	for port := start; port <= 65535; port++ {
		if _, exists := used[port]; exists {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err == nil {
			_ = ln.Close()
			return strconv.Itoa(port)
		}
	}
	return strconv.Itoa(start)
}

func validateTcAddr(raw string) (tailcat.Addr, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("請先輸入 tc-addr")
	}
	addr := tailcat.Addr(trimmed)
	if _, err := tailcat.ParseAddr(addr); err != nil {
		return "", fmt.Errorf("tc-addr 格式無效：%w", err)
	}
	return addr, nil
}

func openConfigDir(dir string) error {
	if dir == "" {
		return errors.New("設定目錄未就緒")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer.exe", dir).Start()
	case "darwin":
		return exec.Command("open", dir).Start()
	default:
		return exec.Command("xdg-open", dir).Start()
	}
}
