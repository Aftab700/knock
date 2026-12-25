package httpserver

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const maxCapturedResponseBody = 64 * 1024

// responseCapture records what the handler writes while forwarding each write
// to the client. The body is bounded so a large response cannot fill the DB.
type responseCapture struct {
	http.ResponseWriter
	status    int
	headers   http.Header
	body      []byte
	truncated bool
}

func (w *responseCapture) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseCapture) WriteHeader(status int) {
	if status >= 200 && w.status == 0 {
		w.status = status
		w.headers = w.Header().Clone()
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseCapture) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
		w.headers = w.Header().Clone()
	}
	n, err := w.ResponseWriter.Write(body)
	if available := maxCapturedResponseBody - len(w.body); n > available {
		w.body = append(w.body, body[:available]...)
		w.truncated = true
	} else {
		w.body = append(w.body, body[:n]...)
	}
	return n, err
}

func (w *responseCapture) raw(protocol string) string {
	if w.status == 0 {
		w.status = http.StatusOK
		w.headers = w.Header().Clone()
	}
	if protocol == "" {
		protocol = "HTTP/1.1"
	}
	var raw strings.Builder
	raw.Grow(len(w.body) + 256)
	raw.WriteString(protocol)
	raw.WriteByte(' ')
	raw.WriteString(strconv.Itoa(w.status))
	if reason := http.StatusText(w.status); reason != "" {
		raw.WriteByte(' ')
		raw.WriteString(reason)
	}
	raw.WriteString("\r\n")
	names := make([]string, 0, len(w.headers))
	for name := range w.headers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, value := range w.headers[name] {
			raw.WriteString(name)
			raw.WriteString(": ")
			raw.WriteString(value)
			raw.WriteString("\r\n")
		}
	}
	raw.WriteString("\r\n")
	raw.Write(w.body)
	if w.truncated {
		raw.WriteString("\n[response body truncated at 64 KiB]")
	}
	return raw.String()
}
