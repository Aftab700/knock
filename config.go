package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/Aftab700/knock/internal/alerts"
	"github.com/Aftab700/knock/internal/zones"
)

type config struct {
	dsn                string
	domains            []string
	publicIP           net.IP
	publicIPv6         net.IP
	acmeEmail          string
	certPath           string
	siteDir            string
	devHTTP            bool
	dashboardPort      int
	dashboardDomain    string
	dashboardCertFile  string
	dashboardKeyFile   string
	ruleAlerts         alerts.Config
	captureConcurrency int
	adaptiveCapture    bool
}

func loadConfig() (config, error) {
	cfg := config{dsn: os.Getenv("DATABASE_URL"), acmeEmail: os.Getenv("KNOCK_ACME_EMAIL"), certPath: os.Getenv("KNOCK_CERT_STORAGE"), devHTTP: os.Getenv("KNOCK_DEV_HTTP_ONLY") == "1"}
	port, err := parseDashboardPort(os.Getenv("KNOCK_DASHBOARD_PORT"))
	if err != nil {
		return cfg, err
	}
	cfg.dashboardPort = port
	cfg.captureConcurrency, cfg.adaptiveCapture, err = parseCaptureConcurrency(os.Getenv("KNOCK_CAPTURE_CONCURRENCY"), runtime.GOMAXPROCS(0))
	if err != nil {
		return cfg, err
	}
	if cfg.dsn == "" {
		return cfg, errors.New("DATABASE_URL is required")
	}
	if !cfg.devHTTP && cfg.acmeEmail == "" {
		return cfg, errors.New("KNOCK_ACME_EMAIL is required unless KNOCK_DEV_HTTP_ONLY=1")
	}
	if cfg.certPath == "" {
		cfg.certPath = "./certs"
	}
	cfg.siteDir = os.Getenv("KNOCK_SITE_DIR")
	if cfg.siteDir == "" {
		cfg.siteDir = "./sites"
	}
	if value := os.Getenv("KNOCK_PUBLIC_IP"); value != "" {
		cfg.publicIP = net.ParseIP(value).To4()
		if cfg.publicIP == nil {
			return cfg, errors.New("KNOCK_PUBLIC_IP must be a valid IPv4 address")
		}
	}
	if value := os.Getenv("KNOCK_PUBLIC_IPV6"); value != "" {
		cfg.publicIPv6 = net.ParseIP(value)
		if cfg.publicIPv6 == nil || cfg.publicIPv6.To4() != nil {
			return cfg, errors.New("KNOCK_PUBLIC_IPV6 must be a valid IPv6 address")
		}
	}
	if cfg.publicIP == nil && cfg.publicIPv6 == nil {
		return cfg, errors.New("at least one of KNOCK_PUBLIC_IP or KNOCK_PUBLIC_IPV6 is required")
	}
	seen := make(map[string]struct{})
	for _, raw := range strings.Split(os.Getenv("KNOCK_DOMAINS"), ",") {
		domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
		if domain == "" {
			continue
		}
		if err := zones.ValidateApex(domain, cfg.devHTTP); err != nil {
			return cfg, fmt.Errorf("invalid apex domain %q: %w", raw, err)
		}
		if _, ok := seen[domain]; !ok {
			seen[domain] = struct{}{}
			cfg.domains = append(cfg.domains, domain)
		}
	}
	if len(cfg.domains) == 0 {
		return cfg, errors.New("KNOCK_DOMAINS must contain at least one apex domain")
	}
	cfg.dashboardDomain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(os.Getenv("KNOCK_DASHBOARD_DOMAIN"))), ".")
	if cfg.dashboardDomain == "" {
		cfg.dashboardDomain = cfg.domains[0]
	}
	if err := zones.ValidateDomain(cfg.dashboardDomain, cfg.devHTTP); err != nil {
		return cfg, fmt.Errorf("invalid KNOCK_DASHBOARD_DOMAIN: %w", err)
	}
	cfg.dashboardCertFile = os.Getenv("KNOCK_DASHBOARD_CERT_FILE")
	cfg.dashboardKeyFile = os.Getenv("KNOCK_DASHBOARD_KEY_FILE")
	if (cfg.dashboardCertFile == "") != (cfg.dashboardKeyFile == "") {
		return cfg, errors.New("KNOCK_DASHBOARD_CERT_FILE and KNOCK_DASHBOARD_KEY_FILE must be provided together")
	}
	cfg.ruleAlerts, err = alerts.ParseConfig(os.Getenv("KNOCK_RULE_WEBHOOK_URL"), os.Getenv("KNOCK_RULE_WEBHOOK_IDS"))
	if err != nil {
		return cfg, err
	}
	return cfg, nil
}

func parseCaptureConcurrency(value string, processors int) (int, bool, error) {
	if value == "" || value == "auto" {
		return 2 * min(16, max(4, processors)), true, nil
	}
	number, adaptive := strings.CutPrefix(value, "auto:")
	limit, err := strconv.Atoi(number)
	if err != nil || limit < 1 || limit > 64 {
		return 0, false, errors.New("KNOCK_CAPTURE_CONCURRENCY must be auto, auto:<1–64>, or a whole number from 1 to 64")
	}
	return limit, adaptive, nil
}

func parseDashboardPort(value string) (int, error) {
	if value == "" {
		return 8080, nil
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("KNOCK_DASHBOARD_PORT must be a port number from 1 to 65535: %q", value)
	}
	for _, reserved := range [...]int{25, 53, 80, 443, 465, 587, 2525} {
		if port == reserved {
			return 0, fmt.Errorf("KNOCK_DASHBOARD_PORT %d conflicts with a protocol listener", port)
		}
	}
	return port, nil
}
