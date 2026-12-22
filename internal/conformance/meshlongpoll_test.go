package conformance

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukastk/sesh/internal/api"
	"github.com/lukastk/sesh/internal/client"
	"github.com/lukastk/sesh/internal/matrix"
)

func init() {
	matrix.RegisterTest("mesh.long-poll.http", matrix.AgentAgnostic, matrix.Remote, testMeshLongPoll)
}

// heldExchange is one proxied GET /v1/snapshot: when it was asked, when its
// answer was complete, and what the answer was.
type heldExchange struct {
	query    string
	asked    time.Time
	answered time.Time
	body     api.MachineSnapshot
}

// longPollTap forwards to the owner daemon's REAL TCP API, streaming, and
// records every snapshot exchange with its timing. asOldServer makes the owner
// look like a daemon that predates long-polling: `wait` never reaches it and
// its capability header never comes back.
func longPollTap(t *testing.T, target string, mu *sync.Mutex, log *[]heldExchange, asOldServer bool) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked := time.Now()
		u := *r.URL
		if asOldServer {
			q := u.Query()
			q.Del("wait")
			u.RawQuery = q.Encode()
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, target+u.RequestURI(), r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header = r.Header.Clone()
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		if asOldServer {
			resp.Header.Del(api.LongPollHeader)
		}
		body := relayStreaming(w, resp)
		if r.URL.Path != "/v1/snapshot" || resp.StatusCode != http.StatusOK {
			return
		}
		plain := body
		if resp.Header.Get("Content-Encoding") == "gzip" {
			if zr, err := gzip.NewReader(bytes.NewReader(body)); err == nil {
				plain, _ = io.ReadAll(zr)
			}
		}
		ex := heldExchange{query: r.URL.RawQuery, asked: asked, answered: time.Now()}
		if err := json.Unmarshal(plain, &ex.body); err != nil {
			return // a request cut short (the syncer stopped, the owner went away)
		}
		mu.Lock()
		*log = append(*log, ex)
		mu.Unlock()
	})
}

// testMeshLongPoll proves long-polling (schema 79) between real daemons, at the
// wire. One owner is synced by two others: one through a plain tap, one through
// a tap that makes the owner look like a daemon without long-polling (new
// client <-> old server).
//
// Asserted: against a quiet owner the long-polling consumer makes a fraction of
// the requests the polling one makes, while its copy's freshness still advances
// every second; a change reaches it as the answer to a request that was ALREADY
// waiting; the fallback consumer is never sent `wait` and keeps the one request
// per second it always made; a request without `wait` is answered at once (old
// client <-> new server); and stopping the owner with a request held is prompt
// and is noticed at once.
func testMeshLongPoll(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	addr := freePort(t)
	token := fmt.Sprintf("longpoll-token-%d", time.Now().UnixNano())
	owner := newSandbox(t, matrix.Local, withAPI(addr, token))
	owner.startDaemon(t)
	bin := seshBin(t)

	type consumer struct {
		sb   *Sandbox
		c    *client.Client
		mu   sync.Mutex
		wire []heldExchange
	}
	newConsumer := func(asOldServer bool) *consumer {
		cn := &consumer{sb: newSandbox(t, matrix.Local)}
		cn.sb.startDaemon(t)
		tap := httptest.NewServer(longPollTap(t, "http://"+addr, &cn.mu, &cn.wire, asOldServer))
		t.Cleanup(tap.Close)
		add := []string{"peer", "add", "--machine", owner.Machine, "--ssh", "http-only.invalid", "--home", owner.Home,
			"--binary", bin, "--tmux-socket", owner.TmuxSocket,
			"--api-addr", strings.TrimPrefix(tap.URL, "http://"), "--api-token", token}
		if _, stderr, err := cn.sb.Runner.Run(t, add...); err != nil {
			t.Fatalf("peer add: %v\n%s", err, stderr)
		}
		cn.c = client.New(cn.sb.Home + "/daemon.sock")
		return cn
	}
	held := newConsumer(false)
	polled := newConsumer(true)
	exchanges := func(cn *consumer) []heldExchange {
		cn.mu.Lock()
		defer cn.mu.Unlock()
		return append([]heldExchange(nil), cn.wire...)
	}

	out, stderr, err := owner.daemonRunner.Run(t, "thread", "new", "--virtual", "--name", "watched", "--json")
	if err != nil {
		t.Fatalf("seed thread: %v\n%s", err, stderr)
	}
	var seeded struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &seeded); err != nil || seeded.ID == "" {
		t.Fatalf("thread new --json: %v\n%s", err, out)
	}
	nameAt := func(cn *consumer) (string, api.MachineView, bool) {
		mv, ok := peerView(t, cn.c, owner.Machine) // also the demand that keeps the sync at full pace
		if !ok {
			return "", mv, false
		}
		for _, th := range mv.Threads {
			if th.ID == seeded.ID {
				return th.Name, mv, true
			}
		}
		return "", mv, true
	}
	for _, cn := range []*consumer{held, polled} {
		cn := cn
		if !waitUntil(20*time.Second, func() bool { name, mv, ok := nameAt(cn); return ok && mv.Reachable && name == "watched" }) {
			t.Fatalf("a consumer never replicated the owner's thread")
		}
	}
	// Let the long-polling consumer settle into a held request.
	if !waitUntil(10*time.Second, func() bool {
		nameAt(held)
		for _, ex := range exchanges(held) {
			if strings.Contains(ex.query, "wait=") {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("the consumer never long-polled a peer that advertises it; its requests: %+v", exchanges(held))
	}

	// QUIET: 6 s in which the owner changes nothing. Freshness is sampled
	// throughout (and the sampling is the demand).
	heldBefore, polledBefore := len(exchanges(held)), len(exchanges(polled))
	quietStart := time.Now()
	var worstAge int64
	for time.Since(quietStart) < 6*time.Second {
		for _, cn := range []*consumer{held, polled} {
			_, mv, ok := nameAt(cn)
			if !ok || !mv.Reachable {
				t.Fatalf("a consumer lost the owner during a quiet stretch")
			}
			if cn == held {
				if age := time.Now().Unix() - mv.SyncedAtUnix; age > worstAge {
					worstAge = age
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	heldMade, polledMade := len(exchanges(held))-heldBefore, len(exchanges(polled))-polledBefore
	if polledMade < 4 {
		t.Fatalf("the polling consumer completed %d exchanges in 6 s, want about one per second", polledMade)
	}
	if heldMade > 1 || heldMade*3 > polledMade {
		t.Fatalf("the long-polling consumer completed %d exchanges in 6 quiet seconds (polling: %d): a quiet peer should cost about one per 25 s wait", heldMade, polledMade)
	}
	if worstAge > 2 {
		t.Fatalf("the long-polled copy's freshness fell %d s behind while quiet: the heartbeat must keep it current", worstAge)
	}
	for _, ex := range exchanges(polled) {
		if strings.Contains(ex.query, "wait=") {
			t.Fatalf("new client <-> old server: a request carried %q although the peer never advertised long-polling", ex.query)
		}
	}

	// A CHANGE: it must arrive as the answer to a request that was already
	// waiting at the owner when the change was made.
	nameAt(held)
	time.Sleep(1200 * time.Millisecond) // past any pause; a request is being held
	changedAt := time.Now()
	if _, stderr, err := owner.daemonRunner.Run(t, "thread", "rename", "--id", seeded.ID, "--name", "renamed"); err != nil {
		t.Fatalf("rename on owner: %v\n%s", err, stderr)
	}
	for _, cn := range []*consumer{held, polled} {
		cn := cn
		if !waitUntil(10*time.Second, func() bool { name, _, _ := nameAt(cn); return name == "renamed" }) {
			t.Fatalf("the rename never reached a consumer")
		}
	}
	pushed := false
	for _, ex := range exchanges(held) {
		carries := false
		for _, p := range ex.body.Patches {
			if _, ok := p.Set["name"]; ok && p.ID == seeded.ID {
				carries = true
			}
		}
		if carries {
			if !strings.Contains(ex.query, "wait=") || !ex.asked.Before(changedAt) {
				t.Fatalf("the rename arrived on a request asked %v after the change (query %q): it should answer a request that was already held",
					ex.asked.Sub(changedAt), ex.query)
			}
			if lag := ex.answered.Sub(changedAt); lag > 2*time.Second {
				t.Fatalf("the held request was answered %v after the rename", lag)
			}
			pushed = true
		}
	}
	if !pushed {
		t.Fatalf("no exchange carried the rename as a patch: %+v", exchanges(held))
	}

	// OLD CLIENT <-> NEW SERVER: without `wait` the owner answers at once.
	direct := client.NewRemoteHeld(addr, token)
	full, err := direct.SnapshotWith(t.Context(), client.SnapshotOptions{})
	if err != nil || !full.LongPoll {
		t.Fatalf("direct full snapshot: err=%v longPoll=%v", err, full.LongPoll)
	}
	start := time.Now()
	plain, err := direct.SnapshotWith(t.Context(), client.SnapshotOptions{Since: full.Snapshot.Generation})
	if err != nil || !plain.Snapshot.Delta || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("a request without wait must be answered at once: err=%v took=%v", err, time.Since(start))
	}
	start = time.Now()
	waited, err := direct.SnapshotWith(t.Context(), client.SnapshotOptions{Since: plain.Snapshot.Generation, Wait: 1500 * time.Millisecond})
	if err != nil || !waited.Snapshot.Delta || time.Since(start) < 1400*time.Millisecond {
		t.Fatalf("a request with wait=1.5s on a quiet owner must be held for it: err=%v took=%v", err, time.Since(start))
	}

	// STOP the owner while a request is held: the stop is prompt, and the
	// consumer shows the owner offline at once, its rows kept.
	nameAt(held)
	time.Sleep(1200 * time.Millisecond)
	stopping := time.Now()
	if _, stderr, err := owner.daemonRunner.Run(t, "daemon", "stop"); err != nil {
		t.Fatalf("owner daemon stop: %v\n%s", err, stderr)
	}
	if took := time.Since(stopping); took > 5*time.Second {
		t.Fatalf("stopping the owner took %v with a request held", took)
	}
	if !waitUntil(5*time.Second, func() bool { _, mv, ok := nameAt(held); return ok && !mv.Reachable }) {
		t.Fatalf("the consumer did not notice the owner stopping")
	}
	if name, _, _ := nameAt(held); name != "renamed" {
		t.Fatalf("the offline owner's rows were not kept (name %q)", name)
	}
}
