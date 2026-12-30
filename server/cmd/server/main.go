// Command server runs the p2p-calls light service: account/session HTTP API,
// WebSocket signaling, an embedded STUN/TURN server, and the built frontend
// -- everything needed for a call, in one binary.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"p2pcalls/server/internal/admin"
	"p2pcalls/server/internal/androidpush"
	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/chat"
	"p2pcalls/server/internal/conference"
	"p2pcalls/server/internal/db"
	"p2pcalls/server/internal/geoip"
	"p2pcalls/server/internal/httpapi"
	"p2pcalls/server/internal/maptiles"
	"p2pcalls/server/internal/remote"
	"p2pcalls/server/internal/signaling"
	"p2pcalls/server/internal/storagequota"
	"p2pcalls/server/internal/tlsserver"
	"p2pcalls/server/internal/turnserver"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	dbPath := envOr("DB_PATH", "p2p-calls.db")
	dataDir := filepath.Dir(dbPath)
	var sqlDB *sql.DB
	var err error
	if databaseURL := os.Getenv("DATABASE_URL"); databaseURL != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		sqlDB, err = db.OpenPostgres(ctx, databaseURL, dbPath)
		cancel()
	} else {
		sqlDB, err = db.Open(dbPath)
	}
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer sqlDB.Close()
	if db.IsPostgres(sqlDB) {
		slog.Info("PostgreSQL storage ready")
	}

	authSvc := auth.NewService(sqlDB)
	if err := authSvc.SeedAdmin(os.Getenv("ADMIN_USERNAME"), os.Getenv("ADMIN_PASSWORD"), os.Getenv("ADMIN_DISPLAY_NAME")); err != nil {
		return fmt.Errorf("seed admin account: %w", err)
	}

	// AI: city-on-session-list, gated on the user's explicit opt-in to the
	// local-MaxMind-DB privacy trade-off over a per-lookup external API --
	// see PHASE-I-PLAN.md section AI. Database lives next to the sqlite DB
	// in the same persistent volume; a missing key just means no city.
	if licenseKey := os.Getenv("MAXMIND_LICENSE_KEY"); licenseKey != "" {
		geoSvc := geoip.New(filepath.Dir(dbPath), licenseKey)
		geoSvc.Start()
		authSvc.SetGeoIPLookup(geoSvc.City)
	}

	turnSecret := os.Getenv("TURN_SECRET")
	if turnSecret == "" {
		turnSecret, err = randomHex(32)
		if err != nil {
			return fmt.Errorf("generate turn secret: %w", err)
		}
		slog.Warn("TURN_SECRET not set, generated an ephemeral one for this run (fine for dev, set it explicitly in production so restarts don't invalidate in-flight credentials)")
	}

	turnPublicIP := os.Getenv("TURN_PUBLIC_IP")
	var turnLocalHost string
	turnPort, err := envOrInt("TURN_PORT", 3478)
	if err != nil {
		return err
	}
	turnRelayMinPort, err := envOrInt("TURN_RELAY_MIN_PORT", 49160)
	if err != nil {
		return err
	}
	turnRelayMaxPort, err := envOrInt("TURN_RELAY_MAX_PORT", 49200)
	if err != nil {
		return err
	}

	if turnPort < 1 || turnPort > 65535 || turnRelayMinPort < 1 || turnRelayMaxPort > 65535 || turnRelayMinPort > turnRelayMaxPort {
		return fmt.Errorf("TURN ports are out of range")
	}

	chatSvc := chat.NewService(sqlDB)
	quotaMiB, err := envOrInt("ACCOUNT_STORAGE_QUOTA_MIB", storagequota.DefaultLimitMiB)
	if err != nil {
		return err
	}
	if quotaMiB < 0 || int64(quotaMiB) > storagequota.MaxLimitMiB {
		return fmt.Errorf("ACCOUNT_STORAGE_QUOTA_MIB is out of range")
	}
	quota, err := storagequota.New(sqlDB, authSvc, int64(quotaMiB))
	if err != nil {
		return fmt.Errorf("initialize account storage quota: %w", err)
	}
	recordingsDir := filepath.Join(dataDir, "conference-recordings")
	archive, err := conference.New(sqlDB, recordingsDir)
	if err != nil {
		return fmt.Errorf("open conference archive: %w", err)
	}
	if err := archive.UseQuota(quota); err != nil {
		return fmt.Errorf("initialize recording quota: %w", err)
	}
	archive.StartCleanup(context.Background())
	remoteSessions := remote.New(sqlDB)
	remoteSessions.StartSweeper()
	hub := signaling.NewHub(
		func() int {
			v, _ := authSvc.GetAppSetting("max_idle_rooms", "50")
			n, _ := strconv.Atoi(v)
			return n
		},
		func(roomCode string, userID int64) error {
			conferenceChat, err := chatSvc.GetOrCreateConferenceChat(roomCode)
			if err != nil {
				return err
			}
			return chatSvc.EnsureChatMember(conferenceChat.ID, userID)
		},
		archive,
	)
	if turnPublicIP != "" {
		turnSrv, err := turnserver.Start(turnserver.Config{
			PublicIP:     turnPublicIP,
			Authorize:    hub.HasTURNParticipant,
			Port:         turnPort,
			Realm:        envOr("TURN_REALM", "p2p-calls"),
			Secret:       turnSecret,
			RelayMinPort: uint16(turnRelayMinPort),
			RelayMaxPort: uint16(turnRelayMaxPort),
			// Read per allocation so an admin change to the broadcast egress
			// cap applies without restarting the server.
			Budget: func() int64 {
				return admin.BroadcastEgressMbps(authSvc.GetAppSetting) * 1_000_000 / 8
			},
		})
		if err != nil {
			return fmt.Errorf("start turn server: %w", err)
		}
		defer turnSrv.Close()
		turnLocalHost = fmt.Sprintf("127.0.0.1:%d", turnPort)
	} else {
		slog.Warn("TURN_PUBLIC_IP not set, embedded TURN server disabled -- calls will rely on direct P2P only")
	}
	domain := os.Getenv("DOMAIN")

	// CookieSecure is normally tied to DOMAIN (which drives the in-binary
	// autocert TLS listener), but a deployment can also sit behind a
	// TLS-terminating reverse proxy (e.g. nginx) without the binary managing
	// its own TLS -- COOKIE_SECURE lets that case opt in explicitly. When
	// it's explicitly set, that's also the signal this deployment is
	// reverse-proxied: DOMAIN can (and should) still be set in that mode --
	// for the correct WebAuthn RPID/origin and TURN host -- without the
	// binary trying to self-manage TLS on top of what nginx already
	// terminates (see below). Previously DOMAIN had to stay unset to avoid
	// double-TLS, which meant WebAuthn always fell back to "localhost" as
	// the RPID behind a reverse proxy -- passkeys could never work there
	// regardless of the real public domain.
	cookieSecureExplicit := os.Getenv("COOKIE_SECURE") != ""
	cookieSecure := domain != ""
	if cookieSecureExplicit {
		cookieSecure, err = strconv.ParseBool(os.Getenv("COOKIE_SECURE"))
		if err != nil {
			return fmt.Errorf("invalid COOKIE_SECURE: %w", err)
		}
	}
	behindReverseProxy := cookieSecureExplicit

	broadcaster := admin.NewBroadcaster()
	chatPresence := chat.NewPresence()
	attachmentsDir := envOr("ATTACHMENTS_DIR", filepath.Join(filepath.Dir(dbPath), "attachments"))
	maxAttachmentSize := func() int64 {
		v, _ := authSvc.GetAppSetting(admin.MaxAttachmentSizeKey, "200")
		n, _ := strconv.ParseInt(v, 10, 64)
		if n <= 0 || n > storagequota.MaxLimitMiB {
			n = 200
		}
		return n * 1024 * 1024
	}
	chunkAttachmentSize := func() int64 {
		v, _ := authSvc.GetAppSetting(admin.ChunkSizeKey, "8")
		n, _ := strconv.Atoi(v)
		if n <= 0 {
			n = 8
		}
		return int64(n) * 1024 * 1024
	}
	cloudKeyPath := envOr("CHAT_CLOUD_KEY_FILE", filepath.Join(filepath.Dir(dbPath), "chat-cloud.key"))
	cloudKey, err := loadOrCreateCloudKey(cloudKeyPath)
	if err != nil {
		return fmt.Errorf("load chat cloud key: %w", err)
	}
	chatCloud, err := chat.NewCloudCipher(cloudKey)
	if err != nil {
		return fmt.Errorf("init chat cloud cipher: %w", err)
	}
	chatAttachments, err := chat.NewAttachmentStore(sqlDB, attachmentsDir, chatCloud)
	if err != nil {
		return fmt.Errorf("open attachment store: %w", err)
	}
	chatAttachments.UseQuota(quota)
	if err := chatSvc.MigrateLegacyAttachmentReferences(context.Background(), chatCloud); err != nil {
		return fmt.Errorf("migrate cloud attachment references: %w", err)
	}
	chat.StartAutoDeleteSweeper(context.Background(), chatSvc, chatAttachments, 10*time.Minute)
	// Демо-режим: автоочистка сообщений, вложений и аккаунтов старше DEMO_TTL_HOURS.
	if demoTTLHours, err := envOrInt("DEMO_TTL_HOURS", 0); err == nil && demoTTLHours > 0 {
		slog.Info("demo mode: auto-wipe enabled", "ttl_hours", demoTTLHours)
		chat.StartDemoWipe(context.Background(), chatSvc, chatAttachments,
			time.Duration(demoTTLHours)*time.Hour, 10*time.Minute)
	}
	mapTiles := maptiles.New(dataDir)
	storage := admin.StorageConfig{
		DatabaseFiles:  []string{dbPath, dbPath + "-wal", dbPath + "-shm", dbPath + "-journal"},
		AttachmentsDir: attachmentsDir,
		RecordingsDir:  recordingsDir,
		BackupsDir:     os.Getenv("FRUNICATE_BACKUP_DIR"),
		CacheDir:       filepath.Join(dataDir, "map-tiles"),
		OtherFiles:     []string{cloudKeyPath, filepath.Join(dataDir, "GeoLite2-City.mmdb")},
	}
	if db.IsPostgres(sqlDB) {
		storage.PostgresDir = os.Getenv("FRUNICATE_POSTGRES_DATA_DIR")
		storage.PostgresSize = func(ctx context.Context) (int64, error) {
			var size int64
			err := sqlDB.QueryRowContext(ctx, `SELECT pg_database_size(current_database())`).Scan(&size)
			return size, err
		}
	}
	webauthnRPID, webauthnOrigins := webauthnConfig(domain, envOr("PORT", "8080"))
	push, err := androidpush.Open(sqlDB, os.Getenv("FRUNICATE_FCM_SERVICE_ACCOUNT_FILE"))
	if err != nil {
		return fmt.Errorf("configure Android push: %w", err)
	}
	if push != nil {
		chatPresence.SetAndroidNotify(push.Notify)
	}
	apiServer, err := httpapi.New(authSvc, hub, httpapi.Config{
		AndroidPush:           push,
		AndroidReleaseDir:     filepath.Join(dataDir, "android-releases"),
		AgentReleaseDir:       filepath.Join(dataDir, "agent-releases"),
		Storage:               storage,
		StorageQuota:          quota,
		CookieSecure:          cookieSecure,
		TrustLoopbackProxy:    behindReverseProxy && cookieSecure,
		TURNPublicHost:        turnPublicHost(turnPublicIP, turnPort, domain),
		TURNLocalHost:         turnLocalHost,
		TURNSecret:            turnSecret,
		TURNCredentialTTL:     12 * time.Hour,
		WebAuthnRPID:          webauthnRPID,
		WebAuthnRPOrigins:     webauthnOrigins,
		WebAuthnRPDisplayName: "Frunicate",
	}, broadcaster, chatSvc, chatPresence, chatAttachments, maxAttachmentSize, chunkAttachmentSize, chatCloud, mapTiles, archive, remoteSessions)
	if err != nil {
		return fmt.Errorf("build http api: %w", err)
	}

	if domain != "" && !behindReverseProxy {
		slog.Info("starting with automatic TLS", "domain", domain)
		return tlsserver.Serve(apiServer, tlsserver.Config{
			Domain:   domain,
			CacheDir: envOr("TLS_CACHE_DIR", "./certs"),
			Email:    os.Getenv("ACME_EMAIL"),
		})
	}

	addr := ":" + envOr("PORT", "8080")
	if behindReverseProxy && cookieSecure {
		addr = "127.0.0.1" + addr
	}
	if domain != "" {
		slog.Info("DOMAIN set with a reverse proxy in front (COOKIE_SECURE set explicitly) -- serving plain HTTP for it to proxy to, not self-managing TLS", "domain", domain, "addr", addr)
	} else {
		slog.Warn("DOMAIN not set, serving plain HTTP for local development", "addr", addr)
	}
	return (&http.Server{Addr: addr, Handler: apiServer, ReadHeaderTimeout: 10 * time.Second}).ListenAndServe()
}

// webauthnConfig derives the passkey Relying Party ID/origins from the
// same DOMAIN the TLS listener uses. The WebAuthn API itself refuses to
// run outside a secure context, so when DOMAIN isn't set (local plain-HTTP
// dev) this falls back to "localhost" -- the one plain-HTTP host browsers
// still treat as secure -- rather than a LAN IP, which would never work
// regardless of what's configured here.
func webauthnConfig(domain, port string) (rpid string, origins []string) {
	if domain != "" {
		return domain, []string{"https://" + domain}
	}
	return "localhost", []string{"http://localhost:" + port, "http://127.0.0.1:" + port}
}

func turnPublicHost(ip string, port int, domain string) string {
	host := ip
	if host == "" {
		host = domain
	}
	if host == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envOrInt(key string, fallback int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("invalid integer for %s: %w", key, err)
	}
	return n, nil
}

// loadOrCreateCloudKey is the key behind every "cloud" (non-secret) chat --
// losing it makes that history permanently unreadable, so unlike
// TURN_SECRET this is never silently regenerated on restart. An explicit
// CHAT_CLOUD_KEY (base64, 32 bytes) env var wins if set; otherwise it's
// generated once and persisted to disk, read back on every later start.
func loadOrCreateCloudKey(path string) ([]byte, error) {
	if v := os.Getenv("CHAT_CLOUD_KEY"); v != "" {
		key, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return nil, fmt.Errorf("invalid CHAT_CLOUD_KEY (must be base64): %w", err)
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("CHAT_CLOUD_KEY must decode to 32 bytes, got %d", len(key))
		}
		return key, nil
	}

	if data, err := os.ReadFile(path); err == nil {
		if len(data) != 32 {
			return nil, fmt.Errorf("%s does not contain a 32-byte key (got %d bytes)", path, len(data))
		}
		return data, nil
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate cloud key: %w", err)
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, fmt.Errorf("persist cloud key to %s: %w", path, err)
	}
	slog.Warn("generated a new chat cloud encryption key", "path", path, "note", "back this file up -- losing it makes all cloud chat history permanently unreadable")
	return key, nil
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
