package turnserver

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/turn/v5"
	"golang.org/x/time/rate"
)

const (
	ServerMediaLabel      = "server-media"
	perAccountRelays      = 8
	perAddressRelays      = 24
	serverMediaRelays     = 16
	accountBytesPerSecond = 4_000_000

	// DefaultServerBytesPerSecond caps total server-mediated egress
	// (OBS/WHIP publications plus everyone watching them). It is in BYTES per
	// second: 1_500_000 B/s ~= 12 Mbit/s, which is what the production host
	// actually sustains uploading (measured 2026-12-08: 1.51-1.54 MB/s).
	//
	// The previous value was 12_000_000 B/s = 96 Mbit/s, eight times the real
	// uplink, so the limiter never engaged and 4K profiles could be selected
	// while the link silently fell over. Admins can raise this, but above the
	// measured uplink it only turns "slow" into "broken".
	DefaultServerBytesPerSecond = 1_500_000
)

// RelayBudget returns the current server-media egress budget in bytes/second.
// It is read on every allocation so an admin change applies without a restart.
type RelayBudget func() int64

func ParticipantLabel(account int64, room, participant string) string {
	return strconv.FormatInt(account, 10) + "," + room + "," + participant
}

func authorizedTURN(base turn.AuthHandler, authorize func(string, int64, string) bool) turn.AuthHandler {
	return func(ra *turn.RequestAttributes) (string, []byte, bool) {
		_, label, valid := strings.Cut(ra.Username, ":")
		if !valid || len(label) > 128 || strings.Contains(label, ":") {
			return "", nil, false
		}
		if label == ServerMediaLabel {
			if !sourceIP(ra.SrcAddr).IsLoopback() {
				return "", nil, false
			}
		} else if !activeParticipant(label, authorize) {
			return "", nil, false
		}
		return base(ra)
	}
}

func activeParticipant(label string, authorize func(string, int64, string) bool) bool {
	account, scope, ok := strings.Cut(label, ",")
	room, participant, complete := strings.Cut(scope, ",")
	id, err := strconv.ParseInt(account, 10, 64)
	return ok && complete && err == nil && id > 0 && authorize != nil && authorize(room, id, participant)
}

func sourceIP(addr net.Addr) netip.Addr {
	if udp, ok := addr.(*net.UDPAddr); ok {
		ip, _ := netip.AddrFromSlice(udp.IP)
		return ip.Unmap()
	}
	return netip.Addr{}
}

func relayAccount(label string) string {
	account, _, _ := strings.Cut(label, ",")
	return account
}

type relayBudget struct {
	count int
	rate  *rate.Limiter
}

// serverLimiter is a rate limiter whose ceiling can change at runtime. The
// admin sets the egress budget without restarting, so a rebuild happens
// lazily on the first packet after the configured speed differs.
type serverLimiter struct {
	mu      sync.Mutex
	speed   int64
	limiter *rate.Limiter
}

func (s *serverLimiter) current(budget RelayBudget) *rate.Limiter {
	s.mu.Lock()
	defer s.mu.Unlock()
	wanted := int64(DefaultServerBytesPerSecond)
	if budget != nil {
		if v := budget(); v > 0 {
			wanted = v
		}
	}
	if s.limiter == nil || s.speed != wanted {
		s.speed = wanted
		s.limiter = rate.NewLimiter(rate.Limit(wanted), int(wanted/4)+1)
	}
	return s.limiter
}

type relayLimits struct {
	mu       sync.Mutex
	accounts map[string]*relayBudget
	sources  map[netip.Addr]int
	budget   RelayBudget
	server   serverLimiter
}

func (l *relayLimits) allow(label, _ string, src net.Addr) bool {
	ip := sourceIP(src)
	if !ip.IsValid() {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if label == ServerMediaLabel {
		budget := l.accounts[label]
		return budget == nil || budget.count < serverMediaRelays
	}
	budget := l.accounts[relayAccount(label)]
	return l.sources[ip] < perAddressRelays && (budget == nil || budget.count < perAccountRelays)
}

func (l *relayLimits) changeSource(src net.Addr, label string, delta int) {
	if label == ServerMediaLabel {
		return
	}
	ip := sourceIP(src)
	l.mu.Lock()
	defer l.mu.Unlock()
	if count := l.sources[ip] + delta; count > 0 {
		l.sources[ip] = count
	} else {
		delete(l.sources, ip)
	}
}

type limitedRelayGenerator struct {
	turn.RelayAddressGenerator
	limits    *relayLimits
	authorize func(string, int64, string) bool
}

func (g limitedRelayGenerator) AllocatePacketConn(cfg turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	conn, addr, err := g.RelayAddressGenerator.AllocatePacketConn(cfg)
	if err != nil {
		return nil, nil, err
	}
	key := relayAccount(cfg.UserID)
	g.limits.mu.Lock()
	budget := g.limits.accounts[key]
	if budget == nil {
		var limiter *rate.Limiter
		if key == ServerMediaLabel {
			limiter = g.limits.server.current(g.limits.budget)
		} else {
			limiter = rate.NewLimiter(rate.Limit(accountBytesPerSecond), accountBytesPerSecond/4)
		}
		budget = &relayBudget{rate: limiter}
		g.limits.accounts[key] = budget
	}
	budget.count++
	g.limits.mu.Unlock()

	relay := &limitedRelayConn{PacketConn: conn, rate: budget.rate, release: func() {
		g.limits.mu.Lock()
		defer g.limits.mu.Unlock()
		budget.count--
		if budget.count == 0 {
			delete(g.limits.accounts, key)
		}
	}}
	if key != ServerMediaLabel {
		relay.active = func() bool { return activeParticipant(cfg.UserID, g.authorize) }
	}
	return relay, addr, nil
}

type limitedRelayConn struct {
	net.PacketConn
	rate    *rate.Limiter
	release func()
	closed  sync.Once
	active  func() bool
	checkAt time.Time
}

func (c *limitedRelayConn) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		// Pion runs one read loop per UDP relay and releases the allocation
		// when it exits. Check membership even when the relay is idle.
		if c.active != nil && !time.Now().Before(c.checkAt) {
			if !c.active() {
				return 0, nil, io.ErrClosedPipe
			}
			c.checkAt = time.Now().Add(2 * time.Second)
			if err := c.SetReadDeadline(c.checkAt); err != nil {
				return 0, nil, err
			}
		}
		n, addr, err := c.PacketConn.ReadFrom(p)
		if c.active != nil && errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if err != nil || c.rate.AllowN(time.Now(), n) {
			return n, addr, err
		}
	}
}

func (c *limitedRelayConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if !c.rate.AllowN(time.Now(), len(p)) {
		return len(p), nil
	}
	return c.PacketConn.WriteTo(p, addr)
}

func (c *limitedRelayConn) Close() error {
	err := c.PacketConn.Close()
	c.closed.Do(c.release)
	return err
}
