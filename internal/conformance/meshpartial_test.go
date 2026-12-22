package conformance

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukastk/sesh/internal/api"
	"github.com/lukastk/sesh/internal/client"
	"github.com/lukastk/sesh/internal/matrix"
)

func init() {
	matrix.RegisterTest("mesh.partial-delta.http", matrix.AgentAgnostic, matrix.Remote, testMeshPartialDelta)
}

// snapshotExchange is one proxied GET /v1/snapshot as it crossed the wire.
type snapshotExchange struct {
	query     string
	respBytes int // body bytes as transferred (gzip-encoded when the daemon compressed)
	body      api.MachineSnapshot
}

// recordingProxy forwards to the peer daemon's REAL TCP API and records each
// snapshot response, decoded. Like countingProxy it is a tap, not a mock.
// stripPartial removes the `partial` parameter on the way through, which turns
// the real daemon behind it into one that predates partial rows (such a daemon
// never looks at the parameter).
func recordingProxy(t *testing.T, target string, mu *sync.Mutex, log *[]snapshotExchange, stripPartial bool) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := *r.URL
		if stripPartial {
			q := u.Query()
			q.Del("partial")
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
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if r.URL.Path == "/v1/snapshot" && resp.StatusCode == http.StatusOK {
			plain := body
			if resp.Header.Get("Content-Encoding") == "gzip" {
				zr, err := gzip.NewReader(bytes.NewReader(body))
				if err == nil {
					plain, err = io.ReadAll(zr)
				}
				if err != nil {
					t.Errorf("recording proxy: undecodable gzip body: %v", err)
				}
			}
			ex := snapshotExchange{query: r.URL.RawQuery, respBytes: len(body)}
			if err := json.Unmarshal(plain, &ex.body); err != nil {
				t.Errorf("recording proxy: undecodable snapshot: %v", err)
			}
			mu.Lock()
			*log = append(*log, ex)
			mu.Unlock()
		}
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		w.Write(body) //nolint:errcheck
	})
}

// testMeshPartialDelta proves partial deltas (schema 78) at the WIRE between
// real daemons. One owner daemon is synced by two others: one through a plain
// tap, one through a tap that hides `partial` from the owner (the owner then
// answers as a daemon that predates partial rows — new client, old server).
// A third consumer plays the old client: it asks the owner with `since` alone.
//
// Asserted: a field change on a thread the peer holds crosses as a PATCH with
// just the changed fields (not a row); a change back to a zero value crosses
// as an explicit unset and lands; a new thread crosses whole; a removal lands;
// and after all of it every consumer's replicated set is identical to the
// owner's full snapshot.
func testMeshPartialDelta(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	addr := freePort(t)
	token := fmt.Sprintf("partial-token-%d", time.Now().UnixNano())
	owner := newSandbox(t, matrix.Local, withAPI(addr, token))
	owner.startDaemon(t)
	bin := seshBin(t)

	type consumer struct {
		sb   *Sandbox
		c    *client.Client
		mu   sync.Mutex
		wire []snapshotExchange
	}
	newConsumer := func(stripPartial bool) *consumer {
		cn := &consumer{sb: newSandbox(t, matrix.Local)}
		cn.sb.startDaemon(t)
		proxy := httptest.NewServer(recordingProxy(t, "http://"+addr, &cn.mu, &cn.wire, stripPartial))
		t.Cleanup(proxy.Close)
		// Broken ssh dest: every sync byte must cross the recorded http path.
		add := []string{"peer", "add", "--machine", owner.Machine, "--ssh", "http-only.invalid", "--home", owner.Home,
			"--binary", bin, "--tmux-socket", owner.TmuxSocket,
			"--api-addr", strings.TrimPrefix(proxy.URL, "http://"), "--api-token", token}
		if _, stderr, err := cn.sb.Runner.Run(t, add...); err != nil {
			t.Fatalf("peer add: %v\n%s", err, stderr)
		}
		cn.c = client.New(cn.sb.Home + "/daemon.sock")
		return cn
	}
	patched := newConsumer(false)
	oldServer := newConsumer(true)
	consumers := map[string]*consumer{"patches": patched, "new client <-> old server": oldServer}

	const bulk = 6
	for i := 0; i < bulk; i++ {
		if _, stderr, err := owner.daemonRunner.Run(t, "thread", "new", "--virtual", "--name", fmt.Sprintf("row-%02d", i)); err != nil {
			t.Fatalf("seed virtual thread %d: %v\n%s", i, err, stderr)
		}
	}
	direct := client.NewRemote(addr, token)
	ownerRows := func() []api.ThreadSnapshot {
		snap, _, _, err := direct.SnapshotConditional(t.Context(), "", "")
		if err != nil {
			t.Fatalf("owner full snapshot: %v", err)
		}
		sort.Slice(snap.Threads, func(i, j int) bool { return snap.Threads[i].ID < snap.Threads[j].ID })
		return snap.Threads
	}
	// The old client: the request a pre-78 daemon sends, tracked across the test.
	oldCursor := ""
	oldRows := map[string]api.ThreadSnapshot{}
	oldClientSync := func() {
		snap, _, _, err := direct.SnapshotConditional(t.Context(), "", oldCursor)
		if err != nil {
			t.Fatalf("old-client fetch: %v", err)
		}
		if len(snap.Patches) != 0 {
			t.Fatalf("old client <-> new server: a request without partial=1 was answered with %d patches", len(snap.Patches))
		}
		if !snap.Delta {
			oldRows = map[string]api.ThreadSnapshot{}
		}
		for _, id := range snap.Removed {
			delete(oldRows, id)
		}
		for _, th := range snap.Threads {
			oldRows[th.ID] = th
		}
		oldCursor = snap.Generation
	}

	// converged: every consumer's replicated set equals the owner's, row for row.
	asJSON := func(rows []api.ThreadSnapshot) string {
		b, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	converged := func(want func(rows []api.ThreadSnapshot) bool) {
		t.Helper()
		var lastWhy string
		if !waitUntil(20*time.Second, func() bool {
			rows := ownerRows()
			if !want(rows) {
				lastWhy = "the owner has not published the change yet"
				return false
			}
			for name, cn := range consumers {
				mv, ok := peerView(t, cn.c, owner.Machine) // also the demand that keeps the sync at full pace
				if !ok || !mv.Reachable {
					lastWhy = name + ": owner not in the mesh view"
					return false
				}
				if got := asJSON(mv.Threads); got != asJSON(rows) {
					lastWhy = fmt.Sprintf("%s: replicated set differs from the owner's\n got %s\nwant %s", name, got, asJSON(rows))
					return false
				}
			}
			return true
		}) {
			t.Fatalf("never converged: %s", lastWhy)
		}
		oldClientSync()
		var held []api.ThreadSnapshot
		for _, th := range oldRows {
			held = append(held, th)
		}
		sort.Slice(held, func(i, j int) bool { return held[i].ID < held[j].ID })
		if rows := ownerRows(); asJSON(held) != asJSON(rows) {
			t.Fatalf("old client <-> new server: replicated set differs from the owner's\n got %s\nwant %s", asJSON(held), asJSON(rows))
		}
	}
	find := func(rows []api.ThreadSnapshot, id string) (api.ThreadSnapshot, bool) {
		for _, th := range rows {
			if th.ID == id {
				return th, true
			}
		}
		return api.ThreadSnapshot{}, false
	}
	mark := func(cn *consumer) int {
		cn.mu.Lock()
		defer cn.mu.Unlock()
		return len(cn.wire)
	}
	since := func(cn *consumer, from int) []snapshotExchange {
		cn.mu.Lock()
		defer cn.mu.Unlock()
		return append([]snapshotExchange(nil), cn.wire[from:]...)
	}

	converged(func(rows []api.ThreadSnapshot) bool { return len(rows) == bulk })
	target := ownerRows()[0]
	rowBytes := len(asJSON([]api.ThreadSnapshot{target}))

	// 1. A FIELD CHANGE on a held thread crosses as a patch, not a row.
	m1, m1old := mark(patched), mark(oldServer)
	if _, stderr, err := owner.daemonRunner.Run(t, "thread", "rename", "--id", target.ID, "--name", "renamed"); err != nil {
		t.Fatalf("rename on owner: %v\n%s", err, stderr)
	}
	converged(func(rows []api.ThreadSnapshot) bool { th, _ := find(rows, target.ID); return th.Name == "renamed" })
	var namePatch *api.ThreadPatch
	for _, ex := range since(patched, m1) {
		if !strings.Contains(ex.query, "partial=1") {
			t.Fatalf("the syncer asked %q: a cursor round must request partial rows", ex.query)
		}
		if !ex.body.Delta {
			t.Fatalf("a full snapshot crossed the wire during a rename (query %q)", ex.query)
		}
		for _, th := range ex.body.Threads {
			if th.ID == target.ID {
				t.Fatalf("the renamed thread crossed as a WHOLE row; the peer already held it")
			}
		}
		for i, p := range ex.body.Patches {
			if p.ID == target.ID {
				if _, ok := p.Set["name"]; ok {
					namePatch = &ex.body.Patches[i]
				}
			}
		}
	}
	if namePatch == nil {
		t.Fatalf("no patch carrying the new name crossed the wire: %+v", since(patched, m1))
	}
	if string(namePatch.Set["name"]) != `"renamed"` || len(namePatch.Set) > 3 {
		t.Fatalf("the rename patch = %+v, want the name (and at most a couple of fields that moved with it)", namePatch)
	}
	if pb, _ := json.Marshal(namePatch); len(pb)*3 > rowBytes {
		t.Fatalf("the rename patch is %d B against a %d B row", len(pb), rowBytes)
	}
	// The owner that never saw `partial` answered with the whole row instead.
	sawWhole := false
	for _, ex := range since(oldServer, m1old) {
		if len(ex.body.Patches) != 0 {
			t.Fatalf("new client <-> old server: patches crossed although the owner never saw partial=1")
		}
		if _, ok := find(ex.body.Threads, target.ID); ok {
			sawWhole = true
		}
	}
	if !sawWhole {
		t.Fatalf("new client <-> old server: the renamed row never crossed as a whole row")
	}

	// 2. A change TO a zero value: flag the thread, then clear the flag. The
	// cleared field leaves the row (omitempty), so it must cross as an unset.
	if _, stderr, err := owner.daemonRunner.Run(t, "thread", "flag", "--on", "--id", target.ID); err != nil {
		t.Fatalf("flag on owner: %v\n%s", err, stderr)
	}
	converged(func(rows []api.ThreadSnapshot) bool { th, _ := find(rows, target.ID); return th.Flagged })
	m2 := mark(patched)
	if _, stderr, err := owner.daemonRunner.Run(t, "thread", "flag", "--off", "--id", target.ID); err != nil {
		t.Fatalf("unflag on owner: %v\n%s", err, stderr)
	}
	converged(func(rows []api.ThreadSnapshot) bool { th, ok := find(rows, target.ID); return ok && !th.Flagged })
	unset := false
	for _, ex := range since(patched, m2) {
		for _, p := range ex.body.Patches {
			for _, k := range p.Unset {
				if p.ID == target.ID && k == "flagged" {
					unset = true
				}
			}
		}
	}
	if !unset {
		t.Fatalf("clearing the flag never crossed as an unset of `flagged`: %+v", since(patched, m2))
	}

	// 3. A NEW thread crosses whole; 4. a REMOVAL lands.
	m3 := mark(patched)
	out, stderr, err := owner.daemonRunner.Run(t, "thread", "new", "--virtual", "--name", "late", "--json")
	if err != nil {
		t.Fatalf("new thread on owner: %v\n%s", err, stderr)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.ID == "" {
		t.Fatalf("thread new --json: %v\n%s", err, out)
	}
	converged(func(rows []api.ThreadSnapshot) bool { _, ok := find(rows, created.ID); return ok })
	whole := false
	for _, ex := range since(patched, m3) {
		if th, ok := find(ex.body.Threads, created.ID); ok && th.Name == "late" && th.Machine == owner.Machine {
			whole = true
		}
		for _, p := range ex.body.Patches {
			if p.ID == created.ID && !whole {
				t.Fatalf("a patch for the new thread crossed before its whole row")
			}
		}
	}
	if !whole {
		t.Fatalf("the new thread never crossed as a whole row")
	}
	if _, stderr, err := owner.daemonRunner.Run(t, "thread", "delete", "--id", created.ID); err != nil {
		t.Fatalf("delete on owner: %v\n%s", err, stderr)
	}
	converged(func(rows []api.ThreadSnapshot) bool { _, ok := find(rows, created.ID); return !ok && len(rows) == bulk })

	// Nothing above may have cost a full refetch: after its first full
	// snapshot, every exchange of the patched consumer is a delta.
	for i, ex := range since(patched, 0) {
		if i > 0 && !ex.body.Delta {
			t.Fatalf("exchange %d of the patched consumer was a full snapshot (query %q): a patch was refused", i, ex.query)
		}
	}
}
