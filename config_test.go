package main

import (
	"context"
	"io"
	"net"
	"net/netip"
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
	host, port = splitListenAddr("0.0.0.0:1080")
	if host != "0.0.0.0" || port != "1080" {
		t.Fatalf("splitListenAddr(0.0.0.0:1080) = (%q, %q), want (0.0.0.0, 1080)", host, port)
	}
	host, port = splitListenAddr("[::]:1080")
	if host != "::" || port != "1080" {
		t.Fatalf("splitListenAddr([::]:1080) = (%q, %q), want (::, 1080)", host, port)
	}
	host, port = splitListenAddr("localhost:1081")
	if host != "localhost" || port != "1081" {
		t.Fatalf("splitListenAddr(localhost:1081) = (%q, %q), want (localhost, 1081)", host, port)
	}
	host, port = splitListenAddr("127.0.0.1:1081")
	if host != "127.0.0.1" || port != "1081" {
		t.Fatalf("splitListenAddr(127.0.0.1:1081) = (%q, %q), want (127.0.0.1, 1081)", host, port)
	}
	host, port = splitListenAddr("[::1]:1081")
	if host != "::1" || port != "1081" {
		t.Fatalf("splitListenAddr([::1]:1081) = (%q, %q), want (::1, 1081)", host, port)
	}
	host, port = splitListenAddr("192.168.1.50:1082")
	if host != "192.168.1.50" || port != "1082" {
		t.Fatalf("splitListenAddr(192.168.1.50:1082) = (%q, %q), want (192.168.1.50, 1082)", host, port)
	}

	got, err := buildListenAddr("localhost", "1080")
	if err != nil || got != "localhost:1080" {
		t.Fatalf("buildListenAddr(localhost, 1080) = (%q, %v)", got, err)
	}
	got, err = buildListenAddr("127.0.0.1", "1080")
	if err != nil || got != "127.0.0.1:1080" {
		t.Fatalf("buildListenAddr(127.0.0.1, 1080) = (%q, %v)", got, err)
	}
	got, err = buildListenAddr("::1", "1080")
	if err != nil || got != "[::1]:1080" {
		t.Fatalf("buildListenAddr(::1, 1080) = (%q, %v)", got, err)
	}
	got, err = buildListenAddr("any", "1081")
	if err != nil || got != ":1081" {
		t.Fatalf("buildListenAddr(any, 1081) = (%q, %v)", got, err)
	}
	got, err = buildListenAddr("0.0.0.0", "1081")
	if err != nil || got != "0.0.0.0:1081" {
		t.Fatalf("buildListenAddr(0.0.0.0, 1081) = (%q, %v)", got, err)
	}
	got, err = buildListenAddr("::", "1081")
	if err != nil || got != "[::]:1081" {
		t.Fatalf("buildListenAddr(::, 1081) = (%q, %v)", got, err)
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

	if err := m.deleteSocks(added.ID); err != nil {
		t.Fatalf("deleteSocks(added) error = %v", err)
	}
	if err := m.deleteSocks(second.ID); err != nil {
		t.Fatalf("deleteSocks(second) error = %v", err)
	}
	if len(m.socksList()) != 0 {
		t.Fatalf("len(socksList) after delete = %d, want 0", len(m.socksList()))
	}
}

func TestServiceManagerProtectsCorruptConfig(t *testing.T) {
	dataDir := t.TempDir()
	cfgPath := filepath.Join(dataDir, "config.json")
	original := []byte("{invalid json")
	if err := os.WriteFile(cfgPath, original, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	m := newServiceManager(dataDir, nil)
	if m.configError() == "" {
		t.Fatal("expected non-empty configError() for corrupt config.json")
	}

	if _, err := m.addSocks("office", ":1082", testSampleTcAddr()); err == nil {
		t.Fatal("addSocks() expected error when config.json failed to load, got nil")
	}
	if len(m.socksList()) != 0 {
		t.Fatalf("len(socksList) = %d, want 0 after failed add", len(m.socksList()))
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(after) != string(original) {
		t.Fatalf("config.json was overwritten: got %q, want %q", after, original)
	}
}

func TestServiceManagerSaveFailureDoesNotMutateMemory(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	m := &serviceManager{
		services:     map[serviceID]*managedService{exitNodeService: {}},
		socksConfigs: make(map[string]socksProxyConfig),
		configPath:   cfgPath,
	}

	addr := testSampleTcAddr()
	added, err := m.addSocks("office", ":1082", addr)
	if err != nil {
		t.Fatalf("addSocks() error = %v", err)
	}

	// Replace configPath with a directory so os.Rename fails on save.
	if err := os.Remove(cfgPath); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := os.Mkdir(cfgPath, 0o700); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}

	if _, err := m.addSocks("lab", ":1083", addr); err == nil {
		t.Fatal("addSocks() expected save error, got nil")
	}
	if len(m.socksList()) != 1 {
		t.Fatalf("len(socksList) = %d, want 1 after failed add", len(m.socksList()))
	}

	if err := m.updateSocks(added.ID, "office-2", ":1084", addr); err == nil {
		t.Fatal("updateSocks() expected save error, got nil")
	}
	if got, ok := m.socksConfig(added.ID); !ok || got.Name != "office" || got.ListenAddr != ":1082" {
		t.Fatalf("socksConfig() mutated on failed update: %+v", got)
	}

	if err := m.deleteSocks(added.ID); err == nil {
		t.Fatal("deleteSocks() expected save error, got nil")
	}
	if len(m.socksList()) != 1 {
		t.Fatalf("len(socksList) = %d, want 1 after failed delete", len(m.socksList()))
	}
}

func TestServiceManagerPersistsAndRestoresEnabledState(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	blockRunner := func(ctx context.Context, ready func(tailcat.Addr)) error {
		ready(tailcat.Addr("test-addr"))
		<-ctx.Done()
		return ctx.Err()
	}

	m := &serviceManager{
		services: map[serviceID]*managedService{
			exitNodeService: {runner: blockRunner},
		},
		socksConfigs: make(map[string]socksProxyConfig),
		configPath:   cfgPath,
	}

	added, err := m.addSocks("office", ":1082", testSampleTcAddr())
	if err != nil {
		t.Fatalf("addSocks() error = %v", err)
	}
	sid := socksServiceID(added.ID)
	m.services[sid].runner = blockRunner

	m.start(exitNodeService)
	m.start(sid)

	saved, err := loadAppConfig(cfgPath)
	if err != nil {
		t.Fatalf("loadAppConfig() error = %v", err)
	}
	if !saved.ExitNodeEnabled || len(saved.SocksProxies) != 1 || !saved.SocksProxies[0].Enabled {
		t.Fatalf("saved enabled state = %+v, want both enabled", saved)
	}

	// stopAll (used on quit) must preserve enabled state in config.json.
	m.stopAll()
	afterQuit, err := loadAppConfig(cfgPath)
	if err != nil {
		t.Fatalf("loadAppConfig() after stopAll error = %v", err)
	}
	if !afterQuit.ExitNodeEnabled || !afterQuit.SocksProxies[0].Enabled {
		t.Fatalf("stopAll() cleared persisted enabled state: %+v", afterQuit)
	}

	// Explicit stop clears only that service's enabled state.
	m.stop(exitNodeService)
	afterStop, err := loadAppConfig(cfgPath)
	if err != nil {
		t.Fatalf("loadAppConfig() after stop error = %v", err)
	}
	if afterStop.ExitNodeEnabled || !afterStop.SocksProxies[0].Enabled {
		t.Fatalf("stop(exitNode) state = %+v, want exitNode=false and socks=true", afterStop)
	}

	// Restoring on a new manager starts only previously enabled services.
	started := make(map[serviceID]bool)
	m2 := &serviceManager{
		services: map[serviceID]*managedService{
			exitNodeService: {runner: func(ctx context.Context, ready func(tailcat.Addr)) error {
				started[exitNodeService] = true
				return blockRunner(ctx, ready)
			}},
		},
		socksConfigs:    make(map[string]socksProxyConfig),
		exitNodeEnabled: afterStop.ExitNodeEnabled,
		configPath:      cfgPath,
	}
	for _, proxy := range afterStop.SocksProxies {
		proxy.ID = m2.allocProxyIDLocked()
		m2.socksOrder = append(m2.socksOrder, proxy.ID)
		m2.socksConfigs[proxy.ID] = proxy
		psid := socksServiceID(proxy.ID)
		m2.services[psid] = &managedService{
			runner: func(ctx context.Context, ready func(tailcat.Addr)) error {
				started[psid] = true
				return blockRunner(ctx, ready)
			},
		}
	}
	m2.startEnabledServices()
	defer m2.stopAll()

	if m2.snapshot(exitNodeService).active() {
		t.Fatal("exitNodeService should not be active after restore")
	}
	if !m2.snapshot(socksServiceID("1")).active() {
		t.Fatal("enabled socks service should be active after restore")
	}
}

func TestTrackedListenerPreservesCloseWrite(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	tracked := newTrackedListener(ln)
	defer tracked.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := tracked.Accept()
		if err == nil {
			accepted <- c
		}
	}()

	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("net.Dial() error = %v", err)
	}
	defer client.Close()

	serverConn := <-accepted
	defer serverConn.Close()

	hc, ok := serverConn.(interface{ CloseWrite() error })
	if !ok {
		t.Fatal("trackedListener.Accept() conn does not implement CloseWrite()")
	}
	if _, err := serverConn.Write([]byte("ping")); err != nil {
		t.Fatalf("serverConn.Write() error = %v", err)
	}
	if err := hc.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite() error = %v", err)
	}

	got, err := io.ReadAll(client)
	if err != nil {
		t.Fatalf("io.ReadAll(client) error = %v", err)
	}
	if string(got) != "ping" {
		t.Fatalf("client read = %q, want %q", got, "ping")
	}
}

func TestClassifySocksTargetIPv4AndHostnames(t *testing.T) {
	dst, err := classifySocksTarget(t.Context(), "10.0.0.1:443")
	if err != nil {
		t.Fatalf("classifySocksTarget(ip) error = %v", err)
	}
	if len(dst.remotes) != 1 || dst.remotes[0] != netip.MustParseAddrPort("10.0.0.1:443") {
		t.Fatalf("classifySocksTarget(ip) remotes = %+v", dst.remotes)
	}

	dst, err = classifySocksTarget(t.Context(), "localhost:8080")
	if err != nil {
		t.Fatalf("classifySocksTarget(localhost) error = %v", err)
	}
	if len(dst.remotes) == 0 || !dst.remotes[0].Addr().Is4() {
		t.Fatalf("classifySocksTarget(localhost) expected IPv4-first remotes, got %+v", dst.remotes)
	}
}
