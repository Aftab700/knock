package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Aftab700/knock/internal/zones"
)

func loadDashboardCertificate(cfg config) (*tls.Certificate, error) {
	if cfg.devHTTP {
		return nil, nil
	}
	if cfg.dashboardCertFile == "" {
		return nil, nil
	}
	cert, err := tls.LoadX509KeyPair(cfg.dashboardCertFile, cfg.dashboardKeyFile)
	if err != nil {
		return nil, fmt.Errorf("load dashboard certificate and key: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("parse dashboard certificate: %w", err)
	}
	if err := leaf.VerifyHostname(cfg.dashboardDomain); err != nil {
		return nil, fmt.Errorf("dashboard certificate hostname: %w", err)
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, errors.New("dashboard certificate is expired or not yet valid")
	}
	cert.Leaf = leaf
	return &cert, nil
}

// The dashboard uses strict SNI selection independent of callback wildcard fallbacks.
func dashboardTLSConfig(domain string, cert *tls.Certificate, getCertificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"h2", "http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if hello == nil || !strings.EqualFold(strings.TrimSuffix(hello.ServerName, "."), domain) {
				return nil, errors.New("TLS server name must match the dashboard domain")
			}
			if cert != nil {
				return cert, nil
			}
			canonical := *hello
			canonical.ServerName = domain
			return getCertificate(&canonical)
		},
	}
}

// zoneWildcardCertificate serves an apex wildcard for deeper names in known
// zones. The original SNI stays on the TLS connection; the client decides
// whether to accept the certificate's hostname mismatch.
func zoneWildcardCertificate(registry *zones.Registry, getCertificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if hello == nil {
			return nil, errors.New("missing TLS client hello")
		}
		zone := registry.Resolve(hello.ServerName)
		if zone == "" || registry.IsApex(zone) || strings.EqualFold(strings.TrimSuffix(hello.ServerName, "."), zone) {
			return getCertificate(hello)
		}
		fallback := *hello
		fallback.ServerName = zone
		return getCertificate(&fallback)
	}
}
