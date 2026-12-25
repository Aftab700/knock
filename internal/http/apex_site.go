package httpserver

import (
	_ "embed"
	"html"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Aftab700/knock/internal/netlimit"
)

//go:embed apex_site.html
var defaultApexSite string

// WithApexSites serves public static sites on registered base domains.
func WithApexSites(callback http.Handler, isApex func(string) bool, directory string) http.Handler {
	return WithApexSitesLimit(callback, isApex, directory, netlimit.New(32))
}

func WithApexSitesLimit(callback http.Handler, isApex func(string) bool, directory string, files *netlimit.Limit) http.Handler {
	// An HTTP/2 connection can have many active streams. Bound the number
	// holding site files open independently of the TCP connection limit.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		host := requestHostname(r.Host)
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
			path == "/api" || strings.HasPrefix(path, "/api/") || !isApex(host) || !siteRequest(r, host) {
			callback.ServeHTTP(w, r)
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		name := strings.TrimPrefix(path, "/")
		if strings.HasSuffix(path, "/") {
			name += "index.html"
		}
		if !fs.ValidPath(name) || strings.HasPrefix(name, ".") || strings.Contains(name, "/.") || strings.Contains(name, `\`) {
			http.NotFound(w, r)
			return
		}

		if !files.Acquire() {
			http.Error(w, "site is busy", http.StatusServiceUnavailable)
			return
		}
		defer files.Release()
		if serveSiteFile(w, r, directory, host, name) {
			return
		}
		if name == "index.html" {
			page := strings.ReplaceAll(defaultApexSite, "{{domain}}", html.EscapeString(host))
			http.ServeContent(w, r, name, time.Time{}, strings.NewReader(page))
			return
		}
		http.NotFound(w, r)
	})
}

func siteRequest(r *http.Request, host string) bool {
	if input, _ := r.Context().Value(callbackContextKey{}).(*callbackInput); input != nil {
		if input.malformed || (input.secure && !strings.EqualFold(strings.TrimSuffix(input.serverName, "."), host)) {
			return false
		}
	}
	if trustedH2, _ := r.Context().Value(h2CaptureContextKey{}).(bool); trustedH2 && r.Header.Get(h2CaptureHeader) != "" {
		return false
	}
	return r.TLS == nil || strings.EqualFold(strings.TrimSuffix(r.TLS.ServerName, "."), host)
}

func serveSiteFile(w http.ResponseWriter, r *http.Request, directory, host, name string) bool {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return false
	}
	defer root.Close()
	site, err := root.OpenRoot(host)
	if err != nil {
		return false
	}
	defer site.Close()
	// Check the type before opening so an accidentally published FIFO cannot
	// block a request. Only trusted operators can write to the site folders.
	if info, err := site.Stat(name); err != nil || !info.Mode().IsRegular() {
		return false
	}
	file, err := site.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	http.ServeContent(w, r, name, info.ModTime(), file)
	return true
}
