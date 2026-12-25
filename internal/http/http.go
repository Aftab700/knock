package httpserver

import (
	"context"
	"crypto/tls"
	"embed"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/events"
	"github.com/Aftab700/knock/internal/rules"
)

type ZoneFunc func(string) string

func requestHostname(host string) string {
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// DashboardHandler serves the embedded UI and API on the dedicated dashboard listener.
func DashboardHandler(assets embed.FS, store *db.Store, api http.Handler, logger *slog.Logger, domain string) (http.Handler, error) {
	dist, err := fs.Sub(assets, "ui/dist")
	if err != nil {
		return nil, err
	}
	files := http.FileServer(http.FS(dist))
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := store.DB.PingContext(ctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"status":"ok"}`); err != nil {
			logger.Error("write health response", "error", err)
		}
	})
	mux.HandleFunc("/api/rules/schema", rules.SchemaHandler)
	mux.Handle("/api/", api)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" || strings.HasPrefix(r.URL.Path, "/assets/") {
			files.ServeHTTP(w, r)
			return
		}
		if _, err := fs.Stat(dist, strings.TrimPrefix(r.URL.Path, "/")); err == nil {
			files.ServeHTTP(w, r)
			return
		}
		clone := r.Clone(r.Context())
		clone.URL.Path = "/"
		files.ServeHTTP(w, clone)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if parsed, _, err := net.SplitHostPort(host); err == nil {
			host = parsed
		}
		if !strings.EqualFold(strings.TrimSuffix(host, "."), domain) ||
			(r.TLS != nil && !strings.EqualFold(strings.TrimSuffix(r.TLS.ServerName, "."), domain)) {
			http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
			return
		}
		// Tenant callback hosts can serve user-controlled HTML on sibling
		// subdomains. Keep that content from framing the administrator UI.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' blob:; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	}), nil
}

// CallbackHandler records requests routed to it, including requests without a
// configured zone. It never serves dashboard assets or API routes.
func CallbackHandler(writer db.EventRecorder, zoneFor ZoneFunc, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, _ := r.Context().Value(callbackContextKey{}).(*callbackInput)
		if input != nil && input.secure && r.TLS == nil {
			r.TLS = &tls.ConnectionState{ServerName: input.serverName}
		}
		host := requestHostname(r.Host)
		zone := zoneFor(host)
		body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024+1))
		headers := r.Header
		hostHeader := r.Host
		var h2Original h2Capture
		trustedH2, _ := r.Context().Value(h2CaptureContextKey{}).(bool)
		if encoded := r.Header.Get(h2CaptureHeader); trustedH2 && encoded != "" {
			if captured, ok := decodeH2Capture(encoded); ok {
				h2Original = captured
				headers = r.Header.Clone()
				headers.Del(h2CaptureHeader)
				for name, values := range h2Original.Fields {
					headers[name] = values
				}
				if authorities := h2Original.Fields[":authority"]; len(authorities) != 0 {
					hostHeader = authorities[0]
				}
			}
		}
		trailers := r.Trailer
		var h2OriginalTrailer h2Capture
		if encoded := r.Trailer.Get(h2CaptureHeader); trustedH2 && encoded != "" {
			if captured, ok := decodeH2Capture(encoded); ok {
				h2OriginalTrailer = captured
				trailers = r.Trailer.Clone()
				trailers.Del(h2CaptureHeader)
				for name, values := range h2OriginalTrailer.Fields {
					trailers[name] = values
				}
			}
		}
		if input != nil && input.malformed {
			headers = r.Header.Clone()
			for name, values := range input.fields {
				headers[name] = values
				if strings.EqualFold(name, "Host") && len(values) != 0 {
					hostHeader = values[0]
				}
			}
		}
		data := map[string]any{"method": r.Method, "path": r.URL.RequestURI(), "proto": r.Proto, "host_header": hostHeader, "headers": headers, "trailers": trailers}
		if input != nil && input.malformed {
			data["malformed"] = true
			data["raw_request_line"] = input.requestLine
			data["raw_headers"] = input.headers
			data["headers_truncated"] = input.truncated
		}
		if h2Original.Fields != nil || h2Original.Raw != nil || h2Original.ParseError != "" {
			data["malformed"] = true
			data["raw_headers"] = h2Original.Raw
			data["headers_truncated"] = h2Original.Truncated
			if h2Original.ParseError != "" {
				data["parse_error"] = h2Original.ParseError
			}
		}
		if h2OriginalTrailer.Fields != nil || h2OriginalTrailer.Raw != nil || h2OriginalTrailer.ParseError != "" {
			data["malformed"] = true
			data["raw_trailers"] = h2OriginalTrailer.Raw
			data["trailers_truncated"] = h2OriginalTrailer.Truncated
			if h2OriginalTrailer.ParseError != "" {
				data["trailer_parse_error"] = h2OriginalTrailer.ParseError
			}
		}
		if err != nil {
			logger.Error("read HTTP body", "error", err)
			data["body_error"] = err.Error()
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		port := 80
		if r.TLS != nil {
			port = 443
		}
		truncated := len(body) > 64*1024
		if truncated {
			body = body[:64*1024]
		}
		data["body"] = body
		data["truncated"] = truncated
		result, err := writer.Record(ctx, db.Event{Protocol: "http", Kind: "request", Host: host, Zone: zone, Port: port, Remote: r.RemoteAddr, Data: data})
		cancel()
		if err != nil {
			events.LogError(logger, "save HTTP event", err)
			writeDefaultCallback(w, r, logger)
			return
		}
		captured := &responseCapture{ResponseWriter: w}
		if result.Response != nil && result.Response.HTTP != nil {
			for name, value := range result.Response.HTTP.Headers {
				captured.Header().Set(name, value)
			}
			if result.Response.HTTP.ContentType != "" {
				captured.Header().Set("Content-Type", result.Response.HTTP.ContentType)
			} else if result.Response.HTTP.Body != "" {
				captured.Header().Set("Content-Type", "text/plain; charset=utf-8")
			}
			captured.WriteHeader(result.Response.HTTP.Status)
			if r.Method != http.MethodHead && result.Response.HTTP.Body != "" {
				if _, err := io.WriteString(captured, result.Response.HTTP.Body); err != nil {
					logger.Error("write custom HTTP response", "error", err)
				}
			}
		} else {
			writeDefaultCallback(captured, r, logger)
		}
		responseCtx, responseCancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := writer.SaveResponse(responseCtx, result.ID, captured.raw(r.Proto)); err != nil {
			events.LogError(logger, "save HTTP response", err, "event_id", result.ID)
		}
		responseCancel()
	})
}

func writeDefaultCallback(w http.ResponseWriter, r *http.Request, logger *slog.Logger) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		if _, err := io.WriteString(w, "Hello\n"); err != nil {
			logger.Error("write HTTP callback response", "error", err)
		}
	}
}
