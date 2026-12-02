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
	"strings"
	"sync"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/net/socks5"
)

type serviceRunner func(context.Context, func(tailcat.Addr)) error

type serviceID string

const (
	exitNodeService serviceID = "exit-node"
)

func socksServiceID(proxyID string) serviceID {
	return serviceID("socks-" + proxyID)
}

type servicePhase uint8

const (
	phaseStopped servicePhase = iota
	phaseStarting
	phaseRunning
	phaseStopping
	phaseFailed
)

type serviceSnapshot struct {
	phase   servicePhase
	err     string
	address tailcat.Addr
}

func (s serviceSnapshot) active() bool {
	return s.phase == phaseStarting || s.phase == phaseRunning
}

type managedService struct {
	runner           serviceRunner
	phase            servicePhase
	err              string
	address          tailcat.Addr
	generation       uint64
	cancel           context.CancelFunc
	restartAfterStop bool
}

type serviceManager struct {
	mu              sync.Mutex
	services        map[serviceID]*managedService
	socksOrder      []string
	socksConfigs    map[string]socksProxyConfig
	nextProxyID     uint64
	exitNodeEnabled bool
	dataDir         string
	configPath      string
	configLoadErr   error
	onChange        func()
}

func newServiceManager(dataDir string, onChange func()) *serviceManager {
	cfgPath := ""
	cfg := defaultAppConfig()
	var loadErr error
	if dataDir != "" {
		cfgPath = filepath.Join(dataDir, "config.json")
		cfg, loadErr = loadAppConfig(cfgPath)
	}
	m := &serviceManager{
		services: map[serviceID]*managedService{
			exitNodeService: {
				runner: func(ctx context.Context, ready func(tailcat.Addr)) error {
					return runExitNodeService(ctx, dataDir, ready)
				},
			},
		},
		socksConfigs:    make(map[string]socksProxyConfig, len(cfg.SocksProxies)),
		exitNodeEnabled: cfg.ExitNodeEnabled,
		dataDir:         dataDir,
		configPath:      cfgPath,
		configLoadErr:   loadErr,
		onChange:        onChange,
	}
	for _, proxy := range cfg.SocksProxies {
		proxy.ID = m.allocProxyIDLocked()
		m.socksOrder = append(m.socksOrder, proxy.ID)
		m.socksConfigs[proxy.ID] = proxy
		m.services[socksServiceID(proxy.ID)] = &managedService{
			runner: m.socksRunner(proxy.ID),
		}
	}
	m.startEnabledServices()
	return m
}

func (m *serviceManager) allocProxyIDLocked() string {
	m.nextProxyID++
	return strconv.FormatUint(m.nextProxyID, 10)
}

func (m *serviceManager) socksRunner(proxyID string) serviceRunner {
	return func(ctx context.Context, ready func(tailcat.Addr)) error {
		cfg, ok := m.socksConfig(proxyID)
		if !ok {
			return errors.New("找不到 SOCKS5 代理設定")
		}
		return runSocksService(ctx, m.dataDir, cfg.TargetAddr, cfg.ListenAddr, ready)
	}
}

func (m *serviceManager) socksConfig(proxyID string) (socksProxyConfig, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.socksConfigs[proxyID]
	return cfg, ok
}

func (m *serviceManager) socksList() []socksProxyConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]socksProxyConfig, 0, len(m.socksOrder))
	for _, id := range m.socksOrder {
		if cfg, ok := m.socksConfigs[id]; ok {
			out = append(out, cfg)
		}
	}
	return out
}

func (m *serviceManager) socksIDs() []serviceID {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]serviceID, 0, len(m.socksOrder))
	for _, id := range m.socksOrder {
		out = append(out, socksServiceID(id))
	}
	return out
}

func (m *serviceManager) configError() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.configLoadErr == nil {
		return ""
	}
	return fmt.Sprintf("設定檔讀取失敗，為避免覆蓋原設定已停用儲存：%v", m.configLoadErr)
}

func (m *serviceManager) saveSnapshotLocked(snapshot appConfig) error {
	if m.configLoadErr != nil {
		return fmt.Errorf("設定檔讀取失敗，為避免覆蓋原設定已停用儲存：%w", m.configLoadErr)
	}
	if m.configPath == "" {
		return nil
	}
	return saveAppConfig(m.configPath, snapshot)
}

func (m *serviceManager) addSocks(name, listenAddr, targetAddr string) (socksProxyConfig, error) {
	cfg, err := normalizeSocksProxyConfig(name, listenAddr, targetAddr)
	if err != nil {
		return socksProxyConfig{}, err
	}
	m.mu.Lock()
	if m.hasDuplicateSocksNameLocked("", cfg.Name) {
		m.mu.Unlock()
		return socksProxyConfig{}, fmt.Errorf("代理名稱「%s」已存在", cfg.Name)
	}
	snapshot := m.persistConfigLocked()
	snapshot.SocksProxies = append(snapshot.SocksProxies, cfg)
	if err := m.saveSnapshotLocked(snapshot); err != nil {
		m.mu.Unlock()
		return socksProxyConfig{}, err
	}
	cfg.ID = m.allocProxyIDLocked()
	m.socksOrder = append(m.socksOrder, cfg.ID)
	m.socksConfigs[cfg.ID] = cfg
	m.services[socksServiceID(cfg.ID)] = &managedService{
		runner: m.socksRunner(cfg.ID),
	}
	m.mu.Unlock()
	m.changed()
	return cfg, nil
}

func (m *serviceManager) updateSocks(proxyID, name, listenAddr, targetAddr string) error {
	cfg, err := normalizeSocksProxyConfig(name, listenAddr, targetAddr)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if _, ok := m.socksConfigs[proxyID]; !ok {
		m.mu.Unlock()
		return errors.New("找不到 SOCKS5 代理設定")
	}
	if m.hasDuplicateSocksNameLocked(proxyID, cfg.Name) {
		m.mu.Unlock()
		return fmt.Errorf("代理名稱「%s」已存在", cfg.Name)
	}
	sid := socksServiceID(proxyID)
	if s := m.services[sid]; s != nil {
		if s.phase == phaseStarting || s.phase == phaseRunning || s.phase == phaseStopping {
			m.mu.Unlock()
			return errors.New("請先停止服務再編輯")
		}
	}
	proxies := make([]socksProxyConfig, 0, len(m.socksOrder))
	for _, id := range m.socksOrder {
		if id == proxyID {
			if existing, ok := m.socksConfigs[id]; ok {
				cfg.Enabled = existing.Enabled
			}
			proxies = append(proxies, cfg)
		} else if existing, ok := m.socksConfigs[id]; ok {
			proxies = append(proxies, existing)
		}
	}
	if err := m.saveSnapshotLocked(appConfig{
		ExitNodeEnabled: m.exitNodeEnabled,
		SocksProxies:    proxies,
	}); err != nil {
		m.mu.Unlock()
		return err
	}
	if s := m.services[sid]; s != nil && s.phase == phaseFailed {
		s.phase = phaseStopped
		s.err = ""
	}
	cfg.ID = proxyID
	m.socksConfigs[proxyID] = cfg
	m.mu.Unlock()
	m.changed()
	return nil
}

func (m *serviceManager) deleteSocks(proxyID string) error {
	m.mu.Lock()
	proxies := make([]socksProxyConfig, 0, len(m.socksOrder))
	for _, id := range m.socksOrder {
		if id != proxyID {
			if existing, ok := m.socksConfigs[id]; ok {
				proxies = append(proxies, existing)
			}
		}
	}
	if err := m.saveSnapshotLocked(appConfig{
		ExitNodeEnabled: m.exitNodeEnabled,
		SocksProxies:    proxies,
	}); err != nil {
		m.mu.Unlock()
		return err
	}
	sid := socksServiceID(proxyID)
	if s := m.services[sid]; s != nil {
		s.generation++
		s.restartAfterStop = false
		if s.cancel != nil {
			s.cancel()
			s.cancel = nil
		}
		delete(m.services, sid)
	}
	delete(m.socksConfigs, proxyID)
	filtered := make([]string, 0, len(m.socksOrder))
	for _, id := range m.socksOrder {
		if id != proxyID {
			filtered = append(filtered, id)
		}
	}
	m.socksOrder = filtered
	m.mu.Unlock()
	m.changed()
	return nil
}

func (m *serviceManager) hasDuplicateSocksNameLocked(excludeID, name string) bool {
	for id, existing := range m.socksConfigs {
		if id != excludeID && strings.EqualFold(existing.Name, name) {
			return true
		}
	}
	return false
}

func (m *serviceManager) persistConfigLocked() appConfig {
	proxies := make([]socksProxyConfig, 0, len(m.socksOrder))
	for _, id := range m.socksOrder {
		if cfg, ok := m.socksConfigs[id]; ok {
			proxies = append(proxies, cfg)
		}
	}
	return appConfig{
		ExitNodeEnabled: m.exitNodeEnabled,
		SocksProxies:    proxies,
	}
}

func (m *serviceManager) setServiceEnabledLocked(id serviceID, enabled bool) bool {
	if id == exitNodeService {
		if m.exitNodeEnabled == enabled {
			return false
		}
		m.exitNodeEnabled = enabled
		return true
	}
	if proxyID, ok := strings.CutPrefix(string(id), "socks-"); ok {
		if cfg, exists := m.socksConfigs[proxyID]; exists {
			if cfg.Enabled == enabled {
				return false
			}
			cfg.Enabled = enabled
			m.socksConfigs[proxyID] = cfg
			return true
		}
	}
	return false
}

func (m *serviceManager) startEnabledServices() {
	m.mu.Lock()
	var toStart []serviceID
	if m.exitNodeEnabled {
		toStart = append(toStart, exitNodeService)
	}
	for _, id := range m.socksOrder {
		if m.socksConfigs[id].Enabled {
			toStart = append(toStart, socksServiceID(id))
		}
	}
	m.mu.Unlock()
	for _, id := range toStart {
		m.startService(id, false)
	}
}

func (m *serviceManager) snapshot(id serviceID) serviceSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.services[id]
	if s == nil {
		return serviceSnapshot{}
	}
	return serviceSnapshot{phase: s.phase, err: s.err, address: s.address}
}

func (m *serviceManager) start(id serviceID) {
	m.startService(id, true)
}

func (m *serviceManager) startService(id serviceID, persist bool) {
	m.mu.Lock()
	if persist && m.setServiceEnabledLocked(id, true) {
		_ = m.saveSnapshotLocked(m.persistConfigLocked())
	}
	s := m.services[id]
	if s == nil {
		m.mu.Unlock()
		return
	}
	if s.phase == phaseStarting || s.phase == phaseRunning {
		m.mu.Unlock()
		return
	}
	if s.phase == phaseStopping {
		s.restartAfterStop = true
		m.mu.Unlock()
		m.changed()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.generation++
	generation := s.generation
	s.cancel = cancel
	s.phase = phaseStarting
	s.err = ""
	s.restartAfterStop = false
	m.mu.Unlock()
	m.changed()
	go m.run(ctx, id, generation, s.runner)
}

func (m *serviceManager) stop(id serviceID) {
	m.mu.Lock()
	if m.setServiceEnabledLocked(id, false) {
		_ = m.saveSnapshotLocked(m.persistConfigLocked())
	}
	s := m.services[id]
	if s == nil {
		m.mu.Unlock()
		return
	}
	s.restartAfterStop = false
	if s.phase == phaseStarting || s.phase == phaseRunning {
		s.phase = phaseStopping
		if s.cancel != nil {
			s.cancel()
		}
	}
	m.mu.Unlock()
	m.changed()
}

func (m *serviceManager) stopAll() {
	m.mu.Lock()
	for _, s := range m.services {
		s.restartAfterStop = false
		if s.phase == phaseStarting || s.phase == phaseRunning {
			s.phase = phaseStopping
			if s.cancel != nil {
				s.cancel()
			}
		}
	}
	m.mu.Unlock()
	m.changed()
}

func (m *serviceManager) run(ctx context.Context, id serviceID, generation uint64, runner serviceRunner) {
	err := runner(ctx, func(address tailcat.Addr) { m.ready(id, generation, address) })

	m.mu.Lock()
	s := m.services[id]
	if s == nil || s.generation != generation {
		m.mu.Unlock()
		return
	}
	stopped := ctx.Err() != nil
	s.cancel()
	s.cancel = nil
	s.address = ""
	if s.restartAfterStop && stopped {
		s.restartAfterStop = false
		nextCtx, cancel := context.WithCancel(context.Background())
		s.generation++
		nextGeneration := s.generation
		s.cancel = cancel
		s.phase = phaseStarting
		s.err = ""
		m.mu.Unlock()
		m.changed()
		go m.run(nextCtx, id, nextGeneration, runner)
		return
	}
	if stopped || err == nil {
		s.phase = phaseStopped
		s.err = ""
	} else {
		s.phase = phaseFailed
		s.err = err.Error()
	}
	s.restartAfterStop = false
	m.mu.Unlock()
	m.changed()
}

func (m *serviceManager) ready(id serviceID, generation uint64, address tailcat.Addr) {
	m.mu.Lock()
	s := m.services[id]
	if s == nil || s.generation != generation || s.phase != phaseStarting {
		m.mu.Unlock()
		return
	}
	s.phase = phaseRunning
	s.address = address
	m.mu.Unlock()
	m.changed()
}

func (m *serviceManager) changed() {
	if m.onChange != nil {
		m.onChange()
	}
}

func runSocksService(ctx context.Context, dataDir, serverAddress, listenAddress string, ready func(tailcat.Addr)) error {
	addr, err := validateTcAddr(serverAddress)
	if err != nil {
		return err
	}
	pool := newTailcatClients(dataDir)
	client, err := pool.get(addr)
	if err != nil {
		return err
	}
	stopPing := context.AfterFunc(ctx, func() { pool.closeAll() })
	_, pingErr := client.Ping(ctx)
	stopPing()
	if ctx.Err() != nil {
		pool.closeAll()
		return nil
	}
	if pingErr != nil {
		pool.closeAll()
		return fmt.Errorf("無法連線至 tc-addr：%w", pingErr)
	}
	listener, err := listenSocks(listenAddress)
	if err != nil {
		pool.closeAll()
		return fmt.Errorf("無法監聽 SOCKS5 位址 %s：%w", listenAddress, err)
	}
	server := &socks5.Server{
		Logf: func(string, ...any) {},
		Dialer: func(dialCtx context.Context, network, address string) (net.Conn, error) {
			// socks5.Server gives each dial only five seconds. A WireGuard
			// handshake can need longer after packet loss, so match the CLI's
			// more generous dial budget instead of failing new connections.
			dialCtx, cancel := context.WithTimeout(context.WithoutCancel(dialCtx), 15*time.Second)
			defer cancel()
			return dialSocksTarget(dialCtx, network, address, client, pool)
		},
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	ready("")

	select {
	case <-ctx.Done():
		_ = listener.Close()
		pool.closeAll()
		<-serveErr
		return nil
	case err := <-serveErr:
		_ = listener.Close()
		pool.closeAll()
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("SOCKS5 服務已停止：%w", err)
	}
}

type socksTarget struct {
	toServer bool
	address  tailcat.Addr
	port     uint16
	remotes  []netip.AddrPort
}

func dialSocksTarget(ctx context.Context, network, address string, server *tailcat.Client, clients *tailcatClients) (net.Conn, error) {
	destination, err := classifySocksTarget(ctx, address)
	if err != nil {
		return nil, err
	}
	client := server
	if destination.address != "" {
		client, err = clients.get(destination.address)
		if err != nil {
			return nil, err
		}
	}
	if network == "udp" {
		if destination.toServer || destination.address != "" {
			return client.DialUDPPort(ctx, destination.port)
		}
		return client.DialUDP(ctx, destination.remotes[0])
	}
	if destination.toServer || destination.address != "" {
		return client.DialTCPPort(ctx, destination.port)
	}
	if len(destination.remotes) == 1 {
		return client.DialTCP(ctx, destination.remotes[0])
	}
	var lastErr error
	for i, remote := range destination.remotes {
		attemptCtx := ctx
		var cancel context.CancelFunc
		if i < len(destination.remotes)-1 {
			attemptCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
		}
		conn, err := client.DialTCP(attemptCtx, remote)
		if cancel != nil {
			cancel()
		}
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func classifySocksTarget(ctx context.Context, address string) (socksTarget, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return socksTarget{}, err
	}
	portValue, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return socksTarget{}, fmt.Errorf("無效的 SOCKS 目的連接埠 %q：%w", portText, err)
	}
	port := uint16(portValue)
	if host == "server.tailcat" || host == "" {
		return socksTarget{toServer: true, port: port}, nil
	}
	if strings.HasPrefix(host, "tc") && !strings.Contains(host, ".") {
		addr := tailcat.Addr(host)
		if _, err := tailcat.ParseAddr(addr); err == nil {
			return socksTarget{address: addr, port: port}, nil
		}
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		return socksTarget{remotes: []netip.AddrPort{netip.AddrPortFrom(ip.Unmap(), port)}}, nil
	}
	ips, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if lookupErr != nil {
		return socksTarget{}, lookupErr
	}
	if len(ips) == 0 {
		return socksTarget{}, fmt.Errorf("找不到主機 %q 的 IP 位址", host)
	}
	var v4, v6 []netip.AddrPort
	for _, candidate := range ips {
		unmapped := candidate.Unmap()
		ap := netip.AddrPortFrom(unmapped, port)
		if unmapped.Is4() {
			v4 = append(v4, ap)
		} else {
			v6 = append(v6, ap)
		}
	}
	return socksTarget{remotes: append(v4, v6...)}, nil
}

type tailcatClients struct {
	mu      sync.Mutex
	dataDir string
	clients map[tailcat.Addr]*tailcat.Client
	closed  bool
}

func newTailcatClients(dataDir string) *tailcatClients {
	return &tailcatClients{
		dataDir: dataDir,
		clients: make(map[tailcat.Addr]*tailcat.Client),
	}
}

func (p *tailcatClients) get(address tailcat.Addr) (*tailcat.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, net.ErrClosed
	}
	if client := p.clients[address]; client != nil {
		return client, nil
	}
	client := tailcat.NewClient(address)
	client.Logf = func(string, ...any) {}
	key, err := loadTailcatClientKey(p.dataDir)
	if err != nil {
		return nil, err
	}
	if key != nil {
		client.Key = key.Private
	}
	p.clients[address] = client
	return client, nil
}

func (p *tailcatClients) closeAll() {
	p.mu.Lock()
	p.closed = true
	clients := make([]*tailcat.Client, 0, len(p.clients))
	for _, client := range p.clients {
		clients = append(clients, client)
	}
	p.clients = nil
	p.mu.Unlock()
	for _, client := range clients {
		_ = client.Close()
	}
}

func loadTailcatClientKey(dataDir string) (*tailcat.PrivateKey, error) {
	if dataDir == "" {
		return nil, nil
	}
	path := filepath.Join(dataDir, "client-default.private.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("讀取 Tailcat 用戶端金鑰失敗：%w", err)
	}
	var key tailcat.PrivateKey
	if err := json.Unmarshal(data, &key); err != nil {
		return nil, fmt.Errorf("解析 Tailcat 用戶端金鑰失敗：%w", err)
	}
	return &key, nil
}

func listenSocks(listenAddress string) (net.Listener, error) {
	host, port, err := net.SplitHostPort(listenAddress)
	if err != nil || !strings.EqualFold(host, "localhost") {
		return net.Listen("tcp", listenAddress)
	}
	v4, err4 := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", port))
	if err4 == nil {
		if port == "0" {
			if _, p, perr := net.SplitHostPort(v4.Addr().String()); perr == nil {
				port = p
			}
		}
		v6, err6 := net.Listen("tcp6", net.JoinHostPort("::1", port))
		if err6 != nil {
			return v4, nil
		}
		return newMultiListener(v4, v6), nil
	}
	v6, err6 := net.Listen("tcp6", net.JoinHostPort("::1", port))
	if err6 != nil {
		return nil, err4
	}
	return v6, nil
}

type acceptResult struct {
	conn net.Conn
	err  error
}

type multiListener struct {
	listeners []net.Listener
	acceptCh  chan acceptResult
	done      chan struct{}
	closeOnce sync.Once
}

func newMultiListener(listeners ...net.Listener) *multiListener {
	m := &multiListener{
		listeners: listeners,
		acceptCh:  make(chan acceptResult, len(listeners)),
		done:      make(chan struct{}),
	}
	for _, ln := range listeners {
		go func() {
			for {
				conn, err := ln.Accept()
				select {
				case m.acceptCh <- acceptResult{conn: conn, err: err}:
					if err != nil {
						return
					}
				case <-m.done:
					if conn != nil {
						_ = conn.Close()
					}
					return
				}
			}
		}()
	}
	return m
}

func (m *multiListener) Accept() (net.Conn, error) {
	select {
	case res := <-m.acceptCh:
		return res.conn, res.err
	case <-m.done:
		return nil, net.ErrClosed
	}
}

func (m *multiListener) Close() error {
	var firstErr error
	m.closeOnce.Do(func() {
		close(m.done)
		for _, ln := range m.listeners {
			if err := ln.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	})
	return firstErr
}

func (m *multiListener) Addr() net.Addr {
	return m.listeners[0].Addr()
}
