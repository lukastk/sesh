package daemon

import (
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// gzipJSON gzip-compresses JSON responses for clients that send
// `Accept-Encoding: gzip` (issue #29). The full mesh snapshot is ~4 MB of
// repetitive JSON on a large machine; over a slow link a peer's fetch exceeds
// its timeout, so the peer is shown OFFLINE even though its daemon is healthy.
//
// Only responses whose Content-Type is application/json are compressed. Every
// other route passes through untouched: media served with http.ServeContent
// (Range and byte-exact Content-Length semantics), WebSocket upgrades (the
// wrapper also skips any request carrying an Upgrade header), and any stream
// that is not declared as JSON. Responses without a body (304, 204, 1xx) and
// HEAD responses are never compressed.
//
// The ETag stays the strong validator of the uncompressed JSON. The conditional
// path compares If-None-Match inside the handler, before this wrapper, so a
// 304 is the same whether or not the client accepts gzip. Responses that could
// vary by encoding carry `Vary: Accept-Encoding`.
func gzipJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w, acceptsGzip: acceptsGzip(r.Header)}
		next.ServeHTTP(gw, r)
		gw.finish()
	})
}

// acceptsGzip reports whether the request lists gzip with a non-zero quality.
// A malformed q value is treated as refusal: identity is always a valid
// response, so declining to compress is the safe direction.
func acceptsGzip(h http.Header) bool {
	for _, field := range h.Values("Accept-Encoding") {
		for _, item := range strings.Split(field, ",") {
			coding, params, _ := strings.Cut(item, ";")
			if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
				continue
			}
			q := 1.0
			for _, p := range strings.Split(params, ";") {
				name, value, ok := strings.Cut(strings.TrimSpace(p), "=")
				if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
					continue
				}
				parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil {
					return false
				}
				q = parsed
			}
			return q > 0
		}
	}
	return false
}

// gzipWriters recycles gzip encoders: the mesh polls every peer each tick, and
// a fresh encoder allocates its full compression state on every response.
var gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}

// gzipResponseWriter decides at WriteHeader (or the first Write) whether the
// response body is compressed. Handlers therefore keep setting headers and
// status as usual.
type gzipResponseWriter struct {
	http.ResponseWriter
	acceptsGzip bool
	decided     bool
	zw          *gzip.Writer
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.decided {
		g.ResponseWriter.WriteHeader(code)
		return
	}
	g.decided = true
	h := g.ResponseWriter.Header()
	if !isJSONBodyResponse(code, h) {
		g.ResponseWriter.WriteHeader(code)
		return
	}
	// JSON responses vary by Accept-Encoding whenever the client may ask for gzip.
	addVary(h, "Accept-Encoding")
	if !g.acceptsGzip {
		g.ResponseWriter.WriteHeader(code)
		return
	}
	zw := gzipWriters.Get().(*gzip.Writer)
	zw.Reset(g.ResponseWriter)
	g.zw = zw
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.decided {
		g.WriteHeader(http.StatusOK)
	}
	if g.zw != nil {
		return g.zw.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

// Flush forwards to the client. A compressing writer flushes its encoder first,
// so every byte written so far reaches the client.
func (g *gzipResponseWriter) Flush() {
	if g.zw != nil {
		_ = g.zw.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

// finish closes the encoder, which writes the gzip trailer, and returns it to
// the pool. A response that never wrote anything has no encoder.
func (g *gzipResponseWriter) finish() {
	if g.zw == nil {
		return
	}
	if err := g.zw.Close(); err != nil {
		// The trailer could not reach the client, so the body is incomplete. The
		// handler has returned and cannot report it; aborting the connection is
		// the only signal left, and the client sees an unexpected EOF.
		panic(http.ErrAbortHandler)
	}
	g.zw.Reset(nil)
	gzipWriters.Put(g.zw)
	g.zw = nil
}

// isJSONBodyResponse reports whether a response carries a JSON body this
// wrapper may compress: a status that allows a body and a declared JSON
// content type not already encoded.
func isJSONBodyResponse(code int, h http.Header) bool {
	if code < 200 || code == http.StatusNoContent || code == http.StatusNotModified {
		return false
	}
	if h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" {
		return false
	}
	mediaType, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	return strings.EqualFold(strings.TrimSpace(mediaType), "application/json")
}
