package turnserver

import (
	"context"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/turn/v5"
)

func TestAccountQuotaAcrossParticipants(t *testing.T) {
	local, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := local.LocalAddr().(*net.UDPAddr).Port
	local.Close()

	var active atomic.Bool
	active.Store(true)
	const secret = "local TURN test only"
	server, err := Start(Config{PublicIP: "127.0.0.1", Port: port, Realm: "frunicate-test", Secret: secret,
		Authorize: func(room string, account int64, participant string) bool {
			return active.Load() && room == "FIXTURE" && account > 0 && participant != ""
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	allocate := func(account int64, participant string) (net.PacketConn, error) {
		t.Helper()
		user, password, err := Credentials(secret, ParticipantLabel(account, "FIXTURE", participant), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		client, err := turn.NewClient(&turn.ClientConfig{Conn: conn, TURNServerAddr: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)),
			Username: user, Password: password, Realm: "frunicate-test"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.Close)
		if err := client.Listen(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return client.AllocateWithContext(ctx)
	}
	var first net.PacketConn
	for i := range perAccountRelays {
		conn, err := allocate(1, strconv.Itoa(i))
		if err != nil {
			t.Fatalf("allocate %d: %v", i, err)
		}
		if i == 0 {
			first = conn
		}
	}
	if _, err := allocate(1, "new-session"); err == nil {
		t.Fatal("account allocation limit was not enforced")
	}
	second, err := allocate(2, "other-account")
	if err != nil {
		t.Fatalf("another eligible account was rejected: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := allocate(1, "released-slot"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("closed allocation did not release its slot")
		}
		time.Sleep(20 * time.Millisecond)
	}
	active.Store(false)
	if _, err := allocate(3, "disconnected"); err == nil {
		t.Fatal("credentials for a disconnected participant were accepted")
	}
	relayPort := second.LocalAddr().(*net.UDPAddr).Port
	deadline = time.Now().Add(4 * time.Second)
	for {
		released, err := net.ListenUDP("udp4", &net.UDPAddr{Port: relayPort})
		if err == nil {
			released.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("disconnect did not release the idle relay")
		}
		time.Sleep(30 * time.Millisecond)
	}
}
