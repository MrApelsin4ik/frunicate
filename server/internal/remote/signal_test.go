package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"

	"p2pcalls/server/internal/db"
)

// startRelay wires the real handler behind httptest so the test exercises the
// upgrade, the role checks and the framing, not just the in-memory table.
func startRelay(t *testing.T) (*Service, *httptest.Server, *authStub) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "signal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`INSERT INTO users(id,username,password_hash,display_name,created_at)
		VALUES (1,'host','','Host',1),(2,'guest','','Guest',1),(3,'other','','Other',1)`); err != nil {
		t.Fatal(err)
	}
	service := New(database)
	stub := &authStub{}
	mux := http.NewServeMux()
	service.Register(mux, stub.wrap, func(r *http.Request) int64 { return stub.user(r) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return service, server, stub
}

// authStub stands in for the session middleware: the test controls who the
// request belongs to through a header.
type authStub struct{}

func (a *authStub) wrap(next http.HandlerFunc) http.HandlerFunc { return next }

func (a *authStub) user(r *http.Request) int64 {
	switch r.Header.Get("X-Test-User") {
	case "guest":
		return 2
	case "other":
		return 3
	default:
		return 1
	}
}

func dialErr(server *httptest.Server, code, role, user string) (*websocket.Conn, error) {
	url := "ws" + server.URL[len("http"):] + "/ws/remote/" + code + "?role=" + role
	header := http.Header{}
	header.Set("X-Test-User", user)
	conn, _, err := websocket.Dial(context.Background(), url, &websocket.DialOptions{HTTPHeader: header})
	return conn, err
}

func dial(t *testing.T, server *httptest.Server, code, role, user string) *websocket.Conn {
	t.Helper()
	conn, err := dialErr(server, code, role, user)
	if err != nil {
		t.Fatalf("dial %s/%s: %v", role, user, err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func read(t *testing.T, conn *websocket.Conn) signalFrame {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var frame signalFrame
	if err := json.Unmarshal(data, &frame); err != nil {
		t.Fatalf("frame %q: %v", data, err)
	}
	return frame
}

func write(t *testing.T, conn *websocket.Conn, frame signalFrame) {
	t.Helper()
	data, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(context.Background(), websocket.MessageText, data); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestSignalRelaysBetweenTheTwoEnds(t *testing.T) {
	service, server, _ := startRelay(t)
	ctx := context.Background()
	session, err := service.Create(ctx, 1, "pc", 0, "", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Join(ctx, session.ID, 2, ""); err != nil {
		t.Fatal(err)
	}

	host := dial(t, server, session.ID, "host", "host")
	controller := dial(t, server, session.ID, "controller", "guest")

	// Both ends learn that the other arrived.
	if frame := read(t, host); frame.Type != "peer-joined" {
		t.Fatalf("host first frame = %q", frame.Type)
	}
	read(t, controller)

	write(t, controller, signalFrame{Type: "signal", Data: json.RawMessage(`{"sdp":"offer"}`)})
	offer := read(t, host)
	if offer.Type != "signal" || string(offer.Data) != `{"sdp":"offer"}` {
		t.Fatalf("host received %q %s", offer.Type, offer.Data)
	}

	write(t, host, signalFrame{Type: "signal", Data: json.RawMessage(`{"sdp":"answer"}`)})
	answer := read(t, controller)
	if answer.Type != "signal" || string(answer.Data) != `{"sdp":"answer"}` {
		t.Fatalf("controller received %q %s", answer.Type, answer.Data)
	}

	// Only signalling is relayed.
	write(t, controller, signalFrame{Type: "input", Data: json.RawMessage(`{"key":"a"}`)})
	write(t, controller, signalFrame{Type: "signal", Data: json.RawMessage(`{"sdp":"ice"}`)})
	if frame := read(t, host); string(frame.Data) != `{"sdp":"ice"}` {
		t.Fatalf("non-signal frame was relayed: %q %s", frame.Type, frame.Data)
	}
}

func TestSignalRejectsUnauthorisedRoles(t *testing.T) {
	service, server, _ := startRelay(t)
	ctx := context.Background()
	session, err := service.Create(ctx, 1, "pc", 0, "pin", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	// A controller that never proved the password is refused at the handshake.
	if _, err := dialErr(server, session.ID, "controller", "guest"); err == nil {
		t.Fatal("unauthenticated controller was accepted")
	}

	// Somebody else cannot claim the host role.
	if _, err := dialErr(server, session.ID, "host", "other"); err == nil {
		t.Fatal("foreign host was accepted")
	}

	// The same controller after joining is allowed in.
	if _, err := service.Join(ctx, session.ID, 2, "pin"); err != nil {
		t.Fatal(err)
	}
	conn := dial(t, server, session.ID, "controller", "guest")
	_ = conn
}

func TestSignalReportsPeerAbsenceAndReplacement(t *testing.T) {
	service, server, _ := startRelay(t)
	ctx := context.Background()
	session, err := service.Create(ctx, 1, "pc", 0, "", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Join(ctx, session.ID, 2, ""); err != nil {
		t.Fatal(err)
	}
	host := dial(t, server, session.ID, "host", "host")

	// A signal with no controller attached is acknowledged, not dropped
	// silently, so the host can tell "nobody yet" from "network broken".
	write(t, host, signalFrame{Type: "signal", Data: json.RawMessage(`{"sdp":"x"}`)})
	if frame := read(t, host); frame.Type != "peer-absent" {
		t.Fatalf("got %q, want peer-absent", frame.Type)
	}

	first := dial(t, server, session.ID, "controller", "guest")
	read(t, first) // peer-joined
	read(t, host)  // peer-joined

	second := dial(t, server, session.ID, "controller", "guest")
	if frame := read(t, first); frame.Type != "replaced" {
		t.Fatalf("old controller got %q, want replaced", frame.Type)
	}
	if frame := read(t, second); frame.Type != "peer-joined" {
		t.Fatalf("new controller got %q", frame.Type)
	}
}
