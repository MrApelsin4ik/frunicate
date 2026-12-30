// Package tlsserver serves the app over HTTPS with a certificate obtained
// and renewed automatically from Let's Encrypt, so the light service needs
// no separate reverse proxy for TLS termination.
package tlsserver

import (
	"log/slog"
	"net/http"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

type Config struct {
	Domain   string
	CacheDir string
	// Email is an optional contact address Let's Encrypt can use for
	// expiry/revocation notices.
	Email string
}

// Serve blocks, running an HTTPS listener on :443 (certificate obtained via
// HTTP-01 challenge on :80, which also redirects other :80 traffic to
// https://). Both ports must be reachable from the internet on Domain.
func Serve(handler http.Handler, cfg Config) error {
	manager := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(cfg.CacheDir),
		HostPolicy: autocert.HostWhitelist(cfg.Domain),
		Email:      cfg.Email,
	}

	go func() {
		if err := http.ListenAndServe(":80", manager.HTTPHandler(nil)); err != nil {
			slog.Error("acme http-01 listener exited", "err", err)
		}
	}()

	server := &http.Server{
		Addr:              ":443",
		Handler:           handler,
		TLSConfig:         manager.TLSConfig(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return server.ListenAndServeTLS("", "")
}
