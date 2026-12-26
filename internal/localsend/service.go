package localsend

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// ServiceConfig configures the full LocalSend v2.1 engine.
type ServiceConfig struct {
	Cert              tls.Certificate
	Hooks             Hooks
	Port              int        // defaults to DefaultPort (53317)
	MulticastAddr     netip.Addr // defaults to 224.0.0.167
	MulticastPort     int        // defaults to DefaultPort (53317)
	AllowLoopback     bool
	DeviceTTL         time.Duration
	IdleTimeout       time.Duration
	JSONReadTimeout   time.Duration
	ApprovalTimeout   time.Duration
	PortRetryInterval time.Duration
	MaxConns          int
	// ScanHosts optionally supplies LAN IPv4 hosts to probe via GET /info
	// when a window is open and we are not announcing.
	ScanHosts func(prefix netip.Prefix, self netip.Addr) []netip.Addr
}

type activeNet struct {
	netw      Network
	tcpLn     net.Listener
	httpSrv   *http.Server
	tcpPort   int
	mcastDone chan struct{}
	cancel    context.CancelFunc
	portTaken bool
	lastRetry time.Time
}

// Service manages LocalSend discovery, HTTPS receiving, and pinned HTTPS sending.
type Service struct {
	cfg           ServiceConfig
	port          int
	multicastAddr netip.Addr
	multicastPort int
	portRetry     time.Duration
	maxConns      int
	allowLoopback bool
	tlsCfg        *tls.Config
	server        *Server
	client        *Client
	devices       *deviceStore

	mu         sync.Mutex
	active     map[netip.Addr]*activeNet
	networks   []Network
	announceOn bool
	portTaken  bool
	lastLook   time.Time
	lastScan   time.Time
	scanBusy   bool
	scanKey    string
	ctx        context.Context
	wg         sync.WaitGroup
}

// NewService constructs a Service. Call Start(ctx) to run background loops.
func NewService(cfg ServiceConfig) *Service {
	port := cfg.Port
	if port <= 0 {
		port = DefaultPort
	}
	maddr := cfg.MulticastAddr
	if !maddr.IsValid() {
		maddr = netip.MustParseAddr(DefaultMulticastAddr)
	}
	mport := cfg.MulticastPort
	if mport <= 0 {
		mport = DefaultPort
	}
	portRetry := cfg.PortRetryInterval
	if portRetry <= 0 {
		portRetry = DefaultPortRetry
	}
	maxConns := cfg.MaxConns
	if maxConns <= 0 {
		maxConns = MaxConnsPerListener
	}
	svc := &Service{
		cfg:           cfg,
		port:          port,
		multicastAddr: maddr,
		multicastPort: mport,
		portRetry:     portRetry,
		maxConns:      maxConns,
		allowLoopback: cfg.AllowLoopback,
		tlsCfg:        TLSConfig(cfg.Cert),
		devices:       newDeviceStore(cfg.DeviceTTL, MaxDiscoveredDevices),
		active:        make(map[netip.Addr]*activeNet),
	}
	svc.devices.onChange = cfg.Hooks.OnDevicesChanged
	svc.server = NewServer(ServerConfig{
		Hooks:           cfg.Hooks,
		OnRegister:      func(d Device) { svc.devices.upsert(d, time.Now()) },
		AllowLoopback:   cfg.AllowLoopback,
		IdleTimeout:     cfg.IdleTimeout,
		JSONReadTimeout: cfg.JSONReadTimeout,
		ApprovalTimeout: cfg.ApprovalTimeout,
	})
	svc.client = NewClient(ClientConfig{
		Cert:          cfg.Cert,
		SelfInfo:      svc.selfInfo,
		AllowLoopback: cfg.AllowLoopback,
	})
	return svc
}

// Start binds the service lifetime to ctx.
func (svc *Service) Start(ctx context.Context) {
	svc.mu.Lock()
	svc.ctx = ctx
	svc.mu.Unlock()
}

// Stop closes all active listeners and waits for background goroutines.
func (svc *Service) Stop() {
	svc.mu.Lock()
	active := svc.active
	svc.active = make(map[netip.Addr]*activeNet)
	svc.mu.Unlock()
	for _, a := range active {
		svc.stopActive(a)
	}
	svc.server.CancelAll()
	svc.wg.Wait()
}

func (svc *Service) stopActive(a *activeNet) {
	if a.cancel != nil {
		a.cancel()
	}
	if a.httpSrv != nil {
		_ = a.httpSrv.Close()
	}
	if a.tcpLn != nil {
		_ = a.tcpLn.Close()
	}
	if a.mcastDone != nil {
		<-a.mcastDone
	}
}

func (svc *Service) selfInfo() DeviceInfo {
	if svc.cfg.Hooks.SelfInfo != nil {
		return svc.cfg.Hooks.SelfInfo()
	}
	return DeviceInfo{Alias: "Device", Version: ProtocolVersion, Protocol: "https", Port: svc.port}
}

func (svc *Service) canAnnounce() bool {
	svc.mu.Lock()
	on := svc.announceOn
	svc.mu.Unlock()
	if !on {
		return false
	}
	if svc.cfg.Hooks.CanAnnounce != nil {
		return svc.cfg.Hooks.CanAnnounce()
	}
	return true
}

func (svc *Service) listenPort(addr netip.Addr) int {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if a, ok := svc.active[addr.Unmap()]; ok && a.tcpPort > 0 {
		return a.tcpPort
	}
	return svc.port
}

// PortTaken reports whether port 53317 was already bound by another app (e.g. LocalSend desktop).
func (svc *Service) PortTaken() bool {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	return svc.portTaken
}

// Reconcile updates whether we may announce/answer and which local networks to use.
// Passive multicast listening stays available while a window is open, even when
// we cannot announce.
func (svc *Service) Reconcile(ctx context.Context, canAnnounce bool, nets []Network, windowOpen bool) {
	svc.mu.Lock()
	wasAnnounce := svc.announceOn
	svc.announceOn = canAnnounce
	svc.networks = slices.Clone(nets)
	svc.mu.Unlock()

	if wasAnnounce && !canAnnounce {
		svc.server.CancelAll()
	}

	wantListen := canAnnounce || windowOpen
	if !wantListen {
		nets = nil
	}

	now := time.Now()
	svc.devices.prune(now)
	svc.mu.Lock()
	var toStop []*activeNet
	for ip, a := range svc.active {
		still := slices.ContainsFunc(nets, func(n Network) bool { return n.Addr.Unmap() == ip && n.Interface == a.netw.Interface })
		// Close TCP listener when dropping out of announce mode.
		// Retry binding TCP port periodically when it was taken by another app.
		retryPort := canAnnounce && a.portTaken && now.Sub(a.lastRetry) >= svc.portRetry
		tcpMismatch := !canAnnounce && a.httpSrv != nil || canAnnounce && a.httpSrv == nil && !a.portTaken
		if !still || tcpMismatch || retryPort {
			toStop = append(toStop, a)
			delete(svc.active, ip)
		}
	}
	svc.mu.Unlock()
	for _, a := range toStop {
		svc.stopActive(a)
	}

	anyTaken := false
	for _, n := range nets {
		ip := n.Addr.Unmap()
		svc.mu.Lock()
		existing, exists := svc.active[ip]
		svc.mu.Unlock()
		if exists {
			if existing.portTaken {
				anyTaken = true
			}
			continue
		}
		a := svc.startOnNetwork(ctx, n, canAnnounce)
		if a == nil {
			continue
		}
		if a.portTaken {
			anyTaken = true
		}
		svc.mu.Lock()
		svc.active[ip] = a
		svc.mu.Unlock()
		if canAnnounce && !a.portTaken {
			svc.announceOnNetwork(n, a.tcpPort)
		}
	}
	svc.mu.Lock()
	svc.portTaken = anyTaken
	svc.mu.Unlock()

	if canAnnounce && !wasAnnounce {
		svc.AnnounceNow()
	}
	// When the port is taken by another LocalSend app, keep passive /info scanning
	// working while a window is open so nearby devices still appear.
	if anyTaken && windowOpen {
		svc.maybeScanInfo(ctx, nets, now)
	}
}

func (svc *Service) startOnNetwork(parent context.Context, netw Network, withHTTPS bool) *activeNet {
	ctx, cancel := context.WithCancel(parent)
	a := &activeNet{netw: netw, cancel: cancel, tcpPort: svc.port}
	if withHTTPS {
		ln, err := net.Listen("tcp", net.JoinHostPort(netw.Addr.Unmap().String(), strconv.Itoa(svc.port)))
		if err != nil {
			if isAddrInUse(err) {
				// Another app (likely the LocalSend desktop app) owns port 53317.
				// Stay quiet about announcing, keep passive listening + /info scan
				// and outbound sending working, and retry binding later.
				a.portTaken = true
				a.lastRetry = time.Now()
			} else {
				cancel()
				return nil
			}
		} else {
			if ta, ok := ln.Addr().(*net.TCPAddr); ok {
				a.tcpPort = ta.Port
			}
			limited := newConnLimitListener(ln, svc.maxConns)
			srv := &http.Server{
				Handler:           svc.server,
				ErrorLog:          log.New(io.Discard, "", 0),
				ReadHeaderTimeout: 8 * time.Second,
				IdleTimeout:       30 * time.Second,
				MaxHeaderBytes:    8192,
				TLSConfig:         svc.tlsCfg,
				BaseContext:       func(net.Listener) context.Context { return ctx },
			}
			a.tcpLn = limited
			a.httpSrv = srv
			svc.wg.Add(1)
			go func() {
				defer svc.wg.Done()
				_ = srv.ServeTLS(limited, "", "")
			}()
		}
	}
	if netw.Addr.Unmap().Is4() && svc.multicastAddr.Is4() {
		udp, p, nic, err := listenMulticastOnNet(netw, svc.multicastAddr, svc.multicastPort)
		if err != nil {
			// Even without multicast, HTTPS /register & /info keep working.
			return a
		}
		done := make(chan struct{})
		a.mcastDone = done
		svc.wg.Add(1)
		go func() {
			defer svc.wg.Done()
			defer close(done)
			svc.runMulticastLoop(ctx, netw, udp, p, nic)
		}()
	}
	return a
}

func (svc *Service) announceOnNetwork(netw Network, port int) {
	if !svc.canAnnounce() {
		return
	}
	if !netw.Addr.Unmap().Is4() || !svc.multicastAddr.Is4() {
		return
	}
	payload, err := encodeAnnouncement(svc.selfInfo(), port, true)
	if err != nil {
		return
	}
	_ = sendMulticastOnNet(netw, svc.multicastAddr, svc.multicastPort, payload)
}

// AnnounceNow sends a multicast announce on every active network if allowed.
func (svc *Service) AnnounceNow() {
	if !svc.canAnnounce() {
		return
	}
	svc.mu.Lock()
	list := make([]activeNet, 0, len(svc.active))
	for _, a := range svc.active {
		if !a.portTaken {
			list = append(list, activeNet{netw: a.netw, tcpPort: a.tcpPort})
		}
	}
	svc.mu.Unlock()
	for _, a := range list {
		svc.announceOnNetwork(a.netw, a.tcpPort)
	}
}

// Look refreshes discovery while a window is open.
// When announcing is allowed, it sends a multicast announce (throttled).
// When announcing is NOT allowed, it probes GET /info without revealing us.
func (svc *Service) Look(ctx context.Context) {
	now := time.Now()
	svc.mu.Lock()
	if now.Sub(svc.lastLook) < 10*time.Second {
		svc.mu.Unlock()
		return
	}
	svc.lastLook = now
	can := svc.announceOn
	nets := slices.Clone(svc.networks)
	svc.mu.Unlock()

	svc.dropGone(ctx, now)
	if can && !svc.PortTaken() {
		svc.AnnounceNow()
		return
	}
	svc.maybeScanInfo(ctx, nets, now)
}

// dropGone asks each device that has been quiet for a while if it is still
// there, and forgets it when it does not answer. LocalSend has no goodbye.
func (svc *Service) dropGone(ctx context.Context, now time.Time) {
	for _, dev := range svc.devices.list(now) {
		if now.Sub(dev.LastSeen) < quietAfter {
			continue
		}
		svc.wg.Add(1)
		go func() {
			defer svc.wg.Done()
			got, err := svc.client.FetchInfo(ctx, dev.Addr, dev.Port, dev.Fingerprint)
			switch {
			case ctx.Err() != nil:
			case err != nil:
				svc.devices.forget(dev)
			default:
				svc.devices.upsert(got, time.Now())
			}
		}()
	}
}

func (svc *Service) maybeScanInfo(ctx context.Context, nets []Network, now time.Time) {
	if svc.cfg.ScanHosts == nil || len(nets) == 0 {
		return
	}
	key := ""
	for _, n := range nets {
		key += n.Interface + ":" + n.Prefix.String() + ";"
	}
	wait := time.Minute
	if svc.devices.count(now) > 0 {
		wait = 5 * time.Minute
	}
	svc.mu.Lock()
	if svc.scanBusy || (key == svc.scanKey && now.Sub(svc.lastScan) < wait) {
		svc.mu.Unlock()
		return
	}
	svc.scanBusy = true
	svc.scanKey = key
	svc.lastScan = now
	svc.mu.Unlock()

	svc.wg.Add(1)
	go func() {
		defer svc.wg.Done()
		defer func() {
			svc.mu.Lock()
			svc.scanBusy = false
			svc.mu.Unlock()
		}()
		sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		seenNets := 0
		slots := make(chan struct{}, 8)
		var wg sync.WaitGroup
		for _, n := range nets {
			if !n.Addr.Unmap().Is4() || !n.Prefix.IsValid() || seenNets >= 3 {
				continue
			}
			seenNets++
			hosts := svc.cfg.ScanHosts(n.Prefix, n.Addr.Unmap())
			for _, ip := range hosts {
				if sctx.Err() != nil {
					break
				}
				wg.Add(1)
				go func(target netip.Addr) {
					defer wg.Done()
					select {
					case slots <- struct{}{}:
						defer func() { <-slots }()
					case <-sctx.Done():
						return
					}
					dev, err := svc.client.FetchInfo(sctx, target, svc.port, "")
					if err != nil {
						return
					}
					selfFP, _ := NormalizeFingerprint(svc.selfInfo().Fingerprint)
					if selfFP != "" && dev.Fingerprint == selfFP {
						return
					}
					svc.devices.upsert(dev, time.Now())
				}(ip)
			}
		}
		wg.Wait()
	}()
}

// Nearby returns currently known discovered LocalSend devices.
func (svc *Service) Nearby() []Device {
	return svc.devices.list(time.Now())
}

// DeviceByID returns a discovered device by its opaque ID.
func (svc *Service) DeviceByID(id string) (Device, bool) {
	return svc.devices.get(id, time.Now())
}

// RecordDevice records a discovered device (e.g. for tests or manual hint injection).
func (svc *Service) RecordDevice(dev Device) {
	svc.devices.upsert(dev, time.Now())
}

// Client returns the underlying strict pinned HTTPS client.
func (svc *Service) Client() *Client {
	return svc.client
}

// Send delivers files/folders or text to the discovered device.
func (svc *Service) Send(ctx context.Context, dev Device, req SendRequest, onProgress func(SendProgress)) error {
	return svc.client.Send(ctx, dev, req, onProgress)
}

// isAddrInUse also knows the two Windows socket errors, which Go does not map to
// EADDRINUSE: 10048 for a taken port, 10013 when its owner asked for it alone.
func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) ||
		runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(10048)) || errors.Is(err, syscall.Errno(10013)))
}

// connLimitListener caps simultaneously open connections per listener and
// immediately closes excess connections instead of piling them up.
type connLimitListener struct {
	net.Listener
	sem chan struct{}
}

func newConnLimitListener(ln net.Listener, max int) net.Listener {
	if max <= 0 {
		max = MaxConnsPerListener
	}
	return &connLimitListener{Listener: ln, sem: make(chan struct{}, max)}
}

func (l *connLimitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.sem <- struct{}{}:
			return &limitedConn{Conn: c, sem: l.sem}, nil
		default:
			_ = c.Close()
		}
	}
}

type limitedConn struct {
	net.Conn
	sem  chan struct{}
	once sync.Once
}

func (c *limitedConn) Close() error {
	c.once.Do(func() { <-c.sem })
	return c.Conn.Close()
}
