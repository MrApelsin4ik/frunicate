// Package turnserver embeds a STUN/TURN server (pion/turn) directly in the
// light service binary, so a fallback relay is always available on the same
// host as the signaling server without running a separate coturn process.
package turnserver

import (
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/pion/logging"
	"github.com/pion/turn/v5"

	"p2pcalls/server/internal/netpolicy"
)

type Server struct {
	inner *turn.Server
}

// Config configures the embedded TURN server.
type Config struct {
	// PublicIP is the address clients should be told to relay through
	// (the router's public IP, since the service runs on it directly).
	PublicIP string
	Port     int
	Realm    string
	// Secret is shared with Credentials to mint time-limited TURN REST API
	// credentials (https://datatracker.ietf.org/doc/html/draft-uberti-behave-turn-rest-00).
	Secret    string
	Authorize func(room string, account int64, participant string) bool

	// RelayMinPort/RelayMaxPort bound the port range TURN allocates relay
	// sockets from. Without a fixed range, each allocation gets a random OS
	// ephemeral port, which is unforwardable on a home router -- the control
	// channel (Port above) would work but actual relayed media wouldn't
	// reach the internet at all. Defaults (0) fall back to 49160-49200.
	RelayMinPort uint16
	RelayMaxPort uint16

	// Budget reports the current server-media egress cap in bytes/second.
	// Nil falls back to DefaultServerBytesPerSecond. Passed as a function so
	// an admin changing the cap takes effect without a restart.
	Budget RelayBudget
}

// Start begins listening for STUN/TURN traffic (UDP) and returns the running
// server. The same listener answers plain STUN binding requests too, so a
// separate STUN server is not needed.
func Start(cfg Config) (*Server, error) {
	publicIP := net.ParseIP(cfg.PublicIP)
	if publicIP == nil {
		return nil, fmt.Errorf("invalid TURN public IP %q", cfg.PublicIP)
	}

	udpListener, err := net.ListenPacket("udp4", fmt.Sprintf("0.0.0.0:%d", cfg.Port))
	if err != nil {
		return nil, fmt.Errorf("listen udp %d: %w", cfg.Port, err)
	}

	// Explicit Info level (not left to the PION_LOG env var) so allocation/
	// permission/binding activity is visible in the server's own logs --
	// this is the only place a "clients can't reach each other, TURN
	// included" failure is diagnosable from, since RTP media never touches
	// application code.
	loggerFactory := logging.NewDefaultLoggerFactory()
	loggerFactory.DefaultLogLevel = logging.LogLevelInfo

	minPort, maxPort := cfg.RelayMinPort, cfg.RelayMaxPort
	if minPort == 0 || maxPort == 0 {
		minPort, maxPort = 49160, 49200
	}

	// One UDP listener serializes allocation requests. Account and source
	// counts are registered before the listener handles the next request.
	limits := &relayLimits{accounts: make(map[string]*relayBudget), sources: make(map[netip.Addr]int), budget: cfg.Budget}
	inner, err := turn.NewServer(turn.ServerConfig{
		Realm:        cfg.Realm,
		AuthHandler:  authorizedTURN(turn.LongTermTURNRESTAuthHandler(cfg.Secret, loggerFactory.NewLogger("turn-auth")), cfg.Authorize),
		QuotaHandler: limits.allow,
		EventHandler: turn.EventHandler{
			OnAllocationCreated: func(src, _ net.Addr, _, label, _ string, _ net.Addr, _ int) { limits.changeSource(src, label, 1) },
			OnAllocationDeleted: func(src, _ net.Addr, _, label, _ string) { limits.changeSource(src, label, -1) },
		},
		LoggerFactory: loggerFactory,
		PacketConnConfigs: []turn.PacketConnConfig{
			{
				PacketConn:        udpListener,
				PermissionHandler: func(_ net.Addr, peer net.IP) bool { return netpolicy.PublicIP(peer) },
				RelayAddressGenerator: limitedRelayGenerator{limits: limits, authorize: cfg.Authorize, RelayAddressGenerator: &turn.RelayAddressGeneratorPortRange{
					RelayAddress: publicIP,
					Address:      "0.0.0.0",
					MinPort:      minPort,
					MaxPort:      maxPort,
				}},
			},
		},
	})
	if err != nil {
		udpListener.Close()
		return nil, fmt.Errorf("start turn server: %w", err)
	}
	return &Server{inner: inner}, nil
}

func (s *Server) Close() error {
	return s.inner.Close()
}

// Credentials mints a time-limited TURN REST API username/password pair for
// a client, valid for ttl.
func Credentials(secret, label string, ttl time.Duration) (username, password string, err error) {
	return turn.GenerateLongTermTURNRESTCredentials(secret, label, ttl)
}
