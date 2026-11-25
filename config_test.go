package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tailscale/tailcat"
)

func testSampleTcAddr() string {
	priv := tailcat.NewPrivateKey()
	priv.Public.RegionID = 1
	return string(priv.Public.Addr())
}

func TestLoadAndSaveAppConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "miaupaso", "config.json")

	initial, err := loadAppConfig(path)
	if err != nil {
		t.Fatalf("loadAppConfig() missing file error = %v", err)
	}
	if len(initial.SocksProxies) != 0 {
		t.Fatalf("len(initial.SocksProxies) = %d, want 0", len(initial.SocksProxies))
	}

	sampleAddr := testSampleTcAddr()
	want := appConfig{
		SocksProxies: []socksProxyConfig{
			{ID: "1", Name: "custom", ListenAddr: ":2080", TargetAddr: sampleAddr},
		},
	}
	if err := saveAppConfig(path, want); err != nil {
		t.Fatalf("saveAppConfig() error = %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if strings.Contains(string(raw), `"id"`) {
		t.Fatalf("saved config.json unexpectedly contains id field:\n%s", raw)
	}

	got, err := loadAppConfig(path)
	if err != nil {
		t.Fatalf("loadAppConfig() reload error = %v", err)
	}
	if len(got.SocksProxies) != 1 ||
		got.SocksProxies[0].Name != want.SocksProxies[0].Name ||
		got.SocksProxies[0].ListenAddr != want.SocksProxies[0].ListenAddr ||
		got.SocksProxies[0].TargetAddr != want.SocksProxies[0].TargetAddr {
		t.Fatalf("loadAppConfig() reloaded = %+v, want %+v", got, want)
	}
}

func TestNormalizeSocksProxyConfig(t *testing.T) {
	sampleAddr := testSampleTcAddr()
	cfg, err := normalizeSocksProxyConfig("  office  ", "1082", "  "+sampleAddr+" ")
	if err != nil {
		t.Fatalf("normalizeSocksProxyConfig() error = %v", err)
	}
	if cfg.Name != "office" || cfg.ListenAddr != ":1082" || cfg.TargetAddr != sampleAddr {
		t.Fatalf("normalized = %+v", cfg)
	}

	if _, err := normalizeSocksProxyConfig("", ":1082", sampleAddr); err == nil {
		t.Fatal("expected error for empty name")
	}
	if _, err := normalizeSocksProxyConfig("office", "bad-port", sampleAddr); err == nil {
		t.Fatal("expected error for invalid listen address")
	}
	if _, err := normalizeSocksProxyConfig("office", ":1082", "invalid-tc-addr"); err == nil {
		t.Fatal("expected error for invalid tc-addr")
	}
}

func TestSplitAndBuildListenAddr(t *testing.T) {
	host, port := splitListenAddr(":1080")
	if host != "any" || port != "1080" {
		t.Fatalf("splitListenAddr(:1080) = (%q, %q), want (any, 1080)", host, port)
	}
	host, port = splitListenAddr("localhost:1081")
	if host != "localhost" || port != "1081" {
		t.Fatalf("splitListenAddr(localhost:1081) = (%q, %q), want (localhost, 1081)", host, port)
	}
	host, port = splitListenAddr("192.168.1.50:1082")
	if host != "192.168.1.50" || port != "1082" {
		t.Fatalf("splitListenAddr(192.168.1.50:1082) = (%q, %q), want (192.168.1.50, 1082)", host, port)
	}

	got, err := buildListenAddr("localhost", "1080")
	if err != nil || got != "localhost:1080" {
		t.Fatalf("buildListenAddr(localhost, 1080) = (%q, %v)", got, err)
	}
	got, err = buildListenAddr("any", "1081")
	if err != nil || got != ":1081" {
		t.Fatalf("buildListenAddr(any, 1081) = (%q, %v)", got, err)
	}
	got, err = buildListenAddr("192.168.1.50", "1082")
	if err != nil || got != "192.168.1.50:1082" {
		t.Fatalf("buildListenAddr(192.168.1.50, 1082) = (%q, %v)", got, err)
	}
	got, err = buildListenAddr("fd7a:115c:a1e0::1", "1083")
	if err != nil || got != "[fd7a:115c:a1e0::1]:1083" {
		t.Fatalf("buildListenAddr(ipv6, 1083) = (%q, %v)", got, err)
	}
	if _, err := buildListenAddr("localhost", "0"); err == nil {
		t.Fatal("expected error for port 0")
	}
	if _, err := buildListenAddr("localhost", "70000"); err == nil {
		t.Fatal("expected error for port 70000")
	}
}

func TestFindAvailableSocksPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	defer ln.Close()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	proxies := []socksProxyConfig{
		{ListenAddr: "localhost:" + strings.TrimSpace(ln.Addr().String()[len("127.0.0.1:"):])},
	}
	got := findAvailableSocksPort(proxies, busyPort)
	if got == "" || got == strings.TrimSpace(ln.Addr().String()[len("127.0.0.1:"):]) {
		t.Fatalf("findAvailableSocksPort() = %q, should skip busy/configured port %d", got, busyPort)
	}
}

func TestServiceManagerSocksCRUD(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	m := &serviceManager{
		services:     map[serviceID]*managedService{exitNodeService: {}},
		socksConfigs: make(map[string]socksProxyConfig),
		configPath:   cfgPath,
	}

	addr1 := testSampleTcAddr()
	addr2 := testSampleTcAddr()
	added, err := m.addSocks("office", ":1082", addr1)
	if err != nil {
		t.Fatalf("addSocks() error = %v", err)
	}
	if _, err := m.addSocks("Office", ":1083", addr1); err == nil {
		t.Fatal("addSocks() expected duplicate name error, got nil")
	}
	second, err := m.addSocks("lab", ":1083", addr1)
	if err != nil {
		t.Fatalf("addSocks(second) error = %v", err)
	}
	if err := m.updateSocks(second.ID, "office", ":1084", addr1); err == nil {
		t.Fatal("updateSocks() expected duplicate name error, got nil")
	}
	if len(m.socksList()) != 2 {
		t.Fatalf("len(socksList) = %d, want 2", len(m.socksList()))
	}

	if err := m.updateSocks(added.ID, "office-2", "127.0.0.1:1083", addr2); err != nil {
		t.Fatalf("updateSocks() error = %v", err)
	}
	got, ok := m.socksConfig(added.ID)
	if !ok || got.Name != "office-2" || got.ListenAddr != "127.0.0.1:1083" {
		t.Fatalf("updated config = %+v, ok=%v", got, ok)
	}

	m.deleteSocks(added.ID)
	m.deleteSocks(second.ID)
	if len(m.socksList()) != 0 {
		t.Fatalf("len(socksList) after delete = %d, want 0", len(m.socksList()))
	}
}
