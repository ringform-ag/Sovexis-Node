package api

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"time"

	"github.com/caddyserver/certmagic"
)

// ── SO-03a: TLS Support ──

// TLSConfig holds TLS configuration for the Node API server.
type TLSConfig struct {
	Enabled   bool   // enables HTTPS
	Domain    string // public domain for Let's Encrypt (empty = self-signed for localhost)
	Email     string // Let's Encrypt contact email
	DataDir   string // certmagic storage directory
	HTTPPort  int    // HTTP→HTTPS redirect port (default 80)
}

// NewCertMagicTLS creates a *tls.Config using certmagic for automatic HTTPS.
// Uses self-signed cert for localhost if Domain is empty.
func NewCertMagicTLS(cfg TLSConfig) (*tls.Config, *http.Server, error) {
	if !cfg.Enabled {
		return nil, nil, nil
	}

	if cfg.Domain == "" {
		tlsCfg, err := certmagic.TLS([]string{"localhost", "127.0.0.1"})
		if err != nil {
			return nil, nil, fmt.Errorf("self-signed TLS: %w", err)
		}
		return tlsCfg, nil, nil
	}

	// Let's Encrypt via certmagic
	if cfg.Email == "" {
		cfg.Email = "admin@" + cfg.Domain
	}
	certmagic.DefaultACME.Email = cfg.Email

	storageDir := cfg.DataDir
	if storageDir == "" {
		storageDir = "./certmagic-data"
	}
	certmagic.Default.Storage = &certmagic.FileStorage{Path: storageDir}

	tlsCfg, err := certmagic.TLS([]string{cfg.Domain})
	if err != nil {
		return nil, nil, fmt.Errorf("certmagic TLS: %w", err)
	}

	// HTTP→HTTPS redirect server
	redirectPort := cfg.HTTPPort
	if redirectPort == 0 {
		redirectPort = 80
	}
	redirectSrv := &http.Server{
		Addr: fmt.Sprintf(":%d", redirectPort),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			target := "https://" + r.Host + r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusMovedPermanently)
		}),
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
	}

	return tlsCfg, redirectSrv, nil
}
