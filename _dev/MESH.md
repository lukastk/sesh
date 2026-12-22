# sesh v2 — mesh-replicated live state (design)

The killer feature: `sesh tui` shows **every thread across every machine, with live
state** (headful/headless, idle/busy/dead, attached/detached), refreshes near-instantly,
and is **navigable** — select any thread on any machine and jump to it. It must stay
responsive even when a machine is offline or slow.

This doc pins down the architecture before code. It extends `_dev/SPEC.md` §2/§3
("threads are host-owned, **mesh-replicated for listing**") and §8 (read-through caches,
mobile → a remote always-on daemon). Build it in phases (A → B → C); each phase lands as
registered, real-tested matrix cells (AGENTS.md honesty rules apply unchanged).

---

## 1. The core idea: decouple *compute*, *replicate*, and *serve*

The only expensive signal is **activity** (busy/idle) for headed threads — derived from a
pane content-diff. Everything else is cheap metadata. So the whole design follows from two
rules:

1. **Never compute state on the hot path.** Each daemon maintains its own threads' state
   continuously in the background; a query is an O(1) read of the last-computed snapshot.
2. **Replicate, don't fan-out-per-query.** Each daemon keeps a local cache of every peer's
   snapshot, refreshed in the background. The TUI reads the merged local cache — instant,
   offline-capable, peer-latency-independent.

Three independent loops, three independent cadences (none blocks another):

| loop | where | cadence (default, tunable) | job |
|---|---|---|---|
| **L1 local maintainer** | every daemon | ~300ms tick | keep *own* threads' full live state fresh (rolling probe) |
| **L2 mesh sync** | every daemon | on change (long-poll); ~1s per peer against a pre-79 peer | pull each peer's snapshot into the local cache |
| **L3 client render** | TUI/CLI/mobile | ~500ms–1s | poll the local daemon's *merged* snapshot (O(1) read) |

Probing happens **once per machine in L1** — never per-query, never per-machine-per-query.
A remote thread's busy/idle is at most ~L1+L2 (~1.3s) stale; a local thread ~L1 (~300ms).
Between schema-79 daemons L2 adds about a round trip, not a second: the peer answers
a waiting request when its L1 tick publishes the change.

---

## 2. The snapshot: what one thread carries

The unit of replication is a self-contained row — the TUI renders it with no extra
round-trip. (Superset of today's `api.ThreadRow`.)

```
ThreadSnapshot {
  // identity (from the record)
  id            string
  machine       string        // owning machine
  name          string
  agent_kind    string        // claude | codex | pi
  headless      bool          // headful vs headless
  session_name  string        // for nav
  cwd           string
  tags          []string
  archived      bool

  // live state (maintained by L1)
  activity      string        // working | waiting | dead
  attachment    string        // attached | detached   (headless: always detached)
  agent_running bool
  last_active_unix int64       // last pane change / last turn completion — for "idle 5m" + sort
}
```

A machine's snapshot is `MachineSnapshot { machine, generated_at_unix, threads[] }`.

The merged view the TUI consumes:

```
MeshSnapshot {
  machines []MachineView {
    machine        string
    reachable      bool        // is the cache entry fresh / was the last sync ok
    synced_at_unix int64       // when this machine's data was last refreshed (staleness)
    self           bool        // is this the local machine (always fresh)
    threads        []ThreadSnapshot
  }
}
```

Staleness is **explicit and per-machine** — the UI shows "macbook · 2s" (fresh) or
"macbook · ⚠ 5m (offline)" (stale, last-known). It never silently drops an offline
machine's threads, and never claims data is fresher than it is.

---

## 3. L1 — the local state maintainer (Phase A)

Replaces the current **on-demand** `paneChanging` (10 samples × 300ms = a 3s *blocking*
probe per status query) with a **continuous rolling probe**, so reads are instant.

Each ~300ms tick, for the machine's own threads:
- **headed, live pane:** `capture-pane` once; if the content hash changed since last tick,
  push a change event into a small per-thread ring buffer (timestamps of recent changes).
  - `activity = working` iff **≥2 changes within the last ~2s** (preserves today's
    "sustained change, not a one-off blip" robustness — rejects claude's rotating hints /
    MCP-startup flickers, catches codex's slow ~1s thinking timer), else `waiting`.
  - no marked pane / no agent of the right kind under it → `dead`.
  - `last_active_unix` = timestamp of the most recent change.
- **headless:** `working` iff a turn is in flight (the in-memory registry — instant, no
  capture), else `waiting`.
- **attachment:** one `list-clients` for the whole server per tick, matched to sessions in
  Go (not per-thread).

The maintained snapshot lives in memory (rebuilt on daemon start from records + first
probe). Cost: N `capture-pane` calls (~1–5ms each) per tick; trivial for realistic N. If N
ever gets large, throttle (stagger captures across ticks) — note it in `log`, never
silently sample a subset.

New endpoint: **`GET /v1/snapshot`** → `MachineSnapshot`, a pure read of the maintained
state (no probing). The local TUI and the mesh sync both consume this.

> Phase A already pays off with zero mesh/transport work: the *local* grid/TUI goes from a
> ~3s on-demand probe to a sub-second always-fresh read.

---

## 4. L2 — mesh sync + the replicated cache (Phase B)

Each daemon runs a background sync that, per peer (concurrently, with a per-peer timeout so
one slow/hung peer never stalls the loop), fetches `GET /v1/snapshot` and stores it.

### Data rationing (GitHub issue #1)

The original fixed 1 Hz full-snapshot poll re-downloaded every peer's whole payload
3,600×/hour forever — ~450 MB/hr of mobile data on the termux leaf. Three multiplying
levers fixed it, all mixed-mesh safe:

- **Conditional fetch (http).** `GET /v1/snapshot` serves an `ETag` over its (sorted)
  threads payload and honors `If-None-Match` with a bodyless `304`; the syncer remembers
  each peer's ETag (in memory; coherent with the STORED payload) and a 304 only touches
  the cache row's `synced_at`/`reachable` (`TouchPeerSnapshot`). Steady-state fetches cost
  headers, not payloads. The ssh transport stays unconditional.
- **Gzip on the TCP API (#29).** The TCP API gzip-compresses `application/json` responses
  when the request sends `Accept-Encoding: gzip` (`internal/daemon/gzip.go`). Only JSON is
  compressed: media, WebSocket upgrades and anything not declared JSON pass through. Thread
  payloads are highly repetitive, so a full snapshot shrinks several-fold on the wire, which
  keeps a full fetch inside `meshFetchTimeout` on a slow link. A 304 is never encoded, and the ETag
  stays the strong validator of the uncompressed payload.
- **Demand-driven cadence.** Full 1 Hz only while the mesh view is consumed — a
  `GET /v1/mesh` read or an all-machines fan-out within the 60s active window — or when
  `[[hooks]]` are configured (a slow sample would deliver a remote busy→idle edge late;
  since the scale pass the DIFF-FED eventer can never *miss* one — the wire round's
  diff reaches it whole — but a notify toast arriving one idle-interval late is still
  wrong, so hooks keep pinning full cadence). Otherwise one round per `[mesh] idle_interval` (default 60s;
  `"0s"` = never idle). Demand arriving while idle KICKS an immediate round, so the first
  TUI frame after an idle stretch is fresh within ~an RTT. `daemon status` reports the
  current pace as `mesh_cadence` (active / idle / hooks-pinned / always).
- **Delta sync (schema 41).** The payload-size lever, done invisibly: the maintainer
  assigns each thread a change generation (bumped only when its PUBLISHED snapshot
  actually changes; deletions tombstoned), and `GET /v1/snapshot?since=<cursor>`
  returns only the rows changed since the cursor plus removed ids and the next cursor.
  The syncer holds a per-peer cursor + an in-memory working set and patches the cached
  payload in place; every degradation (other-boot epoch, pruned/garbage cursor, missing
  cache row or base, failed write) goes to a FULL refetch — never to wrong data. A
  steady round costs ~100 bytes (an empty delta), a busy tick costs ~one row, and an
  archived thread transfers ONCE and then never again. Proven at the wire by the
  `mesh.delta-sync.http` cell (a counting proxy between two real daemons).
- **Partial deltas (schema 78, issue #30).** A delta still re-sent a thread's WHOLE
  row (~900 B of JSON) when only `last_active_unix` moved, which a busy thread does
  every second. With `?since=<cursor>&partial=1` a thread the cursor already covers
  arrives as a `ThreadPatch`: `set` holds the top-level fields whose encoded value
  changed since the cursor, `unset` names the fields the row no longer carries (an
  `omitempty` field back at zero), so "changed to zero" is never confused with "not
  sent". The owner keeps, per thread, the generation at which each field last changed
  (`liveState.fieldGen`, plus `createdGen` for the first publish) and diffs against
  the CURSOR, so a peer that skipped several changes gets every field that moved in
  between, with no per-peer state on the owner. A thread created after the cursor is
  a whole row. The syncer merges each patch onto its cached row into a whole row
  before anything is stored (`meshView.applyDelta`), so the store, the view, the
  eventer and the hourly hash reconcile see exactly the rows a whole-row delta would
  have produced. A patch for a row the cache does not hold is refused outright: the
  cursor is dropped and the full snapshot fetched, never a row built from a patch.
  Opt-in per request, so a pre-78 syncer keeps getting whole rows and a pre-78 owner
  (which ignores the parameter) keeps sending them. Proven at the wire by the
  `mesh.partial-delta.http` cell, in both mixed-version directions.
- **Long-polling (schema 79, issue #31).** At full cadence the sync asked every peer
  once a second whether anything had changed; a quiet round cost ~510 B of request and
  response, nearly all HTTP headers, every second, per peer. Now the question waits AT
  the peer: `GET /v1/snapshot?since=<cursor>&wait=25s` is held while the cursor's delta
  is empty and answered the moment it is not (`holdSnapshot`), and the syncer asks
  again as soon as it is answered (`meshSync.peerLoop`). The pieces:
  - *Wake-up.* The maintainer closes and replaces a channel (`announce`) at the END of
    each tick in which its generation advanced. A held request reads that channel
    before it computes its delta, so no change can fall between the two; and because
    the announcement is per tick, not per publish, one tick's changes reach a waiter
    as one delta.
  - *Heartbeat.* While it holds, the peer sends one newline a second in front of the
    body (JSON whitespace; `snapshotHeartbeat`). Each one tells the syncer what an
    empty delta told it once a second under polling: the peer is up and nothing has
    changed since the cursor. So each one refreshes the peer's `synced_at`
    (`view.touch`), and the "synced Ns ago" a view shows stays what it was.
  - *Liveness.* A held request is normal, so a peer's death is read off SILENCE: a
    held request fails when no byte arrives for `meshFetchTimeout` (8 s), whatever is
    left of the wait. Worst case from the moment a peer vanishes without closing its
    connection: one heartbeat interval (its last byte may be that old) + 8 s = **9 s**
    — polling's own worst case of one tick + the fetch timeout. A peer that closes
    its connection (a stopped daemon) is noticed at once. A failed round ends the
    peer's loop: the retries are plain requests on the 1 s tick under the 8 s
    timeout, exactly as before, and a peer is long-polled again only after a round
    that reached it.
  - *Pacing.* Two rounds to one peer never start less than one tick (1 s) apart. A
    wait that ran out is re-issued at once; a round answered early because something
    changed is followed by a pause. A busy peer (it changes every second) is thus
    asked at the rate polling asked it, never faster, and no answer a peer can give
    produces a tight loop.
  - *Capability.* Every `/v1/snapshot` answer of a schema-79 daemon carries
    `X-Sesh-Long-Poll`. The syncer sends `wait` only to a peer whose LAST answer had
    it, so a pre-79 peer (which would ignore `wait` and answer immediately) is never
    asked to wait and stays on the tick. A pre-79 syncer never sends `wait`.
  - *Demand.* Requests are held only at full cadence. While idling the sync makes one
    plain round per `idle_interval`, as before, and new demand kicks a plain round at
    once; a request in flight when demand lapses is the last.
  - *The spare connection.* The daemon's other calls to a peer (the `/v1/route` proxy
    behind `--machine`, the live fan-out) draw on the same connection pool as the
    sync and relied on its once-a-second round to leave a warm connection there. A
    held request keeps its connection busy, so the loop sends one `GET /v1/health`
    per minute beside it (`keepSpareWarm`) to keep a second one open.
  - *Bounds.* The peer caps a wait at 60 s and holds at most 64 requests (past that
    it answers at once). A caller that disconnects frees its handler; a daemon that
    is stopping answers every held request first, so shutdown does not wait for them.
  A wire tap between two daemons must pass the response on as it arrives: one that
  buffers the body turns a healthy held request into 8 s of silence. Proven at the
  wire by the `mesh.long-poll.http` cell, in both mixed-version directions.
- ~~**Peer-facing slim.**~~ TRIED AND REVERTED (same day): excluding archived-dead
  threads from the served snapshot made remote archived threads vanish from cached mesh
  views — the phone's archived tab collapsed to a single row. Lukas's verdict, now a
  standing rule: **an optimization must never change what sesh shows.** Delta sync
  (above) is its invisible replacement — same bytes saved, zero visible change; the
  `mesh.snapshot` cells carry a full-replication guard so slimming can't come back.

**Cache (SQLite-backed, survives restart → offline browsing across reboots):**

```
peer_threads ( machine, id, snapshot JSON, PRIMARY KEY (machine, id) )
peer_meta    ( machine PRIMARY KEY, synced_at_unix, reachable )
```

PER-THREAD rows — the mesh scale pass (`_dev/MESH_SCALE.md`, store migration 23).
The original per-machine JSON blob ("keeps it dead simple") was outgrown by the
archived corpus: any one-row change re-marshaled and rewrote the machine's ENTIRE
set (1.4 MB of flash per active round on the phone), and every consumer re-decoded
the world to answer anything. Now a delta round writes O(changed) rows; the merged
view is ONE in-memory decoded copy (the daemon's `meshView`), seeded from these
rows once at boot, updated by the sync's own diffs — and the eventer consumes
those diffs directly instead of re-decoding and re-diffing the whole mesh every
second. A failed sync flips `reachable=0` but **keeps the last good rows** (that
is what makes offline browsing work).

`GET /v1/threads/grid?all-machines` (and a new `GET /v1/mesh` returning `MeshSnapshot`)
read **local snapshot ∪ cached peers** — no ssh at query time. `sesh tui --all-machines`
points here.

### Reads from cache, writes to the owner (CQRS)

Threads are single-writer / host-owned, so replicas are read-only copies — **no conflict
resolution, no consensus**. Display comes from the cache; every *mutation* (`nav`, `stop`,
`send`, `resume`, `delete`, …) routes **live to the owning daemon** (the existing
`--machine` path), which is authoritative. Acting on an offline thread fails loudly. The
cache is strictly a display optimization.

### Transport: explicit per-peer — ssh (default) or http (opt-in)

The sync transport is chosen **per peer**, explicitly, by `peers.Peer.Transport()`:

- **ssh (default, always available).** ssh-exec of the peer's `thread snapshot --json`,
  with **connection multiplexing** (`-o ControlMaster=auto -o ControlPath=<dir>/%C -o
  ControlPersist=60s`): the first connection sets up a master, subsequent ~1s fetches
  reuse it (~10ms, not a ~200ms handshake). No new listener, no new auth, no new exposure.
  Works to any ssh-reachable host (off-tailnet, NAT, locked-down boxes), and is the only
  way to bootstrap a not-yet-running daemon.
- **http (opt-in, when the peer has an `ApiAddr`).** `client.NewRemote(ApiAddr, token)`
  calls the peer daemon's `GET /v1/snapshot` directly over its TCP API — no remote process
  spawn, it hits the peer's already-running maintainer from memory (~1–5ms). The HTTP
  client is reused across ticks so keep-alive holds the connection. Configured with `peer
  add --api-addr <host:port> --api-token[-file]`.

**No automatic fallback.** A peer with an `ApiAddr` is reached over http, and an http
failure is a LOUD error (marks the peer unreachable) — never a silent ssh downgrade. A
silent downgrade would mask a broken http path, the exact `--machine X` anti-pattern this
project exists to kill. The transport is a per-peer decision, deterministic and auditable.

**Parity is enforced by the matrix.** `mesh.snapshot` / `mesh.offline-listing` (ssh) each
have an `.http` twin running the SAME assertions over the http transport — and the http
cells register the peer with a deliberately-**broken ssh destination**, so a green http
cell PROVES the snapshot was pulled over HTTP, not ssh-by-accident. The grid can only go
all-green if BOTH transports replicate correctly; neither can silently rot.

**Live fan-out over http — DONE (Stage 3).** The daemon-side live cross-machine queries
(`GET /v1/threads?all-machines`, `GET /v1/threads/grid?all-machines`, in
`internal/daemon/{fanout,grid}.go`) also honour the per-peer transport: an http peer is
fetched via its TCP API (`client.ThreadList`/`ThreadGrid`) instead of ssh-exec. So an
http-only peer is now first-class on EVERY cross-machine path — sync, routing, AND live
fan-out. Parity: `thread.list-all`(.http), `thread.grid`(.http).

**Routing (`--machine`) over http — DONE (Stage 2).** The same per-peer transport governs
`--machine` routing: for an http peer, a client-only command points THIS process at the
peer's TCP API (`SESH_REMOTE`/`SESH_API_TOKEN` set in `routeMachine`, then local dispatch
via `daemonClient`) instead of ssh-exec'ing the CLI on the peer; ticket-owner auto-routing
uses the same path. **Carve-outs stay ssh by design** (`httpRoutable`): daemon lifecycle
(can't reach a not-yet-running daemon over its own API), `tmux nav` (outer+inner switch),
`tmux stage-file` (pipes local bytes). Parity is matrix-enforced by `route.parity` (ssh) +
`route.parity.http`, same body, http peer registered with a broken ssh dest so a green
http cell proves the command routed over HTTP.

---

## 5. L3 — the client (TUI)

The TUI becomes a pure renderer of `MeshSnapshot` from its local daemon:
- one row per thread, grouped/sortable by machine, with a status glyph (◐ working, ● waiting
  / needs-input, ✗ dead), a headful/headless marker, attachment, agent, name, tags;
- per-machine staleness badge (fresh age / offline last-seen);
- `enter` navigates to the selected thread (the existing cross-machine nav: master-window
  select + inner ssh `switch-client`); `x` stop, `d` delete, `a` archive route to the owner.

It polls `GET /v1/mesh` every ~500ms–1s — an O(1) local read — so refresh feels instant
regardless of how many machines or threads exist, and an offline machine just shows stale.

---

## 6. Topology

- **Desktops/laptops: P2P pull** over multiplexed ssh. N is tiny (4 machines); resilient,
  no single point of failure, low latency on tailscale.
- **Always-on hub (Phase C, with mobile): the ticket-owner node** (`SPEC §8`, the always-on
  `hetzner-box`/server) also aggregates the mesh snapshot. Daemons sync to it; **mobile
  queries the hub** and sees the whole rig even when your laptop is closed. Same snapshot
  schema; the hub is just another `MeshSnapshot` source.

---

## 7. Phase C — network exposure (only when mobile is wanted)

Currently the daemon listens on a **unix-domain socket only** — local clients only; nothing
remote, no mobile. The HTTP+JSON *handlers* all exist (CLI/TUI are already HTTP clients), so
this is exposure, not re-architecture:

- Add a **TCP listener bound to the tailscale interface**, behind a **bearer token** (config
  `SESH_API_TOKEN` / a file), serving the same router.
- Unlocks **mobile / Obsidian → a remote always-on daemon** (`SPEC §5`), and becomes the
  nicer mesh-sync transport (persistent HTTP over tailscale instead of ssh-exec).
- Security surface (auth, exposure) is real — this is the one decision gated on Lukas; it is
  deliberately **separable** so Phases A/B ship the killer desktop feature without it.

---

## 8. Failure modes (designed-for)

- **Slow/hung peer** — per-peer timeout + concurrent fetches; one peer never stalls L2.
  A long-polled peer that goes silent is given up after 8 s without a byte (it sends
  one a second while it holds), so it is marked unreachable within 9 s as before.
- **Offline peer** — `reachable=0`, last-good `payload` retained → still listed, shown stale.
- **Daemon restart** — L1 rebuilds from records + first probe; L2 cache reloads from SQLite
  (instant), refreshes on next tick.
- **Clock skew across machines** — staleness uses each row's `synced_at` measured by the
  *consuming* daemon's clock (when it fetched), not the peer's, so skew can't fake freshness.
- **Stale action** — mutations hit the live owner, which 404s/conflicts if the thread is
  gone; the TUI surfaces it and re-syncs.

---

## 9. Matrix cells per phase

Each phase registers real e2e cells (honesty rules unchanged):

- **Phase A**
  - `thread.snapshot` (agentic, L) — `/v1/snapshot` reflects REAL state and FLIPS
    waiting→working across a real turn, served without an on-demand probe (assert latency:
    a second read during a turn is fast, not a 3s block).
  - `thread.runtime-state` continues to pass (the maintainer is the new source).
- **Phase B**
  - `mesh.snapshot` (R) — the merged view includes a peer's threads with correct state +
    owning machine, read from cache (no per-query ssh).
  - `mesh.offline-listing` (R) — a peer's daemon goes down → its threads are STILL listed,
    marked stale/unreachable (offline browsing), and a recovered peer refreshes.
  - `mesh.staleness` (R) — `synced_at`/`reachable` reflect reality (kill sync → goes stale;
    resume → fresh).
- **Phase C** (when built)
  - `api.tcp-auth` — the daemon serves over TCP with a token (rejects no/!wrong token,
    accepts correct); a remote client reads the mesh over it.

The TUI conformance track gains a `mesh-render` claim (the rendered grid reflects the real
merged snapshot incl. a stale/offline machine), reality-anchored as today.

---

## 10. Build order

1. **Phase A** — L1 maintainer + `/v1/snapshot`; repoint local grid/TUI; `thread.snapshot`
   green. (No mesh, no transport — immediate local win.)
2. **Phase B** — L2 sync + `peer_snapshots` cache + `/v1/mesh`; multiplexed ssh; repoint
   `tui --all-machines`; `mesh.*` cells green. **This is the killer feature.**
3. **Phase C** — tailscale TCP listener + token auth (+ optional hub) for mobile.
   ✅ **DONE.** `SESH_API_ADDR` exposes the IDENTICAL full router over TCP behind a
   bearer token (`SESH_API_TOKEN`/`_FILE`); the unix socket stays token-free. Refuses
   to run exposed without a token. Set the host to the `tailnet` sentinel
   (`tailnet:7878`) so the daemon binds its own discovered 100.64.0.0/10 interface
   rather than DNS-resolving a name (issue #9); an explicit IP is also accepted. The client is transport-agnostic (`NewRemote`), and
   the CLI targets a remote daemon via `SESH_REMOTE`. Parity is by construction (same
   router) and tested across every layer (`api.tcp-auth`, `api.tcp-parity`). No
   separate hub is needed: a phone pointed at an always-on node's `/v1/mesh` over TCP
   gets the whole rig. Bind to the tailscale interface for tailnet-only reach.
