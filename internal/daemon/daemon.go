// Package daemon is the per-machine sesh daemon: a single-writer process that
// owns this machine's SQLite store and serves the client-facing HTTP+JSON API
// over a unix domain socket. Clients (CLI/TUI) talk only to their local
// daemon's socket; cross-machine reads (later phases) go via a peer mesh.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lukastk/sesh/internal/agents"
	"github.com/lukastk/sesh/internal/blobs"
	"github.com/lukastk/sesh/internal/config"
	"github.com/lukastk/sesh/internal/store"
	"github.com/lukastk/sesh/internal/subscribe"
	"github.com/lukastk/sesh/internal/tmux"
	"github.com/lukastk/sesh/internal/transfers"
)

// Version is the daemon/binary version string.
const Version = "0.1.0-dev"

// Daemon is a running per-machine daemon.
type Daemon struct {
	cfg       config.Config
	store     *store.Store
	blobs     *blobs.Store
	tmux      *tmux.Server
	transfers *transfers.Store
	srv       *http.Server
	ln        net.Listener
	started   time.Time

	// closing is closed when Shutdown begins, so handlers that hold a request
	// open (a long-polled /v1/snapshot) answer and return instead of keeping
	// the HTTP servers from shutting down. nil in a hand-built test daemon,
	// where it simply never fires. snapWaiters counts the held snapshot
	// requests (bounded by maxSnapshotWaiters).
	closing     chan struct{}
	closeOnce   sync.Once
	snapWaiters atomic.Int32

	// headless turn tracking: a stateless-per-turn headless thread is "working"
	// exactly while a turn process is in flight (this daemon spawned it). The last
	// reply is kept for retrieval. In-memory: a daemon restart loses in-flight
	// state, which is acceptable for the stateless model (the turn is orphaned but
	// its reply lands on disk in the agent's session).
	hlMu       sync.Mutex
	hlInFlight map[string]bool
	hlReply    map[string]string
	// hlTurnError is the current turn's outcome as far as this process knows: set to
	// '' as a turn starts, to the reason if it fails. Same lock as hlInFlight, so a
	// reader never sees a finished turn without its outcome (mesh.go, overlayTurns).
	hlTurnError map[string]string
	// turnPID is the ROOT pid of each in-flight turn process, the fact behind
	// GET /v1/threads/turn-identity: it is what lets the daemon tell a worker
	// running inside a turn it launched which thread that turn belongs to, which
	// no environment variable can honestly do (see api.TurnIdentityResponse and
	// internal/procs). Same lock and exactly the same lifetime as hlInFlight —
	// an identity that outlived its turn would be the stale-id bug again, in a
	// new costume.
	turnPID map[string]int

	// State authority (schema 43): per-thread reported turn state from in-agent
	// reporters, preferred over the content-diff heuristic by the maintainer.
	// In-memory only (runtime is re-derived, never persisted); bounded by pane
	// liveness (the maintainer clears entries on every no-runtime path). See
	// reportstate.go / _dev/STATE_AUTHORITY.md.
	authMu sync.Mutex
	auth   map[string]*authorityState

	// maint is the L1 state maintainer: it keeps every local thread's live state
	// continuously fresh so reads are O(1) (see _dev/MESH.md).
	maint *maintainer
	// models keeps each local agent thread's observed model (observedmodel.go).
	models *modelObserver
	// mesh is the L2 sync: it keeps a local cache of every peer's snapshot fresh so
	// the cross-machine view (GET /v1/mesh) is a local read.
	mesh *meshSync
	// view is the ONE in-memory decoded copy of the peer cache (_dev/MESH_SCALE.md):
	// the in-process authority every consumer reads; peer_threads/peer_meta rows are
	// its durable backing.
	view *meshView
	// meshDemand is the unix time of the last mesh-view consumption (a /v1/mesh
	// read or an all-machines fan-out) — the signal the mesh sync's demand-driven
	// cadence keys on (see meshsync.go).
	meshDemand atomic.Int64
	// naming is the user's [[session_name]] policy (nil = default sesh_<name>).
	naming *config.Naming
	// hooks + evt: the [[hooks]] runner and the mesh-wide observer loop that
	// feeds it (see eventer.go / hookrunner.go).
	hooks *hookRunner
	evt   *eventer
	// defaults: [defaults] record-creation knobs (agent harness + notify gate).
	defaults config.Defaults
	// spawn: the [spawn] launch policy (mode + extra args, per agent).
	spawn config.Spawn
	// flags: the [flags] auto-flagging policy (heuristic-edge opt-ins).
	flags config.FlagsConfig
	// subTracker: the per-edge subscription delivery decision (dedup + breaker).
	subTracker *subscribe.Tracker
	// send: the [send] typing-guard policy; pasteQueues holds deliveries the
	// guard deferred, one FIFO per thread (paste.go). In-memory: a restart drops
	// held deliveries, loudly (pasteStop wakes them to say so).
	send           config.SendConfig
	pasteMu        sync.Mutex
	pasteQueues    map[string]*pasteQueue
	pasteStop      chan struct{}
	pasteStopOnce  sync.Once
	pasteHeld      atomic.Int64
	pasteDelivered atomic.Int64
	pasteFlagged   atomic.Int64
	// Host command runs (hostcommands.go), in memory; hostCancel kills the
	// running ones at shutdown.
	hostMu        sync.Mutex
	hostRuns      map[string]*hostRun
	hostByRequest map[string]string
	hostCtx       context.Context
	hostCancel    context.CancelFunc
	// mmaint converges the cockpit (one window per connected machine);
	// nil when SESH_MASTER_SELFHEAL=off.
	mmaint *masterMaint
	// sched is the clock-driven loop behind `sesh schedule` (scheduler.go);
	// schedules its [schedules] policy; runWatch the spawn runs the reaper is
	// watching, keyed by thread id (scheduler_spawn.go).
	sched     *scheduler
	schedules config.SchedulesConfig
	runsMu    sync.Mutex
	runWatch  map[string]*runWatch

	// apiSrv is the optional TCP API server (the network surface for remote clients /
	// mobile) — the SAME full router behind a bearer token. nil unless SESH_API_ADDR
	// is set. apiStop stops the background bind-retry loop on shutdown. apiBound /
	// apiBindErr track whether the listener ever actually bound (the retry loop can
	// spin forever on an unresolvable bind host) so doctor can surface it.
	apiSrv       *http.Server
	apiStop      chan struct{}
	apiBound     atomic.Bool
	apiBindErr   atomic.Value // string: the most recent bind error
	apiBoundAddr atomic.Value // string: the address actually bound (the `tailnet` sentinel resolves to a concrete IP)
	// browserHub is the explicit, disabled-by-default cross-peer browser policy.
	// browserAPI is the separate exact-origin CORS allowlist for fixed browser routes.
	// wsTickets is the bounded in-memory registry for 30-second single-use WS grants.
	// browserSends is the bounded in-memory idempotency registry for browser
	// send/send_headless request_ids, held by the OWNER of each thread.
	browserHub   config.BrowserHubConfig
	browserAPI   config.BrowserAPIConfig
	wsTickets    *wsTicketRegistry
	browserSends *browserSendRegistry
	transferStop chan struct{}
	transferWG   sync.WaitGroup
	// idleStop is the resolved [idle_stop] table; idleStopStop/idleStopWG run
	// the sweep (idlestop.go, _dev/IDLE_STOP.md).
	idleStop     config.IdleStopConfig
	idleStopStop chan struct{}
	idleStopWG   sync.WaitGroup
	idleSeen     idleSeen

	// codexDaemonNote is the most recent loud event from pinning codex's
	// daemon_auto_start=false (codexdaemon.go): an override of the user's explicit
	// true, or a config sesh could not edit. Surfaced by doctor.
	codexDaemonNote atomic.Value // string
	// contextMu serialises thread-context deliveries (read-decide-record).
	contextMu sync.Mutex
	// codexHooks caches the codex context-hook trust check (codexcontext.go).
	codexHooks codexHookTrust
	// threadEnvMu serialises the read-modify-write of thread env files.
	threadEnvMu sync.Mutex
}

// New opens the store and prepares (but does not start) the daemon. It refuses
// to start if a live daemon already owns the socket — two writers on one store
// is exactly the kind of silent corruption sesh must avoid.
func New(cfg config.Config) (*Daemon, error) {
	if !cfg.MachineExplicit {
		// Machine identity is load-bearing (every record is stamped with it;
		// routing/ownership/delivery match on it). A daemon running as a guessed
		// hostname would mint records nothing on the mesh can reach — the exact
		// silent-fallback class v1's --machine bug taught us to refuse.
		return nil, fmt.Errorf("daemon: SESH_MACHINE is not set — the daemon refuses to run on a guessed identity (hostname %q); set SESH_MACHINE explicitly", cfg.Machine)
	}
	// The daemon must spawn agents as clean, TOP-LEVEL sessions. If it was started
	// from inside an agent harness (e.g. under Claude Code, or by the conformance
	// suite), inherited markers like CLAUDECODE=1 / CLAUDE_CODE_SESSION_ID make a
	// spawned claude behave as a nested session and silently stop persisting its
	// transcript — which breaks `resume`. Scrub them before anything is spawned.
	agents.ScrubHarnessEnv()

	if err := cfg.EnsureHome(); err != nil {
		return nil, fmt.Errorf("daemon: ensure home: %w", err)
	}

	if alive, _ := socketAlive(cfg.SocketPath()); alive {
		return nil, fmt.Errorf("daemon: a live daemon already listens on %s", cfg.SocketPath())
	}
	// A stale socket file (no live daemon) blocks bind; remove it.
	if _, err := os.Stat(cfg.SocketPath()); err == nil {
		if err := os.Remove(cfg.SocketPath()); err != nil {
			return nil, fmt.Errorf("daemon: remove stale socket: %w", err)
		}
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, err
	}
	if err := st.Ping(); err != nil {
		st.Close()
		return nil, err
	}

	naming, err := config.LoadNaming(cfg.Home)
	if err != nil {
		st.Close() //nolint:errcheck
		return nil, err
	}
	d := &Daemon{
		cfg:          cfg,
		naming:       naming,
		store:        st,
		blobs:        blobs.New(cfg.Home),
		tmux:         tmux.NewServerWithConf(cfg.TmuxSocket, cfg.TmuxConf),
		transfers:    transfers.New(cfg.Home, cfg.Machine),
		transferStop: make(chan struct{}),
		idleStopStop: make(chan struct{}),
		hlInFlight:   map[string]bool{},
		hlReply:      map[string]string{},
		hlTurnError:  map[string]string{},
		turnPID:      map[string]int{},
	}
	threads, err := st.ListThreads(true)
	if err != nil {
		st.Close() //nolint:errcheck
		return nil, fmt.Errorf("daemon: list threads for artifact mapping repair: %w", err)
	}
	existingThreadIDs := make(map[string]bool, len(threads))
	for _, thread := range threads {
		existingThreadIDs[thread.ID] = true
	}
	removedMappings, err := d.transfers.DeleteOrphanArtifactMappings(existingThreadIDs)
	if err != nil {
		st.Close() //nolint:errcheck
		return nil, fmt.Errorf("daemon: repair artifact mappings after interrupted thread deletion: %w", err)
	}
	if removedMappings > 0 {
		log.Printf("daemon: repaired %d orphaned durable artifact mapping(s) after interrupted thread deletion", removedMappings)
	}
	d.closing = make(chan struct{})
	d.maint = newMaintainer(d)
	d.models = newModelObserver(d)
	d.mesh = newMeshSync(d)
	d.view = newMeshView(st)
	defaults, err := config.LoadDefaults(cfg.Home)
	if err != nil {
		return nil, err
	}
	d.defaults = defaults
	spawn, err := config.LoadSpawn(cfg.Home)
	if err != nil {
		return nil, err // a broken [spawn] refuses the daemon loudly
	}
	d.spawn = spawn
	flagsCfg, err := config.LoadFlags(cfg.Home)
	if err != nil {
		return nil, err // a broken [flags] refuses the daemon loudly
	}
	d.flags = flagsCfg
	sendCfg, err := config.LoadSend(cfg.Home)
	if err != nil {
		return nil, err // a broken [send] refuses the daemon loudly
	}
	d.send = sendCfg
	idleStopCfg, err := config.LoadIdleStop(cfg.Home)
	if err != nil {
		return nil, err // a broken [idle_stop] refuses the daemon loudly
	}
	d.idleStop = idleStopCfg
	d.pasteStop = make(chan struct{})
	d.hostCtx, d.hostCancel = context.WithCancel(context.Background())
	schedCfg, err := config.LoadSchedules(cfg.Home)
	if err != nil {
		return nil, err // a broken [schedules] refuses the daemon loudly
	}
	d.schedules = schedCfg
	d.sched = newScheduler(d)
	hooks, err := config.LoadHooks(cfg.Home)
	if err != nil {
		return nil, err // a broken [[hooks]] refuses the daemon loudly
	}
	muted, err := st.HookMutes()
	if err != nil {
		return nil, err
	}
	d.hooks = newHookRunner(hooks, muted)
	meshCfg, err := config.LoadMesh(cfg.Home)
	if err != nil {
		return nil, err // a broken [mesh] refuses the daemon loudly
	}
	d.mesh.idleInterval = meshCfg.IdleInterval
	browserHub, err := config.LoadBrowserHub(cfg.Home)
	if err != nil {
		return nil, err // a broken [browser_hub] refuses the daemon loudly
	}
	d.browserHub = browserHub
	browserAPI, err := config.LoadBrowserAPI(cfg.Home)
	if err != nil {
		return nil, err // a broken [browser_api] CORS boundary refuses the daemon loudly
	}
	d.browserAPI = browserAPI
	d.wsTickets = newWSTicketRegistry()
	d.browserSends = newBrowserSendRegistry()
	// [[hooks]] pin full cadence: the eventer diffs REMOTE snapshots for them
	// continuously, and a slow sample would silently MISS a remote busy edge
	// shorter than the idle interval (a notify hook that never fires).
	d.mesh.hooksPinned = len(hooks) > 0
	d.evt = newEventer(d, d.hooks)
	// The view feeds the eventer change pairs the moment a peer transition
	// lands; the maintainer does the same for local threads from publish().
	d.view.onChange = d.evt.observe
	// Seed the view from the persisted rows BEFORE anything serves or syncs:
	// offline browsing works from the first frame after a restart, and the
	// seeded content is the eventer's baseline (emitted changes are diffs
	// against it — a restart never re-announces existing state).
	if err := d.view.seedFromStore(); err != nil {
		st.Close() //nolint:errcheck
		return nil, err
	}
	d.seedSubTracker()
	if err := d.reclaimSurvivingHeadlessTurns(); err != nil {
		st.Close() //nolint:errcheck
		return nil, err
	}
	if err := d.reportSurvivingHeadlessQueues(); err != nil {
		st.Close() //nolint:errcheck
		return nil, err
	}
	if cfg.MasterSelfheal {
		d.mmaint = newMasterMaint(d)
	}
	// unixRoutes = routes() + the /v1/route proxy, which is deliberately NOT on the TCP
	// API server (route.go).
	d.srv = &http.Server{Handler: d.unixRoutes()}
	return d, nil
}

// Serve binds the unix socket, writes the pid file, and serves until Shutdown
// (or a POST /v1/shutdown) is requested. It blocks.
func (d *Daemon) Serve() error {
	ln, err := net.Listen("unix", d.cfg.SocketPath())
	if err != nil {
		return fmt.Errorf("daemon: listen %s: %w", d.cfg.SocketPath(), err)
	}
	// Refresh the materialized codex-notify reporter so a binary upgrade
	// reaches ALREADY-LIVE codex panes (codex re-reads the file each turn
	// end); spawns also rewrite it, but waiting for the next spawn would
	// leave running threads reporting the old shape. Fatal on failure: the
	// home is writable (the store just opened in it), so an error here means
	// the daemon could not do what every codex spawn requires anyway.
	if _, err := agents.WriteCodexNotifyScript(d.cfg.Home); err != nil {
		ln.Close()
		return fmt.Errorf("daemon: %w", err)
	}
	// Pin codex's shared app-server daemon OFF in this machine's codex home at
	// startup (sesh#15, codexdaemon.go) — not only at spawns — so a codex the user
	// starts BY HAND, which `thread adopt` may pick up later, also runs without it.
	// Not fatal: a user's config sesh cannot edit must not take the daemon (and the
	// machine) off the mesh; it is logged and doctor reports it, and every codex
	// launch re-ensures and fails that launch loudly instead.
	d.startupCodexNoDaemon()
	d.ln = ln
	d.started = time.Now()
	d.maint.start()     // begin keeping local thread state fresh in the background
	d.models.start()    // and each agent thread's observed model
	d.mesh.start()      // begin syncing peers' snapshots into the local cache
	go d.checkPeerDNS() // loudly warn if http peers' hostnames don't resolve (e.g. a CGO=0 termux build)
	if d.mmaint != nil {
		d.mmaint.start() // converge the cockpit to one window per connected machine
	}
	d.sched.start() // the clock behind `sesh schedule`

	// Optional network API (remote clients / mobile). Only a MISCONFIGURATION (API
	// addr set without a token) is fatal here; a transient bind failure (e.g. the
	// tailscale name not resolving yet at boot) is retried in the background so it
	// never takes the local socket down with it — see startAPI / serveAPIWithRetry.
	if err := d.startAPI(); err != nil {
		if d.mmaint != nil {
			d.mmaint.stopAndWait()
		}
		d.mesh.stopAndWait()
		d.maint.stopAndWait()
		d.models.stopAndWait()
		ln.Close()
		return err
	}

	if err := os.WriteFile(d.cfg.PIDPath(), []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		ln.Close()
		return fmt.Errorf("daemon: write pid: %w", err)
	}
	d.startTransferSweeper()
	d.startIdleStopper()
	// Clean up the on-disk markers in the foreground, after Serve returns. Doing
	// this here (rather than in the async Shutdown goroutine) makes removal
	// deterministic: the process cannot exit before these run. The listener
	// close also unlinks the socket, but we remove it explicitly to be sure.
	defer func() {
		os.Remove(d.cfg.PIDPath())
		os.Remove(d.cfg.SocketPath())
	}()

	err = d.srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// releaseHeldRequests makes every handler that is holding a request open answer
// now. Idempotent. Shutdown calls it first: http.Server.Shutdown waits for
// in-flight handlers, and a held one would otherwise keep it waiting.
func (d *Daemon) releaseHeldRequests() {
	d.closeOnce.Do(func() {
		if d.closing != nil {
			close(d.closing)
		}
	})
}

// Shutdown gracefully stops the HTTP server and closes the store. Safe to call
// once. On-disk markers (pid/socket) are removed by Serve's deferred cleanup, in
// the foreground, so they are gone deterministically before the process exits.
func (d *Daemon) Shutdown(ctx context.Context) error {
	d.releaseHeldRequests()
	d.stopTransferSweeper()
	d.stopIdleStopper()
	d.stopPastes()
	d.stopHostCommands()
	d.stopAPI(ctx)
	if d.sched != nil {
		d.sched.stopAndWait()
	}
	if d.mmaint != nil {
		d.mmaint.stopAndWait()
	}
	d.mesh.stopAndWait()
	d.maint.stopAndWait()
	d.models.stopAndWait()
	srvErr := d.srv.Shutdown(ctx)
	storeErr := d.store.Close()
	if srvErr != nil {
		return srvErr
	}
	return storeErr
}

// noteMeshDemand records that something just consumed the mesh view (a /v1/mesh
// read or an all-machines fan-out). When the previous demand had lapsed — the
// sync may be idling — it kicks an immediate round so the consumer that woke us
// sees fresh data within ~an RTT instead of one idle interval.
func (d *Daemon) noteMeshDemand() {
	now := time.Now().Unix()
	prev := d.meshDemand.Swap(now)
	if d.mesh != nil && now-prev >= int64(meshKickDebounce/time.Second) {
		d.mesh.kick()
	}
}

// lastMeshDemand returns when the mesh view was last consumed (zero time = never).
func (d *Daemon) lastMeshDemand() time.Time {
	u := d.meshDemand.Load()
	if u == 0 {
		return time.Time{}
	}
	return time.Unix(u, 0)
}

// socketAlive reports whether a daemon is actually answering on the socket (not
// just whether the socket file exists). A dial that connects but a health probe
// that fails is treated as not-alive (stale).
func socketAlive(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		return false, nil
	}
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err != nil {
		return false, nil // file exists but nothing listening => stale
	}
	conn.Close()
	return true, nil
}
