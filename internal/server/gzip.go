package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

var gzipWriterPool = sync.Pool{
	New: func() interface{} {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	bypass      bool
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	// Never gzip responses without a body (204 No Content, 304 Not Modified, 1xx).
	if code == http.StatusNoContent || code == http.StatusNotModified || (code >= 100 && code < 200) {
		w.bypass = true
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.Header().Del("Content-Length")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Add("Vary", "Accept-Encoding")
	w.ResponseWriter.WriteHeader(code)
}

func (w *gzipResponseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.bypass {
		return w.ResponseWriter.Write(b)
	}
	return w.gz.Write(b)
}

func shouldGzipPath(p string) bool {
	if strings.HasPrefix(p, "/api/attachments/") || p == "/api/skills/bundle.zip" {
		return false
	}
	if strings.HasPrefix(p, "/api/") {
		return true
	}
	lower := strings.ToLower(p)
	return lower == "/" || strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".js") ||
		strings.HasSuffix(lower, ".mjs") || strings.HasSuffix(lower, ".css") || strings.HasSuffix(lower, ".svg")
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || !shouldGzipPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		gz := gzipWriterPool.Get().(*gzip.Writer)
		gz.Reset(w)
		grw := &gzipResponseWriter{ResponseWriter: w, gz: gz}
		defer func() {
			if grw.wroteHeader && !grw.bypass {
				_ = gz.Close()
			}
			gzipWriterPool.Put(gz)
		}()
		next.ServeHTTP(grw, r)
	})
}
