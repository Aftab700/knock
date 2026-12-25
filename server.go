package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/Aftab700/knock/internal/alerts"
	"github.com/Aftab700/knock/internal/auth"
	"github.com/Aftab700/knock/internal/db"
	dnsserver "github.com/Aftab700/knock/internal/dns"
	"github.com/Aftab700/knock/internal/events"
	httpserver "github.com/Aftab700/knock/internal/http"
	"github.com/Aftab700/knock/internal/rules"
	smtpserver "github.com/Aftab700/knock/internal/smtp"
	"github.com/Aftab700/knock/internal/zones"
	"github.com/caddyserver/certmagic"
	smtp "github.com/emersion/go-smtp"
	mdns "github.com/miekg/dns"
)

func run(ctx context.Context, logger *slog.Logger) error {
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	configuredDomains := slices.Clone(cfg.domains)
	capacity := planServerCapacity(cfg.captureConcurrency, runtime.GOMAXPROCS(0), readMachineCapacity())
	// Connections open on demand. Leave room for dashboard API requests and
	// the health check and retention worker even when every capture slot is occupied.
	maxOpen := cfg.captureConcurrency + capacity.dashboardAPI.Ceiling() + 2
	maxIdle := max(4, (maxOpen-2)/4)
	store, err := openStore(ctx, cfg.dsn, logger, maxOpen, maxIdle)
	if err != nil {
		return err
	}
	defer func() {
		if err := store.Close(); err != nil {
			logger.Error("close database", "error", err)
		}
	}()
	logger.Info("capture capacity configured", "capture_max_concurrency", cfg.captureConcurrency, "capture_adaptive", cfg.adaptiveCapture,
		"postgres_max_open", maxOpen, "postgres_max_idle", maxIdle)
	logger.Info("listener capacity configured",
		"http_max_connections", capacity.callbackTCP.Ceiling(), "dashboard_max_connections", capacity.dashboardTCP.Ceiling(),
		"smtp_max_connections", capacity.smtpTCP.Ceiling(), "dns_max_connections", capacity.dnsTCP.Ceiling(),
		"dns_max_udp_handlers", capacity.dnsUDP.Ceiling(), "site_max_requests", capacity.siteFiles.Ceiling(),
		"dashboard_max_api_requests", capacity.dashboardAPI.Ceiling())

	identity := &auth.Service{Store: store}
	adminCtx, adminCancel := context.WithTimeout(ctx, 15*time.Second)
	err = identity.Bootstrap(adminCtx, os.Getenv("KNOCK_ADMIN_USERNAME"), os.Getenv("KNOCK_ADMIN_PASSWORD"))
	adminCancel()
	if err != nil {
		return fmt.Errorf("bootstrap administrator: %w", err)
	}
	storedZones, err := store.ZoneRecords(ctx)
	if err != nil {
		return fmt.Errorf("load zones: %w", err)
	}
	for _, zone := range storedZones {
		if zone.Name != zone.Apex {
			continue
		}
		if err := zones.ValidateApex(zone.Name, cfg.devHTTP); err != nil {
			return fmt.Errorf("invalid stored domain %q: %w", zone.Name, err)
		}
		if !slices.Contains(cfg.domains, zone.Name) {
			cfg.domains = append(cfg.domains, zone.Name)
		}
	}
	knownZones := make([]string, 0, len(storedZones))
	for _, zone := range storedZones {
		knownZones = append(knownZones, zone.Name)
	}
	registry := zones.New(cfg.domains, knownZones)
	dashboardCert, err := loadDashboardCertificate(cfg)
	if err != nil {
		return err
	}
	if err := registry.ValidateStored(knownZones); err != nil {
		return fmt.Errorf("validate stored zones: %w", err)
	}
	for _, zone := range storedZones {
		if slices.Contains(cfg.domains, zone.Name) {
			if zone.Apex != zone.Name {
				return fmt.Errorf("stored domain %q has mismatched apex %q", zone.Name, zone.Apex)
			}
			continue
		}
		apex, err := registry.ApexFor(zone.Name)
		if err != nil {
			return fmt.Errorf("validate stored zone %q: %w", zone.Name, err)
		}
		if zone.Apex == apex {
			continue
		}
		return fmt.Errorf("stored zone %q has mismatched apex %q; expected %q", zone.Name, zone.Apex, apex)
	}
	for _, apex := range cfg.domains {
		if err := store.EnsureApex(ctx, apex); err != nil {
			return fmt.Errorf("register apex %s: %w", apex, err)
		}
	}
	var notifyMatch func(ruleID, eventID int64, protocol string)
	if cfg.ruleAlerts.Enabled() {
		dispatcher := alerts.Start(runCtx, cfg.ruleAlerts, logger)
		defer dispatcher.Close()
		notifyMatch = dispatcher.Notify
	}
	engine := rules.NewEngine(store, logger, notifyMatch)
	if err := engine.Reload(ctx); err != nil {
		return fmt.Errorf("load rules: %w", err)
	}
	recorder := &events.Recorder{
		Store: store, Rules: engine, Logger: logger,
		MaxConcurrent: cfg.captureConcurrency, Adaptive: cfg.adaptiveCapture, UnderPressure: capacity.pressure,
	}
	dnsHandler := dnsserver.NewHandler(cfg.domains, cfg.publicIP, recorder, logger, registry)
	dnsHandler.SetUDPLimit(capacity.dnsUDP)
	dnsHandler.IPv6 = cfg.publicIPv6
	if dashboardCert == nil && registry.Resolve(cfg.dashboardDomain) == "" {
		dnsHandler.SetDashboardDomain(cfg.dashboardDomain)
	}
	var magic *certmagic.Config
	if !cfg.devHTTP {
		certmagic.Default.Storage = &certmagic.FileStorage{Path: cfg.certPath}
		certmagic.DefaultACME.Email = cfg.acmeEmail
		certmagic.DefaultACME.Agreed = true
		certmagic.DefaultACME.DNS01Solver = &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{DNSProvider: dnsHandler.TXT}}
		magic = certmagic.NewDefault()
	}
	onDomainAdded := func(domain string) {
		dnsHandler.TXT.AddDomain(domain)
		if magic != nil {
			if err := magic.ManageAsync(runCtx, []string{domain, "*." + domain}); err != nil {
				logger.Error("manage new domain certificates", "domain", domain, "error", err)
			}
		}
	}
	api := (&httpserver.API{
		Store: store, Auth: identity, Zones: registry, Rules: engine, DevHTTP: cfg.devHTTP,
		DashboardDomain: cfg.dashboardDomain, OnDomainAdded: onDomainAdded, Logger: logger,
		RequestLimit: capacity.dashboardAPI,
	}).Handler()
	dashboardHandler, err := httpserver.DashboardHandler(assets, store, api, logger, cfg.dashboardDomain)
	if err != nil {
		return fmt.Errorf("initialize dashboard handler: %w", err)
	}
	callbackHandler := httpserver.CallbackHandler(recorder, registry.Resolve, logger)
	publicHandler := httpserver.WithApexSitesLimit(callbackHandler, registry.IsApex, cfg.siteDir, capacity.siteFiles)
	invalidDNS := func(packet []byte, parseErr error) {
		host, qtype, qclass := dnsserver.PartialQuestion(packet)
		zone := registry.Resolve(host)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := recorder.Record(ctx, db.Event{Protocol: "dns", Kind: "invalid", Host: host, Zone: zone, Port: 53, Data: map[string]any{"raw": packet, "parse_error": parseErr.Error(), "type": qtype, "class": qclass}})
		if err != nil {
			events.LogError(logger, "save malformed DNS packet", err)
		}
	}
	udpConn, err := net.ListenPacket("udp", ":53")
	if err != nil {
		return fmt.Errorf("bind DNS UDP: %w", err)
	}
	defer udpConn.Close()
	dnsTCP, err := net.Listen("tcp", ":53")
	if err != nil {
		return fmt.Errorf("bind DNS TCP: %w", err)
	}
	defer dnsTCP.Close()
	dnsTCP = capacity.dnsTCP.Listener(dnsTCP)
	httpListener, err := net.Listen("tcp", ":80")
	if err != nil {
		return fmt.Errorf("bind HTTP: %w", err)
	}
	defer httpListener.Close()
	httpListener = capacity.callbackTCP.Listener(httpListener)
	dashboardListener, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.dashboardPort))
	if err != nil {
		return fmt.Errorf("bind dashboard port %d: %w", cfg.dashboardPort, err)
	}
	defer dashboardListener.Close()
	dashboardListener = capacity.dashboardTCP.Listener(dashboardListener)
	udpReady, tcpReady := make(chan struct{}), make(chan struct{})
	udpServer := &mdns.Server{PacketConn: udpConn, Net: "udp", Handler: dnsHandler, UDPSize: mdns.MaxMsgSize, MsgAcceptFunc: acceptDNSRequest, MsgInvalidFunc: invalidDNS, DecorateReader: dnsHandler.DecorateReader, NotifyStartedFunc: func() { close(udpReady) }}
	tcpServer := &mdns.Server{Listener: dnsTCP, Net: "tcp", Handler: dnsHandler, MsgAcceptFunc: acceptDNSRequest, MsgInvalidFunc: invalidDNS, DecorateReader: dnsHandler.DecorateReader, NotifyStartedFunc: func() { close(tcpReady) }}
	newHTTPServer := func(handler http.Handler) *http.Server {
		protocols := new(http.Protocols)
		protocols.SetHTTP1(true)
		protocols.SetHTTP2(true)
		protocols.SetUnencryptedHTTP2(true)
		return &http.Server{
			Handler:           handler,
			Protocols:         protocols,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    1 << 20,
		}
	}
	plainHTTP := newHTTPServer(publicHandler)
	secureHTTP := newHTTPServer(publicHandler)
	secureHTTP.Protocols.SetUnencryptedHTTP2(false)
	for _, server := range []*http.Server{plainHTTP, secureHTTP} {
		server.ConnContext = httpserver.CallbackConnContext
		server.ConnState = httpserver.CallbackConnState
	}
	dashboardHTTP := newHTTPServer(dashboardHandler)
	serveErrors := make(chan error, 10)
	var workers sync.WaitGroup
	launch := func(name string, serve func() error) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := serve(); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, smtp.ErrServerClosed) {
				select {
				case serveErrors <- fmt.Errorf("%s: %w", name, err):
				default:
					logger.Error("listener failed", "listener", name, "error", err)
				}
			}
		}()
	}
	launch("DNS UDP", udpServer.ActivateAndServe)
	launch("DNS TCP", tcpServer.ActivateAndServe)
	launch("HTTP", func() error { return plainHTTP.Serve(httpserver.PermissiveListener(httpListener, false)) })
	if cfg.devHTTP {
		launch("dashboard", func() error { return dashboardHTTP.Serve(dashboardListener) })
	}

	var smtpServers []*smtp.Server
	var smtpListeners []net.Listener
	defer func() {
		cancelRun()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		for _, server := range smtpServers {
			if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, smtp.ErrServerClosed) {
				logger.Error("shutdown SMTP", "error", err)
				if closeErr := server.Close(); closeErr != nil && !errors.Is(closeErr, smtp.ErrServerClosed) {
					logger.Error("force close SMTP", "error", closeErr)
				}
				drainCtx, drainCancel := context.WithTimeout(context.Background(), 4*time.Second)
				if drainErr := server.Shutdown(drainCtx); drainErr != nil {
					logger.Error("drain SMTP workers", "error", drainErr)
				}
				drainCancel()
			}
		}
		for _, listener := range smtpListeners {
			if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				logger.Error("close SMTP listener", "error", err)
			}
		}
		for _, server := range []*http.Server{plainHTTP, secureHTTP, dashboardHTTP} {
			if err := server.Shutdown(shutdownCtx); err != nil {
				logger.Error("shutdown HTTP", "error", err)
				if closeErr := server.Close(); closeErr != nil {
					logger.Error("force close HTTP", "error", closeErr)
				}
			}
		}
		for _, server := range []*mdns.Server{udpServer, tcpServer} {
			if err := server.ShutdownContext(shutdownCtx); err != nil {
				logger.Error("shutdown DNS", "error", err)
			}
		}
		dnsHandler.WaitMalformed()
		workers.Wait()
	}()
	workers.Go(func() { events.RunRetention(runCtx, store, logger) })
	for _, ready := range []chan struct{}{udpReady, tcpReady} {
		select {
		case <-ready:
		case err := <-serveErrors:
			return err
		case <-ctx.Done():
			return nil
		}
	}
	if cfg.devHTTP {
		logger.Info("Knock development listeners ready", "domains", cfg.domains, "dashboard_domain", cfg.dashboardDomain, "dashboard_port", cfg.dashboardPort)
		select {
		case err := <-serveErrors:
			return err
		case <-ctx.Done():
			return nil
		}
	}
	httpsListener, err := net.Listen("tcp", ":443")
	if err != nil {
		return fmt.Errorf("bind HTTPS: %w", err)
	}
	defer httpsListener.Close()
	httpsListener = capacity.callbackTCP.Listener(httpsListener)

	names := make([]string, 0, len(configuredDomains)*2)
	for _, domain := range configuredDomains {
		names = append(names, domain, "*."+domain)
	}
	if dashboardCert == nil && !slices.Contains(names, cfg.dashboardDomain) {
		names = append(names, cfg.dashboardDomain)
	}
	certResult := make(chan error, 1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		certResult <- magic.ManageSync(runCtx, names)
	}()
	select {
	case err := <-certResult:
		if err != nil {
			return fmt.Errorf("obtain TLS certificates: %w", err)
		}
	case err := <-serveErrors:
		return err
	case <-ctx.Done():
		return nil
	}
	for _, domain := range cfg.domains {
		if slices.Contains(configuredDomains, domain) {
			continue
		}
		if err := magic.ManageAsync(runCtx, []string{domain, "*." + domain}); err != nil {
			logger.Error("manage stored domain certificates", "domain", domain, "error", err)
		}
	}
	tlsConfig := magic.TLSConfig()
	tlsConfig.GetCertificate = zoneWildcardCertificate(registry, tlsConfig.GetCertificate)
	tlsConfig.MinVersion = tls.VersionTLS12
	// Prefer HTTP/2 when a client offers both protocols. Keep any additional
	// certificate-manager protocols after the HTTP protocols.
	nextProtos := []string{"h2", "http/1.1"}
	for _, proto := range tlsConfig.NextProtos {
		if proto != "h2" && proto != "http/1.1" {
			nextProtos = append(nextProtos, proto)
		}
	}
	tlsConfig.NextProtos = nextProtos
	smtpTLSConfig := tlsConfig.Clone()
	smtpTLSConfig.NextProtos = nil
	dashboardTLS := dashboardTLSConfig(cfg.dashboardDomain, dashboardCert, magic.GetCertificate)
	launch("dashboard HTTPS", func() error { return dashboardHTTP.Serve(tls.NewListener(dashboardListener, dashboardTLS)) })
	launch("HTTPS", func() error {
		return secureHTTP.Serve(httpserver.PermissiveListener(tls.NewListener(httpsListener, tlsConfig), true, secureHTTP))
	})
	for _, port := range []int{25, 465, 587, 2525} {
		listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			return fmt.Errorf("bind SMTP %d: %w", port, err)
		}
		listener = capacity.smtpTCP.Listener(listener)
		server := smtpserver.NewServer(recorder, registry.Resolve, port, smtpTLSConfig)
		server.Domain = cfg.domains[0]
		smtpServers = append(smtpServers, server)
		if port == 465 {
			listener = tls.NewListener(listener, smtpTLSConfig)
		}
		smtpListeners = append(smtpListeners, listener)
		name := fmt.Sprintf("SMTP %d", port)
		launch(name, func() error { return server.Serve(listener) })
	}
	logger.Info("Knock listeners ready", "domains", cfg.domains, "dashboard_domain", cfg.dashboardDomain, "dashboard_port", cfg.dashboardPort)
	select {
	case err := <-serveErrors:
		return err
	case <-ctx.Done():
		return nil
	}
}

// miekg/dns normally rejects unusual question counts, opcodes and sections
// before ServeDNS. Let every decodable query reach the capture handler.
func acceptDNSRequest(header mdns.Header) mdns.MsgAcceptAction {
	if header.Bits&0x8000 != 0 {
		return mdns.MsgIgnore
	}
	return mdns.MsgAccept
}

func openStore(ctx context.Context, dsn string, logger *slog.Logger, maxOpen, maxIdle int) (*db.Store, error) {
	deadline, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var lastErr error
	for {
		attempt, attemptCancel := context.WithTimeout(deadline, 30*time.Second)
		store, err := db.OpenWithPool(attempt, dsn, maxOpen, maxIdle)
		attemptCancel()
		if err == nil {
			return store, nil
		}
		lastErr = err
		if deadline.Err() != nil {
			return nil, fmt.Errorf("connect to PostgreSQL: %w", errors.Join(deadline.Err(), lastErr))
		}
		logger.Warn("waiting for PostgreSQL", "error", err)
		select {
		case <-deadline.Done():
			return nil, fmt.Errorf("connect to PostgreSQL: %w", errors.Join(deadline.Err(), lastErr))
		case <-time.After(time.Second):
		}
	}
}
