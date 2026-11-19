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

const (
	socksHomeServerAddress  = "tcpGFwWCDr0v2inh5zY8Sv-pxIP4Eq4XFSkPqMBGw_6ncLn1o6QmFrWCD8AYLqKKzRd4WDtvYpopntq3UhVBrQbQJyECAEGJ52W2FxWCAIZi3DQMVOjZeJ6_uMF9Pc020Kge1LEgYnzu6SZbN29GFpGQEw"
	socksBentoServerAddress = "tcpGFwWCDwjQEbyiP3lJgx2gKFJua3Ix4zmv0I2dlEElrJpCpaKmFrWCAGv3Sn29QX0enZqxH8a44oZE21PtR7lzs0itWDDhd4KmFxWCAH2R1cQqKJQi4bEYo8VNFPtVrSlwECzb-JFKycvcRMnGFpGQEw"
	socksHomeListen         = ":1080"
	socksBentoListen        = ":1081"
)

type serviceRunner func(context.Context, func(tailcat.Addr)) error

type serviceID string

const (
	socksService      serviceID = "socks-home"
	socksBentoService serviceID = "socks-bento"
	exitNodeService   serviceID = "exit-node"
)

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

func (s serviceSnapshot) label() string {
	switch s.phase {
	case phaseStarting:
		return "啟動中"
	case phaseRunning:
		return "執行中"
	case phaseStopping:
		return "停止中"
	case phaseFailed:
		return "啟動失敗"
	default:
		return "已停止"
	}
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
	mu       sync.Mutex
	services map[serviceID]*managedService
	onChange func()
}

func newServiceManager(onChange func()) *serviceManager {
	return &serviceManager{
		services: map[serviceID]*managedService{
			socksService:      {runner: runSocksHomeService},
			socksBentoService: {runner: runSocksBentoService},
			exitNodeService:   {runner: runExitNodeService},
		},
		onChange: onChange,
	}
}

func (m *serviceManager) snapshot(id serviceID) serviceSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.services[id]
	return serviceSnapshot{phase: s.phase, err: s.err, address: s.address}
}

func (m *serviceManager) start(id serviceID) {
	m.mu.Lock()
	s := m.services[id]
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
	s := m.services[id]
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
	if s.generation != generation {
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
	if s.generation != generation || s.phase != phaseStarting {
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

func runSocksHomeService(ctx context.Context, ready func(tailcat.Addr)) error {
	return runSocksService(ctx, socksHomeServerAddress, socksHomeListen, ready)
}

func runSocksBentoService(ctx context.Context, ready func(tailcat.Addr)) error {
	return runSocksService(ctx, socksBentoServerAddress, socksBentoListen, ready)
}

func runSocksService(ctx context.Context, serverAddress, listenAddress string, ready func(tailcat.Addr)) error {
	pool := newTailcatClients()
	client, err := pool.get(tailcat.Addr(serverAddress))
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		pool.closeAll()
		return fmt.Errorf("無法監聽 SOCKS5 位址 %s：%w", listenAddress, err)
	}
	tracked := newTrackedListener(listener)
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
	go func() { serveErr <- server.Serve(tracked) }()
	ready("")

	select {
	case <-ctx.Done():
		_ = tracked.Close()
		pool.closeAll()
		<-serveErr
		return nil
	case err := <-serveErr:
		_ = tracked.Close()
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
	remote   netip.AddrPort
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
		return client.DialUDP(ctx, destination.remote)
	}
	if destination.toServer || destination.address != "" {
		return client.DialTCPPort(ctx, destination.port)
	}
	return client.DialTCP(ctx, destination.remote)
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

	ip, err := netip.ParseAddr(host)
	if err != nil {
		ips, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if lookupErr != nil {
			return socksTarget{}, lookupErr
		}
		if len(ips) == 0 {
			return socksTarget{}, fmt.Errorf("找不到主機 %q 的 IP 位址", host)
		}
		ip = ips[0]
		for _, candidate := range ips {
			if candidate.Unmap().Is4() {
				ip = candidate
				break
			}
		}
	}
	return socksTarget{remote: netip.AddrPortFrom(ip.Unmap(), port)}, nil
}

type tailcatClients struct {
	mu      sync.Mutex
	clients map[tailcat.Addr]*tailcat.Client
	closed  bool
}

func newTailcatClients() *tailcatClients {
	return &tailcatClients{clients: make(map[tailcat.Addr]*tailcat.Client)}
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
	key, err := loadTailcatClientKey()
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

func loadTailcatClientKey() (*tailcat.PrivateKey, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("讀取 Tailcat 設定目錄失敗：%w", err)
	}
	path := filepath.Join(configDir, "tailcat", "keys", "client-default.private.json")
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

type connSet struct {
	mu     sync.Mutex
	closed bool
	conns  map[net.Conn]struct{}
}

func newConnSet() *connSet { return &connSet{conns: make(map[net.Conn]struct{})} }

func (s *connSet) add(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		_ = conn.Close()
		return false
	}
	s.conns[conn] = struct{}{}
	return true
}

func (s *connSet) remove(conn net.Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
}

func (s *connSet) closeAll() {
	s.mu.Lock()
	s.closed = true
	conns := make([]net.Conn, 0, len(s.conns))
	for conn := range s.conns {
		conns = append(conns, conn)
	}
	s.conns = nil
	s.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

type trackedListener struct {
	net.Listener
	conns *connSet
}

func newTrackedListener(listener net.Listener) *trackedListener {
	return &trackedListener{Listener: listener, conns: newConnSet()}
}

func (l *trackedListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if !l.conns.add(conn) {
		return nil, net.ErrClosed
	}
	return &trackedConn{Conn: conn, owner: l.conns}, nil
}

func (l *trackedListener) Close() error {
	err := l.Listener.Close()
	l.conns.closeAll()
	return err
}

type trackedConn struct {
	net.Conn
	owner *connSet
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.owner.remove(c.Conn)
	return err
}
