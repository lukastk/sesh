package daemon

// Tests for long-polling on /v1/snapshot (schema 79, lukastk/sesh#31): the peer
// holds a sync request that has nothing to send, and the syncer goes round
// again as soon as it is answered. The server under test is the real
// handleSnapshot behind the real gzip wrapper of the TCP API; the client is the
// real client and the real meshSync on a real store.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukastk/sesh/internal/api"
	"github.com/lukastk/sesh/internal/client"
	"github.com/lukastk/sesh/internal/config"
	"github.com/lukastk/sesh/internal/peers"
	"github.com/lukastk/sesh/internal/store"
)

// pubAnnounce publishes rows the way one maintainer tick does: every row, then
// one announcement.
func pubAnnounce(d *Daemon, rows ...api.ThreadSnapshot) {
	for _, r := range rows {
		pubThread(d, r)
	}
	d.maint.announce()
}

// longPollServer serves the owner daemon's snapshot the way its TCP API does
// (gzip wrapper included), plus /v1/health.
func longPollServer(t *testing.T, d *Daemon) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/snapshot", d.handleSnapshot)
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	srv := httptest.NewServer(gzipJSON(mux))
	t.Cleanup(srv.Close)
	return srv
}

func heldClient(srv *httptest.Server) *client.Client {
	return client.NewRemoteHeld(strings.TrimPrefix(srv.URL, "http://"), "")
}

type heldResult struct {
	res  client.SnapshotResult
	err  error
	took time.Duration
}

// askHeld issues one long-poll in the background.
func askHeld(ctx context.Context, c *client.Client, since string, wait time.Duration, onAlive func()) <-chan heldResult {
	out := make(chan heldResult, 1)
	go func() {
		start := time.Now()
		res, err := c.SnapshotWith(ctx, client.SnapshotOptions{Since: since, Partial: true, Wait: wait, OnAlive: onAlive})
		out <- heldResult{res, err, time.Since(start)}
	}()
	return out
}

func mustAnswer(t *testing.T, ch <-chan heldResult, within time.Duration, what string) heldResult {
	t.Helper()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("%s: %v", what, r.err)
		}
		return r
	case <-time.After(within):
		t.Fatalf("%s: no answer within %v", what, within)
		return heldResult{}
	}
}

func mustStillHold(t *testing.T, ch <-chan heldResult, d time.Duration, what string) {
	t.Helper()
	select {
	case r := <-ch:
		t.Fatalf("%s: answered after %v (err %v, %+v); it should still be held", what, r.took, r.err, r.res.Snapshot)
	case <-time.After(d):
	}
}

func waitersGone(t *testing.T, d *Daemon) {
	t.Helper()
	waitUntilDaemon(t, 2*time.Second, func() bool { return d.snapWaiters.Load() == 0 })
}

// TestLongPollAdvertisedOnEveryAnswer: the capability header is on the full
// snapshot, on a delta and on a 304 — a caller learns it from whatever it asked.
func TestLongPollAdvertisedOnEveryAnswer(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	c := heldClient(longPollServer(t, d))
	full, err := c.SnapshotWith(t.Context(), client.SnapshotOptions{})
	if err != nil || !full.LongPoll || full.ETag == "" {
		t.Fatalf("full snapshot: err=%v longPoll=%v etag=%q", err, full.LongPoll, full.ETag)
	}
	if nm, err := c.SnapshotWith(t.Context(), client.SnapshotOptions{ETag: full.ETag}); err != nil || !nm.NotModified || !nm.LongPoll {
		t.Fatalf("304: err=%v notModified=%v longPoll=%v", err, nm.NotModified, nm.LongPoll)
	}
	if dl, err := c.SnapshotWith(t.Context(), client.SnapshotOptions{Since: full.Snapshot.Generation}); err != nil || !dl.Snapshot.Delta || !dl.LongPoll {
		t.Fatalf("delta: err=%v delta=%v longPoll=%v", err, dl.Snapshot.Delta, dl.LongPoll)
	}
}

// TestLongPollAnswersAtOnceWhenThereIsSomething: a waiting request whose cursor
// is already behind is answered immediately, exactly like a request that did
// not ask to wait — and so is a request without `wait` when nothing changed
// (old client <-> new server: unchanged).
func TestLongPollAnswersAtOnceWhenThereIsSomething(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	c := heldClient(longPollServer(t, d))
	full, _ := c.SnapshotWith(t.Context(), client.SnapshotOptions{})
	cur := full.Snapshot.Generation

	s := richSnap("t1")
	s.Busy = api.BusyBusy
	pubAnnounce(d, s)
	r := mustAnswer(t, askHeld(t.Context(), c, cur, 10*time.Second, nil), time.Second, "a request behind the owner")
	if r.took > 300*time.Millisecond || len(r.res.Snapshot.Patches) != 1 {
		t.Fatalf("took %v, %d patches: changes that already exist must be sent at once", r.took, len(r.res.Snapshot.Patches))
	}

	// No wait, nothing changed: the immediate empty delta of schema 41.
	start := time.Now()
	plain, err := c.SnapshotWith(t.Context(), client.SnapshotOptions{Since: r.res.Snapshot.Generation, Partial: true})
	if err != nil || !plain.Snapshot.Delta || !emptyDelta(plain.Snapshot) || time.Since(start) > 300*time.Millisecond {
		t.Fatalf("a request without wait must be answered at once with the empty delta: err=%v took=%v %+v", err, time.Since(start), plain.Snapshot)
	}
	if d.snapWaiters.Load() != 0 {
		t.Fatalf("%d requests still held", d.snapWaiters.Load())
	}
}

// TestLongPollHoldsThenWakesOnChange: with nothing to send the request is held;
// the tick that publishes a change answers it at once, with everything that
// tick published in ONE delta.
func TestLongPollHoldsThenWakesOnChange(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"), richSnap("t2"), richSnap("t3"))
	c := heldClient(longPollServer(t, d))
	full, _ := c.SnapshotWith(t.Context(), client.SnapshotOptions{})

	ch := askHeld(t.Context(), c, full.Snapshot.Generation, 20*time.Second, nil)
	mustStillHold(t, ch, 400*time.Millisecond, "a request with nothing to send")
	if d.snapWaiters.Load() != 1 {
		t.Fatalf("held requests = %d, want 1", d.snapWaiters.Load())
	}

	// One tick changes three threads. Published but not yet announced, the
	// request stays held: it is the END of the tick that wakes it.
	a, b, cc := richSnap("t1"), richSnap("t2"), richSnap("t3")
	a.LastActiveUnix++
	b.Busy = api.BusyBusy
	cc.Name = "renamed"
	pubThread(d, a)
	pubThread(d, b)
	mustStillHold(t, ch, 150*time.Millisecond, "a request during a tick that has not finished")
	pubThread(d, cc)
	woke := time.Now()
	d.maint.announce()
	r := mustAnswer(t, ch, time.Second, "the held request after the change")
	if lag := time.Since(woke); lag > 200*time.Millisecond {
		t.Fatalf("the answer came %v after the change was announced", lag)
	}
	if !r.res.Snapshot.Delta || len(r.res.Snapshot.Patches) != 3 || r.res.Snapshot.Generation == full.Snapshot.Generation {
		t.Fatalf("want one delta with all three changes and an advanced cursor, got %+v", r.res.Snapshot)
	}
	waitersGone(t, d)

	// An announcement with nothing behind it for THIS cursor does not answer.
	ch = askHeld(t.Context(), c, r.res.Snapshot.Generation, 20*time.Second, nil)
	mustStillHold(t, ch, 200*time.Millisecond, "a caught-up request")
	d.maint.announce() // nothing changed: no wake at all
	mustStillHold(t, ch, 200*time.Millisecond, "a request after an empty announcement")
	pubAnnounce(d, richSnap("t4"))
	if r := mustAnswer(t, ch, time.Second, "the held request after a new thread"); len(r.res.Snapshot.Threads) != 1 {
		t.Fatalf("a new thread must arrive as a whole row, got %+v", r.res.Snapshot)
	}
}

// TestLongPollExpiresWithEmptyDelta: nothing changes for the whole wait => the
// empty delta, with the same cursor, at the end of the wait (not before). The
// server caps the wait it is asked for.
func TestLongPollExpiresWithEmptyDelta(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	c := heldClient(longPollServer(t, d))
	full, _ := c.SnapshotWith(t.Context(), client.SnapshotOptions{})

	r := mustAnswer(t, askHeld(t.Context(), c, full.Snapshot.Generation, 700*time.Millisecond, nil), 3*time.Second, "an expiring wait")
	if r.took < 650*time.Millisecond || r.took > 1500*time.Millisecond {
		t.Fatalf("a 700 ms wait was answered after %v", r.took)
	}
	if !r.res.Snapshot.Delta || !emptyDelta(r.res.Snapshot) || r.res.Snapshot.Generation != full.Snapshot.Generation {
		t.Fatalf("an expired wait must answer the empty delta with the cursor unchanged, got %+v", r.res.Snapshot)
	}
	waitersGone(t, d)
	if maxSnapshotWait > 2*time.Minute || maxSnapshotWait < meshLongPollWait {
		t.Fatalf("maxSnapshotWait = %v: it must cap a request, and admit the %v the syncer asks for", maxSnapshotWait, meshLongPollWait)
	}

	// Not a duration: refused loudly, not held and not treated as zero.
	resp, err := http.Get(longPollServer(t, d).URL + "/v1/snapshot?since=" + url.QueryEscape(full.Snapshot.Generation) + "&wait=soon")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wait=soon answered %d, want 400", resp.StatusCode)
	}
}

// TestLongPollHeartbeatThroughGzip: while it holds, the daemon sends a byte a
// second, and it reaches the caller through the API's gzip encoding as it is
// sent (not buffered until the body) — that byte is what liveness and
// freshness rest on. The body still decodes after the heartbeats.
func TestLongPollHeartbeatThroughGzip(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	c := heldClient(longPollServer(t, d))
	full, _ := c.SnapshotWith(t.Context(), client.SnapshotOptions{})

	var mu sync.Mutex
	var beats []time.Time
	start := time.Now()
	ch := askHeld(t.Context(), c, full.Snapshot.Generation, 3400*time.Millisecond, func() {
		mu.Lock()
		beats = append(beats, time.Now())
		mu.Unlock()
	})
	time.Sleep(2500 * time.Millisecond)
	mu.Lock()
	early := len(beats)
	var first time.Duration
	if early > 0 {
		first = beats[0].Sub(start)
	}
	mu.Unlock()
	if early < 2 || first > 1500*time.Millisecond {
		t.Fatalf("%d heartbeats in the first 2.5 s of a hold (first after %v): want one a second, delivered as sent", early, first)
	}
	r := mustAnswer(t, ch, 3*time.Second, "the held request")
	if !r.res.Snapshot.Delta || r.res.Snapshot.Machine != "" && r.res.Snapshot.Generation == "" {
		t.Fatalf("the body after the heartbeats did not decode as the delta: %+v", r.res.Snapshot)
	}

	// On the wire it is gzip, and the heartbeat is JSON whitespace.
	req, _ := http.NewRequest(http.MethodGet, longPollServer(t, d).URL+"/v1/snapshot?since="+url.QueryEscape(full.Snapshot.Generation)+"&wait=1200ms", nil)
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(string(raw), "\n{") {
		t.Fatalf("an uncompressed held body should be newline heartbeats then the JSON object, got %q", raw)
	}
	var back api.MachineSnapshot
	if err := json.Unmarshal(raw, &back); err != nil || !back.Delta {
		t.Fatalf("heartbeats in front of the body broke a plain JSON reader: %v", err)
	}
}

// TestLongPollReleasedWhenTheCallerLeaves: a caller that disconnects frees the
// handler promptly — a held request must not outlive its connection.
func TestLongPollReleasedWhenTheCallerLeaves(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	c := heldClient(longPollServer(t, d))
	full, _ := c.SnapshotWith(t.Context(), client.SnapshotOptions{})

	ctx, cancel := context.WithCancel(t.Context())
	ch := askHeld(ctx, c, full.Snapshot.Generation, 30*time.Second, nil)
	waitUntilDaemon(t, 2*time.Second, func() bool { return d.snapWaiters.Load() == 1 })
	cancel()
	if r := <-ch; r.err == nil {
		t.Fatalf("a cancelled request returned an answer")
	}
	left := time.Now()
	waitersGone(t, d)
	if time.Since(left) > time.Second {
		t.Fatalf("the handler was released %v after the caller left", time.Since(left))
	}
}

// TestLongPollReleasedOnShutdown: when the daemon begins to stop, every held
// request is ANSWERED (the empty delta — the caller is not cut off mid-body)
// and the HTTP server can shut down at once instead of waiting out the hold.
func TestLongPollReleasedOnShutdown(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	d.closing = make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/snapshot", d.handleSnapshot)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: gzipJSON(mux)}
	go srv.Serve(ln) //nolint:errcheck
	c := client.NewRemoteHeld(ln.Addr().String(), "")
	full, err := c.SnapshotWith(t.Context(), client.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}

	chans := []<-chan heldResult{}
	for i := 0; i < 3; i++ {
		chans = append(chans, askHeld(t.Context(), client.NewRemoteHeld(ln.Addr().String(), ""), full.Snapshot.Generation, 30*time.Second, nil))
	}
	waitUntilDaemon(t, 2*time.Second, func() bool { return d.snapWaiters.Load() == 3 })

	stopping := time.Now()
	d.releaseHeldRequests()
	d.releaseHeldRequests() // idempotent
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("the HTTP server could not shut down with requests held: %v", err)
	}
	if took := time.Since(stopping); took > time.Second {
		t.Fatalf("shutdown took %v with three requests held", took)
	}
	for _, ch := range chans {
		r := mustAnswer(t, ch, time.Second, "a request held across shutdown")
		if !r.res.Snapshot.Delta || !emptyDelta(r.res.Snapshot) {
			t.Fatalf("a request held across shutdown must get the empty delta, got %+v", r.res.Snapshot)
		}
	}
	if d.snapWaiters.Load() != 0 {
		t.Fatalf("%d requests still counted as held after shutdown", d.snapWaiters.Load())
	}
}

// TestLongPollCursorLostWhileHeld covers both ways a cursor stops being good
// during a hold. (1) The owner's deletion log overflows: the held request is
// answered with the FULL snapshot. (2) The owner restarts (a new epoch): the
// held request ends with the old process, and the same cursor against the new
// one is answered in full at once — never held, never a delta.
func TestLongPollCursorLostWhileHeld(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"), richSnap("t2"))
	d.closing = make(chan struct{})
	srv := longPollServer(t, d)
	c := heldClient(srv)
	full, _ := c.SnapshotWith(t.Context(), client.SnapshotOptions{})
	cur := full.Snapshot.Generation

	ch := askHeld(t.Context(), c, cur, 30*time.Second, nil)
	waitUntilDaemon(t, 2*time.Second, func() bool { return d.snapWaiters.Load() == 1 })
	for i := 0; i <= maxTombstones; i++ { // the real overflow path
		id := fmt.Sprintf("churn-%d", i)
		pubThread(d, snap(id, false, api.Headless))
		dropThread(d, id)
	}
	d.maint.announce()
	r := mustAnswer(t, ch, 2*time.Second, "the held request after its cursor was pruned")
	if r.res.Snapshot.Delta || len(r.res.Snapshot.Threads) != 2 || r.res.Snapshot.Generation == "" || r.res.Snapshot.Generation == cur {
		t.Fatalf("a pruned cursor must be answered with the full snapshot and a fresh cursor, got delta=%v rows=%d gen=%q",
			r.res.Snapshot.Delta, len(r.res.Snapshot.Threads), r.res.Snapshot.Generation)
	}

	// The restart: hold again, stop this daemon, bring up another boot.
	cur = r.res.Snapshot.Generation
	ch = askHeld(t.Context(), c, cur, 30*time.Second, nil)
	waitUntilDaemon(t, 2*time.Second, func() bool { return d.snapWaiters.Load() == 1 })
	d.releaseHeldRequests()
	if r := mustAnswer(t, ch, time.Second, "the request held when the daemon stopped"); !emptyDelta(r.res.Snapshot) {
		t.Fatalf("stopping must answer the empty delta, got %+v", r.res.Snapshot)
	}
	reborn := seedMaintDaemon(t, richSnap("t1"), richSnap("t2"), richSnap("t3"))
	start := time.Now()
	r = mustAnswer(t, askHeld(t.Context(), heldClient(longPollServer(t, reborn)), cur, 30*time.Second, nil), 2*time.Second, "the old cursor against the new boot")
	if r.res.Snapshot.Delta || len(r.res.Snapshot.Threads) != 3 || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("another boot's cursor must get the full snapshot at once (took %v, delta=%v, rows=%d)", time.Since(start), r.res.Snapshot.Delta, len(r.res.Snapshot.Threads))
	}
	if reborn.snapWaiters.Load() != 0 {
		t.Fatalf("another boot's cursor was held")
	}
}

// TestLongPollWaiterBound: past maxSnapshotWaiters a request is answered at
// once, so held requests cannot pile up goroutines and connections.
func TestLongPollWaiterBound(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	c := heldClient(longPollServer(t, d))
	full, _ := c.SnapshotWith(t.Context(), client.SnapshotOptions{})

	d.snapWaiters.Store(maxSnapshotWaiters)
	r := mustAnswer(t, askHeld(t.Context(), c, full.Snapshot.Generation, 30*time.Second, nil), time.Second, "a request past the bound")
	if r.took > 300*time.Millisecond || !emptyDelta(r.res.Snapshot) {
		t.Fatalf("a request past the bound must get the empty delta at once (took %v)", r.took)
	}
	if got := d.snapWaiters.Load(); got != maxSnapshotWaiters {
		t.Fatalf("the refused request changed the count to %d", got)
	}
	d.snapWaiters.Store(0)
}

// ---- the syncing side -------------------------------------------------------

// flakyLink is a TCP forwarder that can become a black hole: connections stay
// open and new ones are accepted, but no byte gets through in either direction —
// what a peer that lost power, or the network to it, looks like.
type flakyLink struct {
	ln     net.Listener
	target string
	drop   atomic.Bool
	mu     sync.Mutex
	conns  []net.Conn
}

func newFlakyLink(t *testing.T, target string) *flakyLink {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &flakyLink{ln: ln, target: target}
	t.Cleanup(func() {
		ln.Close()
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, c := range l.conns {
			c.Close() // also releases the owner's handlers still holding across the link
		}
	})
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				continue
			}
			l.mu.Lock()
			l.conns = append(l.conns, in, out)
			l.mu.Unlock()
			pipe := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if n > 0 && !l.drop.Load() {
						if _, werr := dst.Write(buf[:n]); werr != nil {
							src.Close()
							return
						}
					}
					if err != nil {
						if l.drop.Load() {
							return // a black hole does not pass a close on either: dst stays open
						}
						dst.Close()
						return
					}
				}
			}
			go pipe(out, in)
			go pipe(in, out)
		}
	}()
	return l
}

// longPollFixture is one syncing daemon in front of an owner daemon's real
// snapshot handler, with every request recorded.
type longPollFixture struct {
	owner *Daemon
	d     *Daemon
	s     *meshSync
	p     peers.Peer
	link  *flakyLink

	mu      sync.Mutex
	queries []string    // /v1/snapshot requests, in arrival order
	arrived []time.Time // when each arrived
	health  atomic.Int64

	stopOnce sync.Once
	// oldServer makes the owner answer as a daemon that predates long-polling:
	// it never sees `wait` and never sends the capability header.
	oldServer atomic.Bool
}

func newLongPollFixture(t *testing.T, rows ...api.ThreadSnapshot) *longPollFixture {
	t.Helper()
	f := &longPollFixture{owner: seedMaintDaemon(t, rows...)}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.queries = append(f.queries, r.URL.RawQuery)
		f.arrived = append(f.arrived, time.Now())
		f.mu.Unlock()
		if f.oldServer.Load() {
			q := r.URL.Query()
			q.Del("wait")
			r.URL.RawQuery = q.Encode()
			f.owner.handleSnapshot(headerDropper{w}, r)
			return
		}
		f.owner.handleSnapshot(w, r)
	})
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		f.health.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	srv := httptest.NewServer(gzipJSON(mux))
	t.Cleanup(srv.Close)
	f.link = newFlakyLink(t, strings.TrimPrefix(srv.URL, "http://"))

	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "sesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	f.p = peers.Peer{Machine: "owner", SSH: "http-only.invalid", Home: "/nonexistent", Binary: "sesh",
		ApiAddr: f.link.ln.Addr().String(), ApiToken: "tok"}
	reg := peers.Registry{Peers: map[string]peers.Peer{"owner": f.p}}
	if err := reg.Save(filepath.Join(home, "peers.json")); err != nil {
		t.Fatal(err)
	}
	f.d = &Daemon{store: st, cfg: config.Config{Home: home, Machine: "self"}}
	f.d.view = newMeshView(st)
	f.s = newMeshSync(f.d)
	f.s.fetchTimeout = 2 * time.Second
	t.Cleanup(func() {
		f.stop()
		st.Close()
	})
	return f
}

// stop stops the syncer once (tests may stop it themselves; cleanup does too).
func (f *longPollFixture) stop() { f.stopOnce.Do(f.s.stopAndWait) }

// headerDropper hides the long-poll capability header, as a daemon that
// predates it would simply not send it.
type headerDropper struct{ http.ResponseWriter }

func (h headerDropper) WriteHeader(code int) {
	h.ResponseWriter.Header().Del(api.LongPollHeader)
	h.ResponseWriter.WriteHeader(code)
}

func (h headerDropper) Write(p []byte) (int, error) {
	h.ResponseWriter.Header().Del(api.LongPollHeader)
	return h.ResponseWriter.Write(p)
}

func (h headerDropper) Flush() {
	if fl, ok := h.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (f *longPollFixture) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

func (f *longPollFixture) waits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, q := range f.queries {
		if strings.Contains(q, "wait=") {
			n++
		}
	}
	return n
}

func (f *longPollFixture) meta(t *testing.T) (reachable bool, syncedAt int64) {
	t.Helper()
	for _, m := range f.d.view.metas() {
		if m.Machine == "owner" {
			return m.Reachable, m.SyncedAtUnix
		}
	}
	return false, 0
}

func (f *longPollFixture) row(id string) (api.ThreadSnapshot, bool) {
	ths, _ := f.d.view.threadsSorted("owner")
	for _, th := range ths {
		if th.ID == id {
			return th, true
		}
	}
	return api.ThreadSnapshot{}, false
}

// holding waits until the syncer has a request held at the owner.
func (f *longPollFixture) holding(t *testing.T) {
	t.Helper()
	waitUntilDaemon(t, 5*time.Second, func() bool { return f.owner.snapWaiters.Load() == 1 })
}

// TestMeshSyncLongPollsAQuietPeer: against a peer that long-polls, a quiet
// stretch costs a couple of requests instead of one per tick — and the peer's
// freshness still advances every second (the heartbeat), so nothing a view
// shows gets older than it did under polling.
func TestMeshSyncLongPollsAQuietPeer(t *testing.T) {
	f := newLongPollFixture(t, richSnap("t1"))
	f.s.tickInterval = 100 * time.Millisecond // polling would make ~35 requests below
	f.s.longPollWait = 2 * time.Second
	f.s.start()
	f.holding(t)

	var ages []int64
	for i := 0; i < 7; i++ {
		time.Sleep(500 * time.Millisecond)
		reachable, syncedAt := f.meta(t)
		if !reachable {
			t.Fatalf("a held, healthy peer was marked unreachable")
		}
		ages = append(ages, time.Now().Unix()-syncedAt)
	}
	for _, age := range ages {
		if age > 2 {
			t.Fatalf("freshness ages while holding = %v: the heartbeat must keep it within ~1 s", ages)
		}
	}
	// 1 full fetch + one held request per 2 s wait over ~3.6 s (+1 for timing).
	if n := f.requests(); n > 5 {
		t.Fatalf("%d requests in ~3.6 s to a quiet long-polling peer; polling made one per 100 ms tick", n)
	}
	f.mu.Lock()
	first, later := f.queries[0], append([]string(nil), f.queries[1:]...)
	f.mu.Unlock()
	if first != "" {
		t.Fatalf("the first request was %q: a peer is probed with a plain request before it is long-polled", first)
	}
	for _, q := range later {
		if !strings.Contains(q, "wait=2s") || !strings.Contains(q, "since=") || !strings.Contains(q, "partial=1") {
			t.Fatalf("a round after the first was %q, want a long-poll with a cursor", q)
		}
	}
	// The spare connection is kept warm beside the held one.
	if f.health.Load() == 0 {
		t.Fatalf("no warm-up request was sent while holding")
	}
}

// TestMeshSyncLongPollDeliversAChangeAtOnce: a change on a quiet peer reaches
// the cache when it happens, not at the next tick.
func TestMeshSyncLongPollDeliversAChangeAtOnce(t *testing.T) {
	f := newLongPollFixture(t, richSnap("t1"))
	f.s.start() // the production 1 s tick
	f.holding(t)
	time.Sleep(1200 * time.Millisecond) // well past the first round's pause

	for i, lagBudget := range []time.Duration{150 * time.Millisecond, 1300 * time.Millisecond} {
		s := richSnap("t1")
		s.Name = fmt.Sprintf("changed-%d", i)
		changed := time.Now()
		pubAnnounce(f.owner, s)
		waitUntilDaemon(t, 3*time.Second, func() bool { th, _ := f.row("t1"); return th.Name == s.Name })
		if lag := time.Since(changed); lag > lagBudget {
			t.Fatalf("change %d reached the cache after %v (budget %v)", i, lag, lagBudget)
		}
		// The second change lands inside the pause after the first answer: it
		// may wait for the pause, but never longer than one tick.
	}
}

// TestMeshSyncLongPollPacesABusyPeer: a peer that changes on every tick of its
// maintainer is still asked at most once per tickInterval — the request rate of
// polling, never more — and the cache keeps up.
func TestMeshSyncLongPollPacesABusyPeer(t *testing.T) {
	f := newLongPollFixture(t, richSnap("t1"))
	f.s.tickInterval = 400 * time.Millisecond
	f.s.start()
	f.holding(t)

	before := f.requests()
	started := time.Now()
	s := richSnap("t1")
	for time.Since(started) < 3*time.Second {
		s.LastActiveUnix++
		pubAnnounce(f.owner, s)
		time.Sleep(50 * time.Millisecond)
	}
	made := f.requests() - before
	// 3 s / 400 ms = 7.5 rounds allowed; ~60 changes were announced.
	if made > 9 {
		t.Fatalf("%d requests in 3 s to a peer changing every 50 ms: rounds must start at least one tick (400 ms) apart", made)
	}
	if made < 5 {
		t.Fatalf("only %d requests in 3 s: a busy peer should be followed at the tick rate", made)
	}
	f.mu.Lock()
	for i := before + 1; i < len(f.arrived); i++ {
		if gap := f.arrived[i].Sub(f.arrived[i-1]); gap < 300*time.Millisecond {
			f.mu.Unlock()
			t.Fatalf("two rounds started %v apart (tick 400 ms)", gap)
		}
	}
	f.mu.Unlock()
	waitUntilDaemon(t, 2*time.Second, func() bool { th, _ := f.row("t1"); return th.LastActiveUnix == s.LastActiveUnix })
}

// TestMeshSyncFallsBackAgainstAnOldServer (new client <-> old server): a peer
// that does not advertise long-polling is never sent `wait`, and is synced once
// per tick exactly as before — no tight loop, whatever it answers.
func TestMeshSyncFallsBackAgainstAnOldServer(t *testing.T) {
	f := newLongPollFixture(t, richSnap("t1"))
	f.oldServer.Store(true)
	f.s.tickInterval = 200 * time.Millisecond
	f.s.start()
	waitUntilDaemon(t, 2*time.Second, func() bool { _, ok := f.row("t1"); return ok })

	before := f.requests()
	time.Sleep(3 * time.Second)
	made := f.requests() - before
	if made < 11 || made > 17 {
		t.Fatalf("%d requests in 3 s at a 200 ms tick against an old server, want ~15 (one per tick)", made)
	}
	if n := f.waits(); n != 0 {
		t.Fatalf("%d requests carried wait= although the peer never advertised long-polling", n)
	}
	if f.owner.snapWaiters.Load() != 0 || f.health.Load() != 0 {
		t.Fatalf("an old server was held (%d) or warmed (%d)", f.owner.snapWaiters.Load(), f.health.Load())
	}
	// Changes still arrive, at the tick.
	s := richSnap("t1")
	s.Name = "seen by polling"
	pubAnnounce(f.owner, s)
	waitUntilDaemon(t, 2*time.Second, func() bool { th, _ := f.row("t1"); return th.Name == s.Name })

	// The peer is upgraded: its next answer advertises long-polling and the
	// syncer starts holding. Downgraded again: one immediate answer without
	// the header, and it is back on the tick — still no tight loop.
	f.oldServer.Store(false)
	f.holding(t)
	f.oldServer.Store(true)
	pubAnnounce(f.owner, richSnap("t2")) // answers the held request; the next one meets the old server
	waitUntilDaemon(t, 2*time.Second, func() bool { _, ok := f.row("t2"); return ok })
	time.Sleep(300 * time.Millisecond)
	before = f.requests()
	time.Sleep(2 * time.Second)
	if made := f.requests() - before; made < 7 || made > 12 {
		t.Fatalf("%d requests in 2 s after the peer was downgraded, want ~10 (one per tick)", made)
	}
}

// TestMeshSyncDetectsADeadPeerWhileHolding is the liveness bound. A held
// request is normal, so the peer's death cannot be read off a pending request;
// it is read off SILENCE: no byte for the idle timeout. Worst case from the
// peer's death: one heartbeat interval (its last byte may be that old) plus the
// idle timeout. In production that is 1 s + 8 s (meshFetchTimeout) — polling's
// own worst case of one tick plus the fetch timeout. Here the idle timeout is
// 2.5 s, so the bound is 3.5 s, against a 30 s wait.
func TestMeshSyncDetectsADeadPeerWhileHolding(t *testing.T) {
	f := newLongPollFixture(t, richSnap("t1"))
	f.s.fetchTimeout = 1500 * time.Millisecond
	f.s.heldIdleTimeout = 2500 * time.Millisecond
	f.s.longPollWait = 30 * time.Second
	f.s.start()
	f.holding(t)
	time.Sleep(1500 * time.Millisecond) // holding steadily, heartbeats flowing
	if reachable, _ := f.meta(t); !reachable {
		t.Fatalf("the peer was unreachable before it died")
	}

	f.link.drop.Store(true) // the peer vanishes: no reset, no close, just silence
	died := time.Now()
	waitUntilDaemon(t, 10*time.Second, func() bool { reachable, _ := f.meta(t); return !reachable })
	took := time.Since(died)
	bound := snapshotHeartbeat + f.s.heldIdleTimeout
	if took > bound+500*time.Millisecond {
		t.Fatalf("the dead peer was noticed after %v; the bound is heartbeat + idle timeout = %v", took, bound)
	}
	if took < f.s.heldIdleTimeout-snapshotHeartbeat-200*time.Millisecond {
		t.Fatalf("the peer was declared dead after only %v of silence (idle timeout %v)", took, f.s.heldIdleTimeout)
	}
	// Its rows are kept (offline browsing), and it is no longer long-polled:
	// the retries are plain requests under fetchTimeout.
	if _, ok := f.row("t1"); !ok {
		t.Fatalf("the unreachable peer's rows were dropped")
	}
	time.Sleep(2 * time.Second)
	waitsAtDeath := f.waits()

	// It comes back: the next plain round reaches it and the hold resumes.
	f.link.drop.Store(false)
	back := time.Now()
	waitUntilDaemon(t, 8*time.Second, func() bool { reachable, _ := f.meta(t); return reachable })
	if took := time.Since(back); took > f.s.fetchTimeout+2*time.Second {
		t.Fatalf("the returned peer was noticed after %v", took)
	}
	waitUntilDaemon(t, 5*time.Second, func() bool { return f.waits() > waitsAtDeath })
}

// TestMeshSyncLongPollFollowsDemand: no demand => no held request (the idle
// cadence, one plain round per idle interval, is untouched); demand arriving
// kicks a plain round at once and then holds; demand gone => the hold in
// flight is the last one.
func TestMeshSyncLongPollFollowsDemand(t *testing.T) {
	f := newLongPollFixture(t, richSnap("t1"))
	f.s.tickInterval = 50 * time.Millisecond
	f.s.idleInterval = time.Hour
	f.s.longPollWait = 600 * time.Millisecond
	f.s.start()
	waitUntilDaemon(t, 2*time.Second, func() bool { _, ok := f.row("t1"); return ok })
	time.Sleep(700 * time.Millisecond)
	if n, w := f.requests(), f.waits(); n != 1 || w != 0 || f.owner.snapWaiters.Load() != 0 {
		t.Fatalf("idle: %d requests, %d long-polls, %d held — want only the boot round", n, w, f.owner.snapWaiters.Load())
	}

	// A change while idle is NOT seen (nobody is looking)...
	s := richSnap("t1")
	s.Name = "changed while idle"
	pubAnnounce(f.owner, s)
	time.Sleep(300 * time.Millisecond)
	if th, _ := f.row("t1"); th.Name == s.Name {
		t.Fatalf("an idle sync fetched a change without demand")
	}
	// ...until demand arrives: the kick fetches it within a round trip.
	asked := time.Now()
	f.d.noteMeshDemand()
	f.s.kick()
	waitUntilDaemon(t, 2*time.Second, func() bool { th, _ := f.row("t1"); return th.Name == s.Name })
	if lag := time.Since(asked); lag > 300*time.Millisecond {
		t.Fatalf("new demand got fresh data after %v, want about one round trip", lag)
	}
	f.holding(t)

	// Demand lapses: the request in flight runs out its wait and is not renewed.
	f.d.meshDemand.Store(0)
	waitUntilDaemon(t, 3*time.Second, func() bool { return f.owner.snapWaiters.Load() == 0 })
	n := f.requests()
	time.Sleep(900 * time.Millisecond)
	if f.requests() != n || f.owner.snapWaiters.Load() != 0 {
		t.Fatalf("the sync kept long-polling without demand (%d more requests)", f.requests()-n)
	}
}

// TestMeshSyncNudgeCutsThePause: a nudge (a routed write to the peer just
// succeeded) makes a loop that is pausing between two rounds go round now.
func TestMeshSyncNudgeCutsThePause(t *testing.T) {
	f := newLongPollFixture(t, richSnap("t1"))
	f.s.tickInterval = 3 * time.Second // a long pause to cut
	f.s.start()
	waitUntilDaemon(t, 2*time.Second, func() bool { _, ok := f.row("t1"); return ok })
	// The loop is now pausing ~3 s before its first long-poll.
	time.Sleep(200 * time.Millisecond)
	if f.requests() != 1 {
		t.Fatalf("%d requests: the loop did not pause after its first round", f.requests())
	}
	s := richSnap("t1")
	s.Name = "written through a route"
	pubAnnounce(f.owner, s)
	nudged := time.Now()
	if err := f.s.nudgePeer("owner"); err != nil {
		t.Fatal(err)
	}
	waitUntilDaemon(t, 2*time.Second, func() bool { th, _ := f.row("t1"); return th.Name == s.Name })
	if lag := time.Since(nudged); lag > 300*time.Millisecond {
		t.Fatalf("a nudge during the pause took %v to show", lag)
	}
}

// TestMeshSyncStopsPromptlyWhileHolding: stopping the sync aborts a held
// request at once and does not blame the peer for it.
func TestMeshSyncStopsPromptlyWhileHolding(t *testing.T) {
	f := newLongPollFixture(t, richSnap("t1"))
	f.s.start()
	f.holding(t)
	stopping := time.Now()
	f.stop()
	if took := time.Since(stopping); took > time.Second {
		t.Fatalf("stopping took %v with a request held", took)
	}
	if reachable, _ := f.meta(t); !reachable {
		t.Fatalf("a request aborted by our own shutdown marked the peer unreachable")
	}
	waitersGone(t, f.owner)
}

// TestSnapshotSilentIsItsOwnError: the idle watchdog's failure is identifiable.
func TestSnapshotSilentIsItsOwnError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go io.Copy(io.Discard, c) //nolint:errcheck — swallow the request, never answer
		}
	}()
	c := client.NewRemoteHeld(ln.Addr().String(), "")
	start := time.Now()
	_, err = c.SnapshotWith(t.Context(), client.SnapshotOptions{Since: "x:1", Wait: 30 * time.Second, IdleTimeout: 400 * time.Millisecond})
	if !errors.Is(err, client.ErrSnapshotSilent) {
		t.Fatalf("err = %v, want ErrSnapshotSilent", err)
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("a silent daemon was given up after %v with a 400 ms idle timeout", took)
	}
}
