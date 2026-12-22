package daemon

// Tests for partial deltas (schema 78, lukastk/sesh#30): a delta sends, for a
// thread the peer already holds, only the fields that changed since the peer's
// cursor. Both ends are the real ones — handleSnapshot behind an HTTP server,
// client.SnapshotWith, meshSync.syncPeer, the mesh view on a real store.

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukastk/sesh/internal/api"
	"github.com/lukastk/sesh/internal/client"
	"github.com/lukastk/sesh/internal/config"
	"github.com/lukastk/sesh/internal/peers"
	"github.com/lukastk/sesh/internal/store"
)

// richSnap is a row with enough fields set that a patch has something to leave out.
func richSnap(id string) api.ThreadSnapshot {
	return api.ThreadSnapshot{
		Thread: api.Thread{ID: id, Machine: "m", SessionName: "s-" + id, Cwd: "/home/u/proj", AgentKind: "claude",
			Name: "thread " + id, Tags: []string{"a", "b"}, CreatedAtUnix: 1766000000, Notify: true},
		Head: api.Headful, Busy: api.BusyIdle, Attachment: api.Detached, AgentRunning: true,
		LastActiveUnix: 1766000100, CwdRel: "~/proj", StateAuthority: api.AuthorityReported,
	}
}

func partialClient(t *testing.T, d *Daemon) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(d.handleSnapshot))
	t.Cleanup(srv.Close)
	return client.NewRemote(strings.TrimPrefix(srv.URL, "http://"), "")
}

func fetchPartial(t *testing.T, c *client.Client, since string) api.MachineSnapshot {
	t.Helper()
	res, err := c.SnapshotWith(t.Context(), client.SnapshotOptions{Since: since, Partial: true})
	if err != nil || res.NotModified {
		t.Fatalf("partial fetch since %q: err=%v notMod=%v", since, err, res.NotModified)
	}
	return res.Snapshot
}

func setKeys(p api.ThreadPatch) []string {
	keys := make([]string, 0, len(p.Set))
	for k := range p.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// onePatch asserts the delta is exactly one patch (no whole rows, no removals).
func onePatch(t *testing.T, snap api.MachineSnapshot, id string) api.ThreadPatch {
	t.Helper()
	if !snap.Delta || len(snap.Threads) != 0 || len(snap.Removed) != 0 || len(snap.Patches) != 1 || snap.Patches[0].ID != id {
		t.Fatalf("want a delta holding one patch for %q, got delta=%v threads=%d removed=%v patches=%+v",
			id, snap.Delta, len(snap.Threads), snap.Removed, snap.Patches)
	}
	return snap.Patches[0]
}

// TestPartialDeltaSendsOnlyChangedFields: one field moved => the patch carries
// that field and nothing else, and is a fraction of the row's size.
func TestPartialDeltaSendsOnlyChangedFields(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"), richSnap("t2"))
	c := partialClient(t, d)
	full := fetchPartial(t, c, "")
	if full.Delta || len(full.Threads) != 2 || len(full.Patches) != 0 {
		t.Fatalf("a cursor-less fetch must be the full snapshot, got delta=%v threads=%d patches=%d", full.Delta, len(full.Threads), len(full.Patches))
	}

	next := richSnap("t1")
	next.LastActiveUnix = 1766000101
	pubThread(d, next)
	p := onePatch(t, fetchPartial(t, c, full.Generation), "t1")
	if got := setKeys(p); !reflect.DeepEqual(got, []string{"last_active_unix"}) || len(p.Unset) != 0 {
		t.Fatalf("patch = set %v unset %v, want only last_active_unix", got, p.Unset)
	}
	if string(p.Set["last_active_unix"]) != "1766000101" {
		t.Fatalf("patch value = %s, want the row's own encoding of the new value", p.Set["last_active_unix"])
	}
	patchBytes, _ := json.Marshal(p)
	rowBytes, _ := json.Marshal(next)
	if len(patchBytes)*4 > len(rowBytes) {
		t.Fatalf("a one-field patch is %d B against a %d B row: not the saving this exists for", len(patchBytes), len(rowBytes))
	}
}

// TestPartialDeltaDiffsAgainstTheCursor: a peer that skipped several publishes
// gets every field that moved since ITS cursor — not just the last publish's.
func TestPartialDeltaDiffsAgainstTheCursor(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	c := partialClient(t, d)
	c0 := fetchPartial(t, c, "").Generation

	s := richSnap("t1")
	s.Busy = api.BusyBusy
	pubThread(d, s)
	c1 := fetchPartial(t, c, c0).Generation
	s.Name = "renamed"
	pubThread(d, s)
	c2 := fetchPartial(t, c, c1).Generation
	s.LastActiveUnix++
	pubThread(d, s)

	for _, tc := range []struct {
		cursor string
		want   []string
	}{
		{c0, []string{"busy", "last_active_unix", "name"}},
		{c1, []string{"last_active_unix", "name"}},
		{c2, []string{"last_active_unix"}},
	} {
		p := onePatch(t, fetchPartial(t, c, tc.cursor), "t1")
		if got := setKeys(p); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("since %s: patch sets %v, want %v", tc.cursor, got, tc.want)
		}
	}

	// A field that moved and moved back is still sent: the cursor's holder may
	// have a value from in between, and re-sending the current one is correct.
	base := fetchPartial(t, c, c0).Generation
	s.Name = "x"
	pubThread(d, s)
	s.Name = "renamed"
	pubThread(d, s)
	if got := setKeys(onePatch(t, fetchPartial(t, c, base), "t1")); !reflect.DeepEqual(got, []string{"name"}) {
		t.Errorf("there-and-back change: patch sets %v, want [name]", got)
	}
	// Up to date => an empty delta, no patches.
	if e := fetchPartial(t, c, fetchPartial(t, c, base).Generation); !e.Delta || len(e.Patches)+len(e.Threads)+len(e.Removed) != 0 {
		t.Errorf("no change since the cursor must be an empty delta, got %+v", e)
	}
}

// TestPartialDeltaZeroValues: a field that changed TO its zero value is told
// apart from one that was not sent — an always-present field arrives in Set
// with the zero encoded, an omitempty field arrives in Unset — and the merged
// row equals the owner's.
func TestPartialDeltaZeroValues(t *testing.T) {
	start := richSnap("t1")
	start.Flagged, start.FlagReason = true, "turn ended"
	start.TurnError = "boom"
	start.Background = &api.BackgroundState{Tasks: []api.BackgroundTask{{ID: "b1", Type: "shell"}}}
	start.BackgroundBusy = true
	pin := 2.5
	start.PinOrder = &pin
	start.Meta = map[string]string{"k": "v"}
	d := seedMaintDaemon(t, start)
	c := partialClient(t, d)
	cur := fetchPartial(t, c, "").Generation

	next := start
	next.Notify = false // always-present bool -> false
	next.Name = ""      // always-present string -> ""
	next.Tags = nil     // always-present slice -> null
	next.AgentRunning = false
	next.LastActiveUnix = 0
	next.Flagged, next.FlagReason = false, "" // omitempty -> absent
	next.TurnError = ""
	next.Background, next.BackgroundBusy = nil, false
	next.PinOrder = nil
	next.Meta = nil
	pubThread(d, next)

	p := onePatch(t, fetchPartial(t, c, cur), "t1")
	wantSet := []string{"agent_running", "last_active_unix", "name", "notify", "tags"}
	wantUnset := []string{"background", "background_busy", "flag_reason", "flagged", "meta", "pin_order", "turn_error"}
	gotUnset := append([]string(nil), p.Unset...)
	sort.Strings(gotUnset)
	if got := setKeys(p); !reflect.DeepEqual(got, wantSet) || !reflect.DeepEqual(gotUnset, wantUnset) {
		t.Fatalf("patch = set %v unset %v\nwant  set %v unset %v", got, gotUnset, wantSet, wantUnset)
	}
	for k, want := range map[string]string{"notify": "false", "name": `""`, "tags": "null", "agent_running": "false", "last_active_unix": "0"} {
		if string(p.Set[k]) != want {
			t.Errorf("set[%s] = %s, want the explicit zero %s", k, p.Set[k], want)
		}
	}

	// Merged onto the row the cursor described, the result is the owner's row.
	held := roundTrip(t, start)
	merged, err := api.ApplyThreadPatch(held, p)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if want := roundTrip(t, next); !reflect.DeepEqual(merged, want) {
		t.Fatalf("merged row differs from the owner's:\n got %+v\nwant %+v", merged, want)
	}
	// And nothing is shared with the base row (the eventer still holds it).
	if held.Background == nil || len(held.Tags) != 2 || held.Meta["k"] != "v" {
		t.Fatalf("applying a patch modified the base row: %+v", held)
	}
}

// roundTrip is what a peer holds: the row as decoded from the wire.
func roundTrip(t *testing.T, th api.ThreadSnapshot) api.ThreadSnapshot {
	t.Helper()
	b, err := json.Marshal(th)
	if err != nil {
		t.Fatal(err)
	}
	var out api.ThreadSnapshot
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestPartialDeltaNewRemovedRecreated: a thread the cursor has not seen is a
// whole row; a removal is unchanged; an id deleted and created again is a
// removal plus a whole row — never a patch onto the deleted row.
func TestPartialDeltaNewRemovedRecreated(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("keep"), richSnap("gone"), richSnap("again"))
	c := partialClient(t, d)
	cur := fetchPartial(t, c, "").Generation

	pubThread(d, richSnap("fresh"))
	fresh := richSnap("fresh")
	fresh.Busy = api.BusyBusy
	pubThread(d, fresh) // created AND changed since the cursor: still a whole row
	dropThread(d, "gone")
	dropThread(d, "again")
	again := richSnap("again")
	again.Name = "second life"
	pubThread(d, again)

	got := fetchPartial(t, c, cur)
	if !got.Delta || len(got.Patches) != 0 {
		t.Fatalf("want a delta without patches, got delta=%v patches=%+v", got.Delta, got.Patches)
	}
	var ids []string
	for _, th := range got.Threads {
		ids = append(ids, th.ID)
	}
	if !reflect.DeepEqual(ids, []string{"again", "fresh"}) {
		t.Fatalf("whole rows = %v, want [again fresh]", ids)
	}
	if got.Threads[0].Name != "second life" || got.Threads[1].Busy != api.BusyBusy || got.Threads[1].Cwd == "" {
		t.Fatalf("whole rows are not the current complete rows: %+v", got.Threads)
	}
	if !reflect.DeepEqual(got.Removed, []string{"gone"}) && !reflect.DeepEqual(got.Removed, []string{"again", "gone"}) {
		t.Fatalf("removed = %v, want gone (and optionally the re-created id)", got.Removed)
	}

	// From here both survive as known rows: the next change IS a patch.
	cur = got.Generation
	again.LastActiveUnix++
	pubThread(d, again)
	onePatch(t, fetchPartial(t, c, cur), "again")
}

// TestPartialDeltaCursorRulesUnchanged: another boot's cursor, a pruned cursor
// and a garbage cursor all still get the FULL snapshot, with no patches.
func TestPartialDeltaCursorRulesUnchanged(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"), richSnap("t2"))
	c := partialClient(t, d)
	cur := fetchPartial(t, c, "").Generation
	s := richSnap("t1")
	s.Busy = api.BusyBusy
	pubThread(d, s)

	assertFull := func(what string, snap api.MachineSnapshot, threads int) {
		t.Helper()
		if snap.Delta || len(snap.Patches) != 0 || len(snap.Threads) != threads || snap.Generation == "" {
			t.Fatalf("%s: want the full snapshot (%d rows, a fresh cursor), got delta=%v rows=%d patches=%d gen=%q",
				what, threads, snap.Delta, len(snap.Threads), len(snap.Patches), snap.Generation)
		}
	}
	for _, bad := range []string{"nonsense", "xx:12", d.maint.epoch + ":999999"} {
		assertFull("cursor "+bad, fetchPartial(t, c, bad), 2)
	}

	// Epoch change: the daemon restarted.
	reborn := seedMaintDaemon(t, richSnap("t1"), richSnap("t2"))
	assertFull("other-boot cursor", fetchPartial(t, partialClient(t, reborn), cur), 2)

	// Stale cursor: the deletion log overflowed, so cursors from before it are
	// no longer reliable (driven through the real tombstone path).
	for i := 0; i <= maxTombstones; i++ {
		id := fmt.Sprintf("churn-%d", i)
		pubThread(d, snap(id, false, api.Headless))
		dropThread(d, id)
	}
	if d.maint.minReliableGen == 0 {
		t.Fatalf("the tombstone log did not overflow: the stale-cursor case is not being tested")
	}
	assertFull("stale cursor", fetchPartial(t, c, cur), 2)
}

// TestPartialDeltaIsOptIn (old client <-> new server): a client that does not
// ask for patches gets whole rows exactly as before, whatever changed.
func TestPartialDeltaIsOptIn(t *testing.T) {
	d := seedMaintDaemon(t, richSnap("t1"))
	srv := httptest.NewServer(http.HandlerFunc(d.handleSnapshot))
	defer srv.Close()
	c := client.NewRemote(strings.TrimPrefix(srv.URL, "http://"), "")
	full, _, _, err := c.SnapshotConditional(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	s := richSnap("t1")
	s.LastActiveUnix++
	pubThread(d, s)

	// The exact request an old daemon's syncer sends: since, and nothing else.
	resp, err := http.Get(srv.URL + "/v1/snapshot?since=" + url.QueryEscape(full.Generation))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if _, has := raw["patches"]; has {
		t.Fatalf("a client that did not ask for partial rows was sent patches: %s", raw["patches"])
	}
	var rows []api.ThreadSnapshot
	if err := json.Unmarshal(raw["threads"], &rows); err != nil || len(rows) != 1 {
		t.Fatalf("want one whole row, got %s (err %v)", raw["threads"], err)
	}
	if !reflect.DeepEqual(rows[0], roundTrip(t, s)) {
		t.Fatalf("the row sent to an old client is not the complete current row:\n got %+v\nwant %+v", rows[0], roundTrip(t, s))
	}
}

// TestViewRejectsPatchWithoutItsRow: a patch for an id the cache does not hold
// (or that the same delta removes) is an error, and NOTHING of that delta is
// applied — not its other rows, not its removals, not a row built from the patch.
func TestViewRejectsPatchWithoutItsRow(t *testing.T) {
	v, st, got := newTestView(t)
	if err := v.replaceAll("m1", 100, []api.ThreadSnapshot{vsnap("a", "m1", "alpha", api.BusyIdle), vsnap("b", "m1", "beta", api.BusyIdle)}); err != nil {
		t.Fatal(err)
	}
	*got = nil
	before, _ := v.threadsSorted("m1")
	writes := v.contentWrites.Load()
	patch := func(id string) api.ThreadPatch {
		return api.ThreadPatch{ID: id, Set: map[string]json.RawMessage{"name": json.RawMessage(`"patched"`)}}
	}

	for name, tc := range map[string]struct {
		patches []api.ThreadPatch
		removed []string
	}{
		"unknown id":                {[]api.ThreadPatch{patch("a"), patch("ghost")}, nil},
		"removed in the same delta": {[]api.ThreadPatch{patch("b")}, []string{"b"}},
		"sets the id":               {[]api.ThreadPatch{{ID: "a", Set: map[string]json.RawMessage{"id": json.RawMessage(`"z"`)}}}, nil},
		"not a row":                 {[]api.ThreadPatch{{ID: "a", Set: map[string]json.RawMessage{"last_active_unix": json.RawMessage(`"soon"`)}}}, nil},
	} {
		ok, err := v.applyDelta("m1", 200, []api.ThreadSnapshot{vsnap("c", "m1", "gamma", api.BusyIdle)}, tc.patches, tc.removed)
		if ok || err == nil {
			t.Fatalf("%s: applyDelta = (%v, %v), want a refusal with an error", name, ok, err)
		}
		after, _ := v.threadsSorted("m1")
		if !reflect.DeepEqual(before, after) || len(*got) != 0 || v.contentWrites.Load() != writes {
			t.Fatalf("%s: a refused delta still changed something: view %+v, %d events, %d writes", name, after, len(*got), v.contentWrites.Load()-writes)
		}
		cache, err := st.LoadPeerCache()
		if err != nil || len(cache) != 1 || !reflect.DeepEqual(cache[0].Threads, before) {
			t.Fatalf("%s: a refused delta reached the store: %+v (err %v)", name, cache, err)
		}
	}
	if metas := v.metas(); metas[0].SyncedAtUnix != 100 {
		t.Fatalf("a refused delta advanced freshness to %d", metas[0].SyncedAtUnix)
	}

	// The same patch on a held row applies, as one change pair old -> new.
	ok, err := v.applyDelta("m1", 300, nil, []api.ThreadPatch{patch("a")}, nil)
	if !ok || err != nil {
		t.Fatalf("applyDelta: (%v, %v)", ok, err)
	}
	if len(*got) != 1 || (*got)[0].old.Name != "alpha" || (*got)[0].new.Name != "patched" || (*got)[0].new.Machine != "m1" {
		t.Fatalf("a patch must emit one whole-row change pair, got %+v", *got)
	}
}

// partialFixture is one syncing daemon (real store, real view, real meshSync)
// pulling from a peer daemon's REAL handleSnapshot over HTTP. oldServer makes
// the peer behave as a daemon that predates partial rows: it never sees the
// `partial` parameter, which is exactly how such a daemon treats it.
type partialFixture struct {
	d      *Daemon
	s      *meshSync
	p      peers.Peer
	events []snapChange
	mu     sync.Mutex
	resps  []api.MachineSnapshot // decoded 200 bodies, in order
	asked  []string              // raw queries, in order
}

func newPartialFixture(t *testing.T, peerD *Daemon, oldServer bool) *partialFixture {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "sesh.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	f := &partialFixture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.asked = append(f.asked, r.URL.RawQuery)
		f.mu.Unlock()
		if oldServer {
			q := r.URL.Query()
			q.Del("partial")
			r.URL.RawQuery = q.Encode()
		}
		rec := httptest.NewRecorder()
		peerD.handleSnapshot(rec, r)
		if rec.Code == http.StatusOK {
			var body api.MachineSnapshot
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Errorf("undecodable snapshot body: %v", err)
			}
			f.mu.Lock()
			f.resps = append(f.resps, body)
			f.mu.Unlock()
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes()) //nolint:errcheck
	}))
	t.Cleanup(srv.Close)
	f.p = peers.Peer{Machine: "owner", SSH: "http-only.invalid", Home: "/nonexistent", Binary: "sesh",
		ApiAddr: strings.TrimPrefix(srv.URL, "http://"), ApiToken: "tok"}
	f.d = &Daemon{store: st, cfg: config.Config{Home: home, Machine: "self"}}
	f.d.view = newMeshView(st)
	f.d.view.onChange = func(cs []snapChange) { f.events = append(f.events, cs...) }
	f.s = newMeshSync(f.d)
	f.s.longPollWait = 0 // sync() runs single plain rounds; long-polling has its own tests
	return f
}

// sync runs one round, synchronously, exactly as a tick's goroutine would.
func (f *partialFixture) sync() { f.s.syncPeer(f.p) }

func (f *partialFixture) lastResp(t *testing.T) api.MachineSnapshot {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.resps) == 0 {
		t.Fatal("no exchange recorded")
	}
	return f.resps[len(f.resps)-1]
}

func (f *partialFixture) rows(t *testing.T) []api.ThreadSnapshot {
	t.Helper()
	ths, ok := f.d.view.threadsSorted("owner")
	if !ok {
		t.Fatal("the owner is not in the view")
	}
	return ths
}

// ownerETag is the hash the owner serves for its full payload — what the
// hourly reconcile compares the cache against.
func ownerETag(t *testing.T, peerD *Daemon) string {
	t.Helper()
	rec := httptest.NewRecorder()
	peerD.handleSnapshot(rec, httptest.NewRequest(http.MethodGet, "/v1/snapshot", nil))
	if rec.Header().Get("ETag") == "" {
		t.Fatal("the owner served no ETag")
	}
	return rec.Header().Get("ETag")
}

// TestMeshSyncAppliesPatches: the syncer asks for partial rows, the wire
// carries a patch, and the cache ends up with the complete updated row —
// written as ONE row, announced as one change pair.
func TestMeshSyncAppliesPatches(t *testing.T) {
	peerD := seedMaintDaemon(t, richSnap("t1"), richSnap("t2"))
	f := newPartialFixture(t, peerD, false)
	f.sync()
	if got := f.rows(t); len(got) != 2 {
		t.Fatalf("first sync cached %d rows, want 2", len(got))
	}
	f.events = nil
	rows := f.d.view.rowsWritten.Load()

	s := richSnap("t1")
	s.Busy, s.LastActiveUnix = api.BusyBusy, s.LastActiveUnix+5
	pubThread(peerD, s)
	f.sync()

	if q := f.asked[len(f.asked)-1]; !strings.Contains(q, "since=") || !strings.Contains(q, "partial=1") {
		t.Fatalf("the syncer asked %q: a cursor round must request partial rows", q)
	}
	wire := f.lastResp(t)
	if got := setKeys(onePatch(t, wire, "t1")); !reflect.DeepEqual(got, []string{"busy", "last_active_unix"}) {
		t.Fatalf("wire patch sets %v, want [busy last_active_unix]", got)
	}
	got := f.rows(t)
	if !reflect.DeepEqual(got[0], roundTrip(t, s)) || !reflect.DeepEqual(got[1], roundTrip(t, richSnap("t2"))) {
		t.Fatalf("cache after the patch:\n got %+v\nwant %+v and t2 untouched", got, roundTrip(t, s))
	}
	if dr := f.d.view.rowsWritten.Load() - rows; dr != 1 {
		t.Fatalf("a one-thread patch wrote %d rows, want 1", dr)
	}
	if len(f.events) != 1 || f.events[0].old.Busy != api.BusyIdle || f.events[0].new.Busy != api.BusyBusy || f.events[0].new.Cwd != s.Cwd {
		t.Fatalf("a patch must announce one whole-row change pair (idle -> busy), got %+v", f.events)
	}
	cache, err := f.d.store.LoadPeerCache()
	if err != nil || len(cache) != 1 || !reflect.DeepEqual(cache[0].Threads, got) {
		t.Fatalf("the persisted rows differ from the view: %+v (err %v)", cache, err)
	}
	if snapshotETag(got) != ownerETag(t, peerD) {
		t.Fatalf("the cache does not hash to the owner's ETag after a patch")
	}
}

// TestMeshSyncUnknownPatchIDResyncsInFull: a patch for a row the cache does not
// hold drops the cursor and refetches everything in the same round — the row is
// restored from the owner, never invented from the patch.
func TestMeshSyncUnknownPatchIDResyncsInFull(t *testing.T) {
	peerD := seedMaintDaemon(t, richSnap("t1"), richSnap("t2"))
	f := newPartialFixture(t, peerD, false)
	f.sync()

	// The cache loses a row behind the cursor's back (the divergence a patch
	// cannot repair), while the syncer still holds its cursor.
	if err := f.d.store.UpsertPeerThreads("owner", nil, []string{"t1"}); err != nil {
		t.Fatal(err)
	}
	f.d.view.mu.Lock()
	delete(f.d.view.machines["owner"].threads, "t1")
	f.d.view.mu.Unlock()

	s := richSnap("t1")
	s.LastActiveUnix++
	pubThread(peerD, s)
	exchanges := len(f.resps)
	f.sync()

	if len(f.resps) != exchanges+2 {
		t.Fatalf("want the patch delta then a full refetch (2 exchanges), got %d", len(f.resps)-exchanges)
	}
	onePatch(t, f.resps[exchanges], "t1")
	if last := f.lastResp(t); last.Delta || len(last.Patches) != 0 || len(last.Threads) != 2 {
		t.Fatalf("the recovery fetch must be the full snapshot, got delta=%v rows=%d patches=%d", last.Delta, len(last.Threads), len(last.Patches))
	}
	if q := f.asked[len(f.asked)-1]; q != "" {
		t.Fatalf("the recovery fetch carried %q: the cursor must have been dropped", q)
	}
	got := f.rows(t)
	if len(got) != 2 || !reflect.DeepEqual(got[0], roundTrip(t, s)) {
		t.Fatalf("after the resync the cache must hold the owner's complete rows, got %+v", got)
	}
	if snapshotETag(got) != ownerETag(t, peerD) {
		t.Fatalf("the cache does not hash to the owner's ETag after the resync")
	}
	// The cursor is re-established: the next change is a patch again.
	s.LastActiveUnix++
	pubThread(peerD, s)
	f.sync()
	onePatch(t, f.lastResp(t), "t1")
}

// mutate changes a random handful of a row's fields, zero values included.
func mutate(r *rand.Rand, th *api.ThreadSnapshot) {
	str := func() string { return []string{"", "x", "a longer value", `quo"te\n`, "ünï"}[r.Intn(5)] }
	for n := 1 + r.Intn(4); n > 0; n-- {
		switch r.Intn(24) {
		case 0:
			th.LastActiveUnix = int64(r.Intn(3)) * 1766000000
		case 1:
			th.AttachedActivityUnix = int64(r.Intn(3)) * 1766000001
		case 2:
			th.Busy = []api.Busy{api.BusyBusy, api.BusyIdle}[r.Intn(2)]
		case 3:
			th.Head = []api.Head{api.Headful, api.Headless}[r.Intn(2)]
		case 4:
			th.Attachment = []api.Attachment{api.Attached, api.Detached}[r.Intn(2)]
		case 5:
			th.Name = str()
		case 6:
			th.Tags = [][]string{nil, {}, {"a"}, {"a", "b"}}[r.Intn(4)]
		case 7:
			th.Notify = !th.Notify
		case 8:
			th.Meta = []map[string]string{nil, {}, {"k": "v"}, {"k": "w", "z": ""}}[r.Intn(4)]
		case 9:
			th.Archived = !th.Archived
			th.ArchivedAtUnix = int64(r.Intn(2)) * 1766000002
		case 10:
			th.Flagged = !th.Flagged
			th.FlagReason = str()
		case 11:
			th.TurnError = str()
		case 12:
			if r.Intn(2) == 0 {
				th.PinOrder = nil
			} else {
				v := float64(r.Intn(5)) / 4
				th.PinOrder = &v
			}
		case 13:
			switch r.Intn(4) {
			case 0:
				th.Background = nil
			case 1:
				th.Background = &api.BackgroundState{}
			case 2:
				th.Background = &api.BackgroundState{Tasks: []api.BackgroundTask{{ID: "b", Type: "shell", Status: str()}}}
			default:
				th.Background = &api.BackgroundState{Tasks: []api.BackgroundTask{}, Wakeups: []api.BackgroundWakeup{}}
			}
		case 14:
			th.BackgroundBusy = !th.BackgroundBusy
		case 15:
			th.McpArgs = []map[string][]string{nil, {"srv": {"--a"}}, {"srv": nil}, {"srv": {}, "t": {"1", "2"}}}[r.Intn(4)]
		case 16:
			th.TicketsOpen = r.Intn(3)
			th.TicketName = str()
		case 17:
			th.TicketNeedsInput = !th.TicketNeedsInput
		case 18:
			th.OnHold = !th.OnHold
			th.OnHoldEffectiveUnix = int64(r.Intn(2)) * 1766000003
		case 19:
			th.StateAuthority = []api.StateAuthority{"", api.AuthorityReported, api.AuthorityHeuristic}[r.Intn(3)]
		case 20:
			th.ObservedModel = str()
			th.Model = str()
		case 21:
			th.AgentRunning = !th.AgentRunning
		case 22:
			th.Schedules = r.Intn(3)
			th.ScheduleNextUnix = int64(r.Intn(2)) * 1766000004
		case 23:
			th.Cwd, th.CwdRel = "/home/u/"+str(), "~/"+str()
		}
	}
}

func sortedChanges(cs []snapChange) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		b, _ := json.Marshal([2]*api.ThreadSnapshot{c.old, c.new})
		out = append(out, string(b))
	}
	sort.Strings(out)
	return out
}

// TestPartialDeltaRandomizedMatchesFullFetch is the reconcile guarantee: after
// ANY sequence of owner changes — field edits to and from zero values, new
// threads, removals, re-creations, several changes between two rounds — the
// cache built by merging patches is byte-identical to a full fetch (the same
// snapshotETag the hourly reconcile compares), the persisted rows equal the
// view, and the change pairs handed to the eventer are the same ones a daemon
// that receives whole rows produces.
//
// It runs three consumers of ONE owner side by side, syncing at the same
// moments: this daemon against a new owner (patches), this daemon against an
// owner that predates patches (new client <-> old server), and the pre-78
// client loop against the new owner (old client <-> new server).
func TestPartialDeltaRandomizedMatchesFullFetch(t *testing.T) {
	for seed := int64(1); seed <= 6; seed++ {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed))
			live := map[string]api.ThreadSnapshot{}
			var peerD *Daemon
			{
				var seedRows []api.ThreadSnapshot
				for i := 0; i < 12; i++ {
					th := richSnap(fmt.Sprintf("t%02d", i))
					mutate(r, &th)
					live[th.ID] = th
					seedRows = append(seedRows, th)
				}
				peerD = seedMaintDaemon(t, seedRows...)
			}
			patched := newPartialFixture(t, peerD, false)
			oldSrv := newPartialFixture(t, peerD, true)
			oldCli := newPre78Client(t, peerD)
			nextID := 12
			patchesSeen, unsetsSeen, wholeRowsInDeltas := 0, 0, 0

			for round := 0; round < 150; round++ {
				// 0..5 owner changes between two rounds (0 = a quiet round).
				for n := r.Intn(6); n > 0; n-- {
					ids := make([]string, 0, len(live))
					for id := range live {
						ids = append(ids, id)
					}
					sort.Strings(ids)
					switch op := r.Intn(20); {
					case op == 0 || len(ids) == 0: // a new thread
						th := richSnap(fmt.Sprintf("t%02d", nextID))
						nextID++
						mutate(r, &th)
						live[th.ID] = th
						pubThread(peerD, th)
					case op == 1: // a removal
						id := ids[r.Intn(len(ids))]
						delete(live, id)
						dropThread(peerD, id)
					case op == 2: // deleted and created again under the same id
						id := ids[r.Intn(len(ids))]
						dropThread(peerD, id)
						th := richSnap(id)
						mutate(r, &th)
						live[id] = th
						pubThread(peerD, th)
					default: // field changes on an existing thread
						id := ids[r.Intn(len(ids))]
						th := live[id]
						mutate(r, &th)
						live[id] = th
						pubThread(peerD, th)
					}
				}

				patched.events, oldSrv.events, oldCli.events = nil, nil, nil
				before := len(patched.resps)
				patched.sync()
				oldSrv.sync()
				oldCli.sync(t)

				if len(patched.resps) != before+1 {
					t.Fatalf("round %d: %d exchanges, want exactly one (a resync here means a patch was refused)", round, len(patched.resps)-before)
				}
				wire := patched.lastResp(t)
				if round > 0 && !wire.Delta {
					t.Fatalf("round %d: the owner answered a held cursor with a full snapshot", round)
				}
				patchesSeen += len(wire.Patches)
				for _, p := range wire.Patches {
					unsetsSeen += len(p.Unset)
				}
				if round > 0 {
					wholeRowsInDeltas += len(wire.Threads)
				}
				if got := oldSrv.lastResp(t); len(got.Patches) != 0 {
					t.Fatalf("round %d: the old-server stand-in sent patches", round)
				}

				want := ownerETag(t, peerD)
				rows := patched.rows(t)
				if got := snapshotETag(rows); got != want {
					t.Fatalf("round %d: patched cache hashes to %s, the owner serves %s\nlast wire: %+v", round, got, want, wire)
				}
				if got := snapshotETag(oldSrv.rows(t)); got != want {
					t.Fatalf("round %d: new client <-> old server: cache hashes to %s, the owner serves %s", round, got, want)
				}
				if got := snapshotETag(oldCli.rows(t)); got != want {
					t.Fatalf("round %d: old client <-> new server: cache hashes to %s, the owner serves %s", round, got, want)
				}
				if !reflect.DeepEqual(rows, oldSrv.rows(t)) || !reflect.DeepEqual(rows, oldCli.rows(t)) {
					t.Fatalf("round %d: the three caches hold different rows", round)
				}
				cache, err := patched.d.store.LoadPeerCache()
				if err != nil || len(cache) != 1 || snapshotETag(cache[0].Threads) != want {
					t.Fatalf("round %d: the PERSISTED rows do not hash to the owner's ETag (err %v)", round, err)
				}
				if a, b := sortedChanges(patched.events), sortedChanges(oldSrv.events); !reflect.DeepEqual(a, b) {
					t.Fatalf("round %d: change pairs differ between patches and whole rows:\npatches: %v\n  whole: %v", round, a, b)
				}
				if a, b := sortedChanges(patched.events), sortedChanges(oldCli.events); !reflect.DeepEqual(a, b) {
					t.Fatalf("round %d: change pairs differ from the pre-78 client's:\npatches: %v\n pre-78: %v", round, a, b)
				}
			}
			// The run must have exercised what it claims to.
			if patchesSeen < 100 || unsetsSeen < 20 || wholeRowsInDeltas < 3 {
				t.Fatalf("too little coverage: %d patches, %d unset fields, %d whole rows in deltas", patchesSeen, unsetsSeen, wholeRowsInDeltas)
			}
			// And the real reconcile agrees: its conditional fetch is a 304.
			patched.s.reconciledAt = map[string]time.Time{}
			patched.sync()
			n := len(patched.resps)
			patched.s.maybeReconcile(patched.p)
			if len(patched.resps) != n {
				t.Fatalf("the reconcile check fetched a full payload: the patched cache did not match the owner's hash")
			}
		})
	}
}

// pre78Client is the mesh sync loop as it was before partial rows: it sends
// `since` alone and applies whole rows. It stands in for an old daemon syncing
// from a new one.
type pre78Client struct {
	c      *client.Client
	v      *meshView
	cursor string
	events []snapChange
}

func newPre78Client(t *testing.T, peerD *Daemon) *pre78Client {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "sesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	o := &pre78Client{c: partialClient(t, peerD), v: newMeshView(st)}
	o.v.onChange = func(cs []snapChange) { o.events = append(o.events, cs...) }
	return o
}

func (o *pre78Client) sync(t *testing.T) {
	t.Helper()
	snap, _, _, err := o.c.SnapshotConditional(t.Context(), "", o.cursor)
	if err != nil {
		t.Fatalf("pre-78 client fetch: %v", err)
	}
	if len(snap.Patches) != 0 {
		t.Fatalf("a client that never asked for partial rows was sent %d patches", len(snap.Patches))
	}
	if !snap.Delta {
		if err := o.v.replaceAll("owner", 1, snap.Threads); err != nil {
			t.Fatal(err)
		}
	} else if len(snap.Threads)+len(snap.Removed) > 0 {
		if ok, err := o.v.applyDelta("owner", 1, snap.Threads, nil, snap.Removed); !ok || err != nil {
			t.Fatalf("pre-78 client apply: (%v, %v)", ok, err)
		}
	}
	o.cursor = snap.Generation
}

func (o *pre78Client) rows(t *testing.T) []api.ThreadSnapshot {
	t.Helper()
	ths, _ := o.v.threadsSorted("owner")
	return ths
}
