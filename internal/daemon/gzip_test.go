package daemon

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lukastk/sesh/internal/api"
	"github.com/lukastk/sesh/internal/client"
)

// manySnapshotThreads seeds enough threads that the snapshot is large and
// repetitive, like a real machine's (issue #29: 5174 threads, ~4 MB).
func manySnapshotThreads(n int) []api.ThreadSnapshot {
	out := make([]api.ThreadSnapshot, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, snap(fmt.Sprintf("thread-%05d", i), i%3 == 0, api.Headful))
	}
	return out
}

// rawGet performs one request with transparent decompression disabled, so the
// test sees exactly what the server put on the wire.
func rawGet(t *testing.T, url string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	tr := &http.Transport{DisableCompression: true}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, body
}

func gunzipAll(t *testing.T, data []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip header: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip body: %v", err)
	}
	return out
}

// TestSnapshotGzipVersusIdentity: the same large snapshot, requested with and
// without Accept-Encoding: gzip. The compressed body must be smaller and decode
// to the identical bytes; the identity body must be the plain JSON.
func TestSnapshotGzipVersusIdentity(t *testing.T) {
	d := seedMaintDaemon(t, manySnapshotThreads(2000)...)
	srv := httptest.NewServer(gzipJSON(http.HandlerFunc(d.handleSnapshot)))
	defer srv.Close()

	plainResp, plainBody := rawGet(t, srv.URL, nil)
	if plainResp.StatusCode != http.StatusOK {
		t.Fatalf("identity status = %d", plainResp.StatusCode)
	}
	if ce := plainResp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("identity response must not be encoded, got Content-Encoding %q", ce)
	}
	if plainResp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("identity Content-Type = %q", plainResp.Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(string(plainBody), "{") {
		t.Fatalf("identity body is not a JSON object")
	}

	gzResp, gzBody := rawGet(t, srv.URL, map[string]string{"Accept-Encoding": "gzip"})
	if gzResp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip-accepting request got Content-Encoding %q, want gzip", gzResp.Header.Get("Content-Encoding"))
	}
	if !strings.Contains(gzResp.Header.Get("Vary"), "Accept-Encoding") {
		t.Errorf("compressed response Vary = %q, want Accept-Encoding", gzResp.Header.Get("Vary"))
	}
	if gzResp.Header.Get("Content-Length") != "" && gzResp.Header.Get("Content-Length") != fmt.Sprint(len(gzBody)) {
		t.Errorf("Content-Length %q does not match the compressed body (%d bytes)", gzResp.Header.Get("Content-Length"), len(gzBody))
	}
	if len(gzBody)*4 > len(plainBody) {
		t.Errorf("compression too weak: %d -> %d bytes", len(plainBody), len(gzBody))
	}
	if decoded := gunzipAll(t, gzBody); !bytes.Equal(decoded, plainBody) {
		t.Fatalf("decoded gzip body differs from the identity body (%d vs %d bytes)", len(decoded), len(plainBody))
	}
}

// TestRemoteClientReceivesCompressedSnapshot: the production client
// (client.NewRemote, default transport) negotiates gzip on its own, and the
// decoded snapshot is the full thread set.
func TestRemoteClientReceivesCompressedSnapshot(t *testing.T) {
	d := seedMaintDaemon(t, manySnapshotThreads(500)...)
	var sawGzip bool
	h := gzipJSON(http.HandlerFunc(d.handleSnapshot))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawGzip = strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	c := client.NewRemote(strings.TrimPrefix(srv.URL, "http://"), "")

	ms, etag, notMod, err := c.SnapshotConditional(t.Context(), "", "")
	if err != nil || notMod {
		t.Fatalf("fetch: err=%v notMod=%v", err, notMod)
	}
	if !sawGzip {
		t.Fatalf("the default client transport did not advertise gzip")
	}
	if len(ms.Threads) != 500 {
		t.Fatalf("decoded snapshot has %d threads, want 500", len(ms.Threads))
	}
	if etag == "" || ms.Generation == "" {
		t.Fatalf("compressed full fetch lost its ETag (%q) or cursor (%q)", etag, ms.Generation)
	}
}

// TestSnapshotETagAndDeltaWorkCompressed: the 304 and the delta paths must hold
// when the client accepts gzip. A 304 is bodyless and not encoded.
func TestSnapshotETagAndDeltaWorkCompressed(t *testing.T) {
	d := seedMaintDaemon(t, manySnapshotThreads(300)...)
	srv := httptest.NewServer(gzipJSON(http.HandlerFunc(d.handleSnapshot)))
	defer srv.Close()
	gz := map[string]string{"Accept-Encoding": "gzip"}

	full, body := rawGet(t, srv.URL, gz)
	etag := full.Header.Get("ETag")
	if etag == "" {
		t.Fatalf("compressed full response has no ETag")
	}
	gen := gunzipSnapshotGeneration(t, body)

	notModified, notModBody := rawGet(t, srv.URL, map[string]string{"Accept-Encoding": "gzip", "If-None-Match": etag})
	if notModified.StatusCode != http.StatusNotModified {
		t.Fatalf("matching If-None-Match = %d, want 304", notModified.StatusCode)
	}
	if notModified.Header.Get("Content-Encoding") != "" || len(notModBody) != 0 {
		t.Fatalf("304 carried an encoding (%q) or a body (%d bytes)", notModified.Header.Get("Content-Encoding"), len(notModBody))
	}

	// A change of one thread: the delta since the cursor carries exactly that row.
	pubThread(d, snap("thread-00007", false, api.Headless))
	delta, deltaBody := rawGet(t, srv.URL+"?since="+gen, gz)
	if delta.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("delta response not compressed for a gzip client")
	}
	plain := gunzipAll(t, deltaBody)
	if !bytes.Contains(plain, []byte(`"delta":true`)) {
		t.Fatalf("delta response is not a delta: %s", plain)
	}
	if !bytes.Contains(plain, []byte("thread-00007")) {
		t.Fatalf("delta does not carry the changed thread")
	}
}

// gunzipSnapshotGeneration reads the delta cursor out of a compressed snapshot.
func gunzipSnapshotGeneration(t *testing.T, body []byte) string {
	t.Helper()
	var probe struct {
		Generation string `json:"generation"`
	}
	if err := json.Unmarshal(gunzipAll(t, body), &probe); err != nil {
		t.Fatalf("decode snapshot cursor: %v", err)
	}
	if probe.Generation == "" {
		t.Fatalf("snapshot carries no generation cursor")
	}
	return probe.Generation
}

// TestGzipSkipsMediaAndRanges: a media response (ServeContent with
// Content-Type image/png) is never compressed, and its Range semantics survive.
func TestGzipSkipsMediaAndRanges(t *testing.T) {
	payload := bytes.Repeat([]byte("abcdefgh"), 512)
	srv := httptest.NewServer(gzipJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		http.ServeContent(w, r, "x.png", time.Unix(0, 0), bytes.NewReader(payload))
	})))
	defer srv.Close()

	resp, body := rawGet(t, srv.URL, map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-9"})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range request status = %d, want 206", resp.StatusCode)
	}
	if ce := resp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("media response was encoded (%q)", ce)
	}
	if !bytes.Equal(body, payload[:10]) {
		t.Fatalf("range body = %q, want the first 10 bytes", body)
	}
}

// TestGzipSkipsUpgradeRequests: a request carrying an Upgrade header is
// passed through even when the handler writes JSON.
func TestGzipSkipsUpgradeRequests(t *testing.T) {
	srv := httptest.NewServer(gzipJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"ok": "yes"})
	})))
	defer srv.Close()

	resp, _ := rawGet(t, srv.URL, map[string]string{"Accept-Encoding": "gzip", "Upgrade": "websocket"})
	if ce := resp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("upgrade request response was encoded (%q)", ce)
	}
}

// TestGzipRespectsQValueAndIdentity: gzip;q=0 and a malformed q are refused;
// gzip with a positive q and other codings in the list are accepted.
func TestGzipRespectsQValueAndIdentity(t *testing.T) {
	cases := map[string]bool{
		"":                         false,
		"identity":                 false,
		"gzip":                     true,
		"GZIP":                     true,
		"br, gzip;q=0.5":           true,
		"gzip;q=0":                 false,
		"gzip; q=0.0, identity":    false,
		"gzip;q=abc":               false,
		"deflate, gzip;q=0.1":      true,
		"gzip;q=0.9, identity;q=1": true,
	}
	for field, want := range cases {
		h := http.Header{}
		if field != "" {
			h.Set("Accept-Encoding", field)
		}
		if got := acceptsGzip(h); got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", field, got, want)
		}
	}
}

// TestGzipFlushReachesClientBeforeHandlerEnds: a streamed JSON body flushed
// mid-response is decodable by the client before the handler writes the rest.
func TestGzipFlushReachesClientBeforeHandlerEnds(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(gzipJSON(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"first":`))
		http.NewResponseController(w).Flush()
		<-release
		_, _ = w.Write([]byte(`1}`))
	})))
	defer srv.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	tr := &http.Transport{DisableCompression: true}
	defer tr.CloseIdleConnections()
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, len(`{"first":`))
		_, _ = io.ReadFull(zr, buf)
		got <- string(buf)
	}()
	select {
	case s := <-got:
		if s != `{"first":` {
			t.Fatalf("flushed prefix = %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("flushed bytes did not reach the client before the handler finished")
	}
	close(release)
	rest, err := io.ReadAll(zr)
	if err != nil || string(rest) != "1}" {
		t.Fatalf("rest = %q, err = %v", rest, err)
	}
}
