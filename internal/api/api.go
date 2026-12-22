// Package api defines the versioned, machine-readable client-facing contract
// between the sesh CLI/TUI (and future Obsidian plugin) and the daemon. Output
// is a contract: every response carries the schema version so clients can
// detect drift.
package api

// SchemaVersion is the version of the client-facing JSON schema. Bump on any
// breaking change to a response shape.
// 2: the unified thread model — Thread.headless dropped (headless/headful is
// inferred runtime, not a stored mode); Activity value "dead" renamed "idle".
// 3: the two-axes state model — `activity` REPLACED by the orthogonal
// `head` ("headful"|"headless") and `busy` ("busy"|"idle") on
// status/row/snapshot.
// 4: `tickets_open` added to row/snapshot (open = not done/dropped).
// 5: `parent` added to the thread record (parent/child trees).
// 6: `notify` added to the thread record (per-thread notification gate;
// hooks receive SESH_NOTIFY).
// 7: `meta` (arbitrary per-thread KV) added to the thread record.
// 8: `cwd_rel` added to row/snapshot — Cwd ~-relative to the OWNING machine's
// home (stamped by that machine's maintainer) so the TUI's CWD column / cwd_label
// rules render correctly cross-machine (the viewer cannot know a peer's home).
// 9: `window` added to master-current response + nav request — the cockpit records a
// full (machine, session, window) location for the prefix+L "last window" toggle.
// 10: thread placement — `into_session`/`into_window`/`into_pane` on the new-thread
// request (a session may host many threads); `launch_command`/`launch_env` on the
// thread response carry the register-then-exec command for `--into-pane`.
// 11: per-thread ticket summary on the row/snapshot — `ticket_name` (newest open
// ticket) + `ticket_needs_input` (any active ticket on a headful·idle thread) for
// the new TUI columns; tickets lost the `description` field (mechanism-only).
// 12: cross-machine ticket binding — `POST /v1/tickets/import` (land a ticket
// record on this daemon, preserving id, binding cleared, active→ready) + `POST
// /v1/tickets/unbind` (detach from thread, active→ready). A ticket is now relocated
// to its bound thread's machine so the live join stays co-located. Additive
// endpoints (no existing wire shape changed) → mixed-mesh safe during rollout.
// 13: `POST /v1/tmux/kill-session` (kill one work-server session by name, routed) —
// the mechanism behind myrig's kill-empty-sessions cleanup. Additive endpoint
// (no existing wire shape changed) → mixed-mesh safe.
// 14: content-addressed blob store — `/v1/blobs` (add/list/get/delete/path/expand)
// for files referenced from prompts by an @blob(<hex>) token (expanded to a path on
// send/copy); plus `POST /v1/tickets/move` (daemon-coordinated cross-machine ticket
// relocation that carries the prompt's referenced blobs). Additive endpoints →
// mixed-mesh safe.
// 15: mesh-wide ticket lookup — `GET /v1/tickets/find?id=` fans out across the mesh
// (tickets are per-daemon) and returns the ticket + its owning machine + bound-thread
// context in one call (powers the Obsidian ticket note as an API client). Plus
// `closed_at_unix` on the ticket record (set on done/dropped). Additive (new endpoint,
// new omitempty field) → mixed-mesh safe; a find fanning out to a pre-15 peer simply
// misses a ticket living there until that peer is upgraded.
// 16: `ticket send-prompt` gained `prepend` (SendPromptRequest, optional) — prepend the
// ticket's name + id to the delivered prompt (default from the [ticket] send_prepend
// config, overridable per call). Also multi-line prompts now deliver via bracketed paste
// (newlines preserved). Additive request field → mixed-mesh safe (a pre-16 daemon ignores
// `prepend` and never prepends).
// 17: free-text `notes` on the ticket record + mesh-wide `GET /v1/tickets/list-all`
// (every ticket across the mesh, each stamped with its owning machine + bound-thread
// name) powering the Obsidian ticket browser / bulk reconcile. Additive → mixed-mesh safe.
// 18: `thread_parent` added to the list-all entry (the bound thread's parent id) for
// snapshot parity with the per-ticket find. Additive omitempty → mixed-mesh safe.
// 19: `thread_archived` added to the list-all entry (the bound thread is archived) so a
// ticket browser can surface open tickets stranded in archived threads without a
// per-thread round-trip. Additive omitempty → mixed-mesh safe.
// 20: daemon identity on GET /v1/status — `tmux_socket`/`master_socket`/`home`, so the
// TUI learns its machine + work/master sockets from the daemon rather than its own
// SESH_* env (lets a fast `zsh -fc` popup launch `sesh tui` with no shell wrapper).
// Additive omitempty → mixed-mesh safe (a pre-20 daemon just omits them; the client
// falls back to its env-derived config).
// 21: GET /v1/fs/list — a generic, policy-free filesystem primitive returning the
// immediate SUBDIRECTORIES of an allow-listed (home-rooted) path on the daemon's host.
// Additive new endpoint → mixed-mesh safe (a pre-21 daemon 404s the route). Powers the
// Obsidian new-thread modal's box (~/dev) and mysetup (~/mysetup) cwd pickers on
// platforms with no local filesystem access (mobile).
// 22: additive /v1/peers CRUD (GET list / POST add / POST remove) over the existing
// peers registry — lets a client (the GUI) manage the mesh without local file access.
// Additive → mixed-mesh safe (a pre-22 daemon 404s the new routes).
// 23: agent model selection — `model` on the thread record (the agent model pinned at
// `thread new --model`, applied on headed spawn, resume, and every headless turn) plus
// `model` on the new-thread + send request (`send-headless --model` overrides the thread
// model for one turn). Opaque pass-through string (claude/codex/pi each take `--model`);
// a bad model fails LOUDLY at the agent, no curated list. Additive omitempty fields →
// mixed-mesh safe (a pre-23 daemon ignores `model` and spawns with the agent's default).
//
// Schema 24 adds the UI-config endpoints (GET/POST /v1/ui-config, backed by
// <SESH_HOME>/ui_config.toml) so the sesh-ui app can read/write its UI preferences
// (e.g. collapse_parents) over the API. Purely additive — a pre-24 daemon simply
// lacks the route.
//
// Schema 25 adds `cwd_roots` to UIConfig — the new-thread modal's "default parent
// folders" quick cwd pick (~/mysetup, ~/dev), listed per machine via fs/list.
// Additive — a pre-25 daemon omits the field and the app falls back to its default.
//
// Schema 26 adds `cwd_labels` to UIConfig — match→label regex rules (same language as
// config.toml's [[cwd_label]]) the app applies to format new-thread picker entries
// (e.g. a ~/dev box index → "<boxname> <boxid>"). Additive; validated on save (loud 400).
//
// Schema 27 adds `transcript_prefetch_secs` to UIConfig — the app's background transcript
// prefetch interval (cache all non-archived transcripts so opening is instant). Additive.
//
// Schema 28 adds `master_command` to UIConfig + the GET /v1/master/terminal WS endpoint —
// the app's "Master" mode runs that configured command (e.g. mmt-start) in a pty over a
// WebSocket. Additive; the endpoint refuses loudly if master_command is unset.
//
// Schema 29 adds the plugin command-provider substrate: GET /v1/plugins (manifests at
// <SESH_HOME>/plugins/*.toml) + POST /v1/plugins/{name}/{capability} (run a list/action
// capability's command on this machine, routed cross-machine like fs/list). Additive;
// the first plugin is the shipped boxyard example (box groups in the picker + create-box).
//
// Schema 30 adds `default_agent` + `default_machine` to UIConfig — the agent_kind and
// machine the app's New-thread modal preselects (empty = the app's own fallback / the
// local daemon). Additive, display-only preferences.
//
// Schema 31 adds `default_chat_view` to UIConfig — the chat surface the app opens a
// thread in by default (terminal|transcript|rpc; empty = the app falls back to terminal).
// Additive/omitempty, display-only preference (mixed-mesh safe).
//
// Schema 32 adds HEADLESS adopt: AdoptThreadRequest gains `agent_kind` + `cwd`, and an
// empty `pane` now means "register an existing, not-running conversation (session_id) as
// a durable headless thread" instead of erroring. Additive/omitempty request fields; a
// pre-32 daemon rejects a pane-less adopt loudly (400), never silently mis-handling it.
//
// Schema 33 adds `extra_keys` to UIConfig — the Android touch-keyboard extra-keys row
// layout (Termux-style), an opaque JSON string the app renders. Empty = no row (default).
// NOT omitempty (the Settings control gates on presence). Additive; mixed-mesh safe.
//
// Schema 34 adds thread HOLD: `on_hold_until_unix` on the thread record (park a thread
// until a future instant), `POST /v1/threads/hold` to set/clear it, and a derived
// `on_hold` flag on the row/snapshot (OnHoldUntilUnix > the owning daemon's clock,
// stamped by that machine's maintainer). The TUI's default view hides on-hold threads;
// a new `on hold` view shows them; auto-expires once the instant passes. Additive
// (new omitempty field + new derived bool + new endpoint) → mixed-mesh safe: a pre-34
// daemon 404s the hold route loudly and its snapshots omit on_hold (read as not-held)
// until upgraded.
//
// Schema 35 adds hold INHERITANCE: `on_hold_effective_unix` on the row/snapshot — the
// effective hold deadline = max(a thread's own on_hold_until, every same-machine ancestor's
// own), so a held parent parks its whole subtree. `on_hold` is now derived from the
// EFFECTIVE deadline (was the own deadline). on_hold_until_unix stays the thread's own
// editable value. Derived per tick by the owning daemon (cross-machine ancestry is NOT
// inherited — the daemon resolves only its own records). Additive omitempty field + a
// semantic widening of the existing on_hold bool → mixed-mesh safe (a pre-35 peer just
// reports non-inherited on_hold for its threads until upgraded).
//
// 36: GET /v1/tmux/master-current gains an optional `machine` query param — when set to a
// peer, the daemon RESOLVES IT ON THAT PEER over its own warm mesh connection (the
// peerRemoteClient http pool / an ssh hop) instead of the caller forking a `sesh … --machine`
// subprocess + a cold connection. This is what makes the TUI's master-cursor preselect fast
// for a remote active window (~120ms cold subprocess → ~the warm RTT). Additive + peer-safe:
// the routed peer is queried with NO machine (origin only), the same call pre-36 peers
// already serve; only the daemon the TUI talks to (its own machine) needs to be on 36, so a
// routine binary+restart on that machine suffices and the mesh need not be in lockstep.
//
// 37: threads.archived_at — the unix time a thread was most recently archived (0 while
// un-archived). Stamped by the OWNING daemon on the archive transition (preserved across an
// idempotent re-archive, cleared on un-archive); the TUI's archived view orders by it (most
// recently archived first). Additive/omitempty on the Thread record (flows through ThreadRow/
// ThreadSnapshot automatically) ⇒ mixed-mesh safe: a pre-37 peer omits it (its archived rows
// sort as archived_at=0, i.e. by the stable fallback) until upgraded.
//
// 38: VIRTUAL threads — a thread record with agent_kind "virtual" is a pure grouping
// node (no agent/pane/transcript) for parenting other threads under. NewThreadRequest
// gains `virtual`; POST /v1/threads/realize converts a virtual thread in place into a
// real never-started headless one (id/children/tags/holds preserved). Agent verbs on a
// virtual thread refuse loudly. Also: deleting ANY thread now promotes its children to
// the deleted thread's parent (no more dangling parent ids), with a store data-fix
// migration clearing historical danglers. Additive ⇒ mixed-mesh safe: only the OWNING
// daemon needs 38 (virtual threads can only be created there); a pre-38 viewer renders
// the kind string and its routed agent verbs hit the upgraded owner's loud refusal; a
// pre-38 daemon 404s the realize route loudly.
//
// 39: MANUAL THREAD ORDERING + DIVIDERS. Thread gains `pin_order` (*float64, nil =
// unpinned): a pinned top-level thread renders ABOVE the auto-sorted block ordered by
// this fractional key. A DIVIDER is a thread record with agent_kind "divider" (a visual
// rule; no agent/pane/transcript/children, always pinned) — NewThreadRequest gains
// `divider`+`pin_order`. POST /v1/threads/pin (PinThreadRequest) sets/clears a thread's
// pin_order; the daemon is a pure setter (the fractional math is client-side over the
// merged view). Pinning is cleared on archive/reparent-to-child; only top-level threads
// may be pinned; a divider can't be un-pinned. Additive/omitempty on the Thread record
// (flows through ThreadRow/ThreadSnapshot automatically) ⇒ mixed-mesh safe: only the
// OWNING daemon needs 39 (a pin/divider can only be created there); a pre-39 viewer omits
// pin_order (renders the thread unpinned) and its routed pin hits the upgraded owner's
// endpoint; a pre-39 daemon 404s the pin route loudly.
//
// 40: MESH-SYNC DATA RATIONING (GitHub issue #1 — the 1 Hz full-snapshot poll burned
// ~450 MB/hr of mobile data on the termux leaf). GET /v1/snapshot serves an ETag over
// its sorted threads payload and honors If-None-Match with a bodyless 304; the mesh
// sync fetches conditionally and idles to [mesh] idle_interval when nothing consumes
// the mesh view (no /v1/mesh read or all-machines fan-out in the active window, no
// [[hooks]] configured). StatusResponse gains `mesh_cadence`. Mixed-mesh safe:
// ETag/304 are plain HTTP conditionals (a pre-40 daemon ignores the header and serves
// the full 200; a pre-40 syncer sends no If-None-Match and gets the full 200);
// mesh_cadence is additive/omitempty. (An initial revision of 40 also slimmed
// archived-dead threads out of the peer-facing snapshot; REVERTED same-day — it made
// remote archived threads vanish from cached mesh views, and an optimization must
// never change what sesh shows. The invisible replacement is 41's delta sync.)
//
// 41: MESH DELTA SYNC (issue #1 follow-up, ticket 953ac79d). GET /v1/snapshot gains an
// optional `since=<cursor>` query param: with a valid cursor the response carries ONLY
// the thread rows changed since it (`delta:true`, `removed` ids for deletions) plus the
// next `generation` cursor — so a steady-state sync round costs ~a hundred bytes and a
// busy tick costs one row, while archived/idle threads replicate once and then never
// re-transfer. The cursor is OPAQUE ("<boot-epoch>:<counter>"); an unknown/stale cursor
// or a daemon restart (epoch mismatch) degrades to the FULL payload — never to wrong
// data. Purely additive and mixed-mesh safe: a pre-41 daemon ignores `since` and serves
// the full 200 (no `generation` ⇒ the client stays on the ETag/304 flow); a pre-41
// client never sends `since`. What the views SHOW is unchanged — this is transfer-layer
// only (the no-UX-tradeoffs rule from the 40 revert).
//
// 42: ATTACHED-CLIENT ACTIVITY (H47 follow-up). ThreadSnapshot gains
// `attached_activity_unix` — the newest tmux client_activity (last INPUT from a
// client, owner's clock) among clients attached to the thread's session, stamped by
// the owning maintainer's existing per-tick list-clients probe; 0/omitted = detached
// or unknown. Motivation: the notify hook's "is the user watching?" gate — raw
// attachment over-suppresses because cockpit clients PARK on sessions, so the hook
// needs "was there recent user INPUT" (plus the observer-local attachment-flip age,
// which needs no wire change). Additive/omitempty ⇒ mixed-mesh safe: a pre-42 peer's
// rows read 0 (unknown) and the hook fails open to notifying.
//
// 43: STATE AUTHORITY (issue #4, _dev/STATE_AUTHORITY.md). POST
// /v1/threads/report-state lets an in-agent reporter (a pi extension, a claude
// hook) report turn lifecycle (turn_started/turn_ended/release, per-thread
// monotonic seq) to the OWNING daemon; the maintainer then prefers the reported
// busy over the pane content-diff heuristic for that headful thread, bounded by
// pane liveness (pane/agent death clears the authority — a crashed agent can
// never pin busy). ThreadRow/ThreadSnapshot gain `state_authority`
// ("reported"|"heuristic", omitempty) so degradation to the heuristic floor is
// always visible, never silent. Additive (new endpoint + omitempty field) ⇒
// mixed-mesh safe: a pre-43 daemon 404s the route loudly (its threads simply
// stay heuristic) and a pre-43 viewer ignores the field.
//
// 44: FLAGGED replaces the 43-era done/blocked overlays (ticket df4fb07a —
// Lukas: "any agent that stops their turn, regardless of whether it is blocked
// or done, should be looked at"). Thread record gains STORED flagged +
// flag_reason + flag_disabled (store migration; persists across restarts,
// replicates like any record field). The OWNING daemon auto-flags on an
// unattended turn end (in-agent reporter edges for all three agents — codex
// via its notify hook, which is turn-end-only and therefore sufficient here —
// or the busy→idle heuristic edge for agents opted in via [flags]) and on an
// agent stalling on a question/approval while unattended; flags NEVER
// auto-clear (manual `thread flag --off` / the TUI key only). Manual flag-on
// re-enables a flag-disabled thread. POST /v1/threads/flag (on|off|disable|
// enable). The snapshot fields done/done_since_unix/blocked/blocked_reason are
// REMOVED (the blocked stall state became daemon-internal: it feeds
// auto-flagging and the wait endpoint's blocked/settled conditions, both
// owner-local); hook events done_changed/blocked_changed became flag_changed,
// env SESH_DONE/SESH_BLOCKED/SESH_BLOCKED_REASON became SESH_FLAGGED/
// SESH_FLAG_REASON. Mixed-mesh: additive fields + removed omitempty fields —
// a pre-44 viewer simply never renders flags (and its stale done/blocked
// never render on 44); a pre-44 daemon 404s the flag route loudly. The 43-era
// [[hooks]] events refuse a 44 daemon at start, so config + binary deploy
// together (myrig notify-flagged).
//
// 45: POST-WRITE MESH NUDGE (H55 option C / H36 deferred item 5). POST
// /v1/mesh/nudge {machine} asks the LOCAL daemon to re-sync its cached
// snapshot of that ONE peer immediately (and counts as mesh demand), instead
// of at the next sync-cadence tick. The CLI calls it best-effort after every
// successfully ROUTED `--machine` command, so a mutation on a peer becomes
// visible in local reads (TUI/mesh) in ~an RTT rather than ≤1s later.
// Additive and mixed-mesh safe: only the CALLING machine's daemon needs 45 —
// a pre-45 daemon 404s and the CLI drops the hint (freshness then degrades to
// the normal cadence, the pre-45 behavior; the routed command itself already
// succeeded). Unknown machine / self are loud 4xx — a typo must not no-op.
//
// 46: CODEX SESSION-ID CAPTURE (ticket 49d4299b). ReportStateRequest gains
// agent_session_id: a reporter that knows the agent's OWN conversation id
// (codex's notify payload carries it as "thread-id") sends it with any event,
// and the owning daemon stamps it onto the thread record. Before this, a
// HEADED codex thread never captured its (late-minted) session id, so forking
// it 409'd misleadingly and reviving it fell back to cwd+time rollout
// discovery — which silently resumes the WRONG conversation when two codex
// threads share a cwd. Discovery stays as the fallback for threads with no
// post-46 turn, now excluding session ids already claimed by other threads.
// Additive and mixed-mesh safe: report-state is owner-local (the reporter
// talks to its own machine's daemon); a pre-46 daemon simply ignores the
// unknown JSON field (the pre-46 behavior).
// 47: SHELL THREADS. Thread gains session_path/shell_id — a tracked tmux
// session as a first-class thread (agent_kind "shell"). Additive: a pre-47
// peer simply omits both fields.
//
// 48: HOLD RELEASE (the escape hatch for inherited holds). Thread gains
// hold_release_until_unix, and HoldThreadRequest gains release_until_unix.
// Since 35 a thread's effective hold has been max(own, every same-machine
// ancestor's own), and `own` had only two states — set, or 0 — so there was
// NO WAY to say "this one is not held" while an ancestor holds it: clearing a
// child's own hold left it parked and reported success. A thread now carries
// one of THREE mutually exclusive states: held until T, RELEASED until T
// (ancestor holds do not apply, and the inheritance chain stops here, so its
// own subtree is freed with it), or neither (inherit). A release is a dated
// statement on the same clock as a hold, so it auto-expires and tomorrow's
// parking round parks the thread again. The hold response is now
// HoldThreadResponse, a superset of ThreadResponse (same `schema`/`thread`
// tags) carrying the derived effective deadline + the ancestor that dominates,
// so the CLI can report the real outcome instead of a silent no-op. Additive
// and mixed-mesh safe: the derivation is owner-side, so a pre-48 VIEWER reads
// the correct on_hold either way; a pre-48 OWNER ignores the unknown column
// and keeps the pre-48 behavior (no release).
//
// 49: THE TYPING GUARD on every delivery into a live pane, and SCHEDULED WORK
// (_dev/SCHEDULING.md). (a) ThreadSendRequest / SendPromptRequest gain
// respect_typing_ms, typing_deadline_ms, on_typing and typing_wait_ms, and both
// endpoints answer with ThreadSendResponse — `sent` is still the id when the
// text landed (the pre-49 shape), and `deferred`/`typing`/`input_ago_sec`/
// `deadline_unix` say when it did not: a paste is appended to whatever a viewer
// has half-typed and submitted with it, so the owning daemon now holds a
// delivery until the session has been free of client input for [send]
// respect_typing (default 60 s), and a delivery still held at the deadline
// fails loudly and auto-flags the thread instead of pasting anyway. Mixed-mesh:
// a pre-49 daemon ignores the unknown fields and pastes at once (the pre-49
// behavior); a pre-49 CLIENT talking to a 49 daemon over the http transport
// reads a deferred 200 as "sent" for the duration of a rollout — the ssh
// transport re-execs the peer's own binary, so CLI and daemon match there.
// (b) The /v1/schedules endpoint family (additive; a pre-49 daemon 404s it
// loudly) — see the Schedule types.
// 50: TURN IDENTITY — GET /v1/threads/turn-identity?pid=N (additive; see
// TurnIdentityResponse). A daemon-launched headless worker had no verified
// self-identity: no pane, so `sesh whoami` saw only the inherited
// $SESH_THREAD_ID and refused it, which is right for a detached background job
// and wrong for the one process on the machine whose identity the daemon knows
// for certain. The daemon now remembers each in-flight turn's root pid and
// answers whether a given pid is inside it, so inference gains a third VERIFIED
// source (`source: turn`) alongside the pane marker. Mixed-mesh safe in both
// directions: a pre-50 daemon 404s the route and the caller falls through to the
// old refusal (fails CLOSED — a worker on an old daemon simply cannot verify
// itself and is told so), and a pre-50 CLIENT never asks. No store migration —
// the registry is in-memory, exactly as long-lived as the turn.
// 51: ROUTED CALLS THROUGH THE LOCAL DAEMON — ANY /v1/route/<machine>/<v1 path>
// on the UNIX socket only (additive; issue #12). An http-routed CLI command
// (`--machine X`, and `tmux nav`'s inner switch) now asks its local daemon, which
// forwards on the keep-alive connection its mesh sync already holds to X and
// answers reachability from memory — instead of each fresh CLI process fetching
// the whole mesh and dialing X cold. Every response carries X-Sesh-Routed-To.
// NOT mixed-safe for a NEW client on an OLD local daemon: the route 404s without
// that header and the client refuses LOUDLY ("restart the local daemon") rather
// than silently dialing direct. Peers are unaffected (they see ordinary requests).
// SCHEMA 52 (issue #16): `thread resume|headful` take Force, and answer with
// ReviveThreadResponse — a ThreadResponse superset naming the claude background
// session a forced revive released. Additive and mixed-safe in BOTH directions: a
// pre-52 daemon ignores the unknown `force` field, and a client that ASKED to force
// refuses loudly on seeing schema < 52 rather than reporting a force that was
// silently dropped; a pre-52 client never sends it and decodes the superset as the
// ThreadResponse it expects.
// 53: headed Pi sends use literal RPC messages; /v1/threads/command starts/polls
// explicit Pi commands. No store migration. Other agents retain terminal delivery.
// 54: schedule lifecycle states replace the enabled firing gate.
// 55: browser API: bounded single-use WebSocket tickets, live-v1 Pi RPC routing,
// paginated browser thread summaries and the explicit browser-hub operation seam.
// 56: canonical stopped Pi input-media presentation, metadata and verified-byte
// browser routes; additive browser.stored-input-media-v1 and browser.live-input-media-v1
// capability tokens distinguish stopped surfaces from active native-bridge routing.
// The schema-56 capability list also negotiates additive stopped media-presentation v2
// without changing the global envelope schema or the input-only version-1 route.
// 57: the ARCHIVE GATE. POST /v1/threads/archive {archived: true} now refuses a thread
// that is still FLAGGED or still RUNNING (409), because archiving parks a FINISHED
// thread and those are the two states that say it is not finished; the refusal names
// every unmet condition at once and the remedy. ArchiveThreadRequest.Force overrides it
// for the callers that archive by contract (a schedule's --on-turn-end policy,
// `delegate`'s worker) and for an explicit `thread archive --force`. Un-archiving is
// never gated, and no store migration is involved. Mixed-deploy direction: a pre-57
// daemon ignores the unknown `force` field and archives unconditionally — the OLD
// behaviour, which is exactly what force asks for, so a forcing client is safe either
// way; a client that relies on the GATE gets no gate from a pre-57 daemon, so the
// protection arrives with the daemon, not the caller.
// 58: AGENT MODELS. Per-harness DEFAULT models: GET /v1/models/defaults and
// POST /v1/models/default read and write the `model` key of [spawn.<agent>] in the
// daemon's config.toml (a key-level text edit that keeps comments and writes through
// a symlinked file), and a thread created, forked or realized without --model is
// given that default and records it as Thread.Model. The daemon reads the default
// fresh at each creation, so an edit needs no restart. GET /v1/models?agent=<a>
// [&refresh=1] lists the models the harness on the owning machine reports it can
// use (claude's SDK initialize handshake, `codex debug models`, `pi --list-models`),
// cached by the daemon for 5 minutes. ThreadSnapshot/ThreadRow/ThreadStatusResponse
// gain observed_model: the model the thread's transcript says it last ran on, read
// by the owner from the harness's records (an omitted field from a pre-58 peer reads
// as "nothing observed"). POST /v1/threads/model sets a thread's registered model
// (`thread set-model`) and, with apply, switches its live agent session-only
// (`thread switch-model`): claude's pane restarts in place on the new model, codex
// gets `/model`, pi/mypi switch over pi-rpc-socket. No store migration.
// Mixed-deploy direction: a pre-58 daemon 404s the new routes (a loud client error)
// and spawns unpinned threads on the harness's own default, as before.
// 59: CONFIG.LOCAL. <SESH_HOME>/config.local.toml overlays config.toml (tables merge
// key by key; any other value, arrays included, is replaced). The only wire change:
// ModelDefaultsResponse.local_config_path names the overlay when it exists, and
// POST /v1/models/default refuses an agent whose default the overlay sets. Additive;
// a pre-59 daemon simply has no overlay and omits the field.
// 60: THREAD CONTEXT. A thread may carry a block of text its agent receives as
// standing instructions (see context.go). GET/POST /v1/threads/context read and
// write it on the owner (store migration 28: thread_context table plus
// threads.context_hash), Thread gains context_hash (non-empty = has context, the
// TUI's CONTEXT column), and POST /v1/threads/context/deliver answers the agent
// hooks: claude and codex get SessionStart/UserPromptSubmit hooks on every sesh
// launch, pi/mypi read it from the sesh-agent-state extension. Mixed-deploy
// direction: a pre-60 daemon 404s the routes (the CLI says so), launches agents
// without the hooks, and omits context_hash (reads as "no context").
// 61: THREAD CONTEXT survives a rewind. Claude launches carry the thread's context
// file (<SESH_HOME>/thread-context/<id>/CLAUDE.md, --add-dir) and their hook sends
// context_file on POST /v1/threads/context/deliver, which then answers only with
// changes; a headed codex is re-sent the context at SessionStart(resume), which
// its rewind fires. Additive: a pre-61 daemon ignores context_file and keeps
// injecting from the hook as well, which only repeats the text.
// 62: THREAD ENV. A thread may carry environment variables (see env.go). GET/POST
// /v1/threads/env read and write them on the owner, in a 0600 file rather than the
// store (migration 29 adds only threads.env_count; Thread gains env_count, the TUI's
// ENV column). POST /v1/threads/restart replaces a running agent in place on the
// same conversation. NewThreadRequest gains env, no_inherit_env and env_from. Every
// claude launch carries a FileChanged hook that follows env changes. Mixed-deploy
// direction: a pre-62 daemon 404s the routes (client.ErrRouteMissing), ignores the
// new request fields, and omits env_count (reads as "no variables").
// 63: THREAD MCP ARGS. A thread may add arguments to a global MCP server entry (see
// mcparg.go). Thread and NewThreadRequest gain mcp_args (store migration 30); POST
// /v1/threads/mcp-args changes them. Additive for reads: a pre-63 daemon omits mcp_args
// and 404s the route. It refuses a new-thread request carrying mcp_args with a 400
// (unknown field), so nothing spawns without the arguments it was sent.
// 64: TURN ERRORS. Thread and ThreadStatusResponse gain turn_error (store migration
// 31), the reason the last headless turn failed. `await` exits non-zero on it. Additive:
// a pre-64 peer omits it, so `await` on such a peer's thread cannot see a failed turn.
// 65: BACKGROUND WORK (issue #24). report-state's turn_ended may carry `background`
// (in-flight tasks + in-session wake-ups; claude's Stop hook sends it), and
// row/snapshot gain `background` (nil = not reported). A thread whose reporter says
// background TASKS are in flight reads busy until a later turn_ended says none.
// Additive: a pre-65 peer omits it, so its threads read "not reported".
// 66: IDLE STOP (_dev/IDLE_STOP.md). The owning daemon stops a headful agent thread
// idle longer than [idle_stop] after. Thread gains idle_stop (the per-thread override:
// '' | "never" | a duration) and idle_stopped_at_unix/idle_stopped_reason (store
// migration 32); POST /v1/threads/idle-stop sets the override and GET
// /v1/idle-stop/preview lists what the sweep would do now. Additive.
// 67: REMOVED the graphical-app-only surfaces, whose one client (the sesh-ui desktop/
// Android app) was retired 2026-11-14: GET/POST /v1/ui-config and <SESH_HOME>/
// ui_config.toml (24–33), GET /v1/master/terminal (28), and the plugin command providers
// GET /v1/plugins + POST /v1/plugins/{name}/{capability} with `sesh plugins` (29). A 67
// daemon 404s them; nothing else on the wire changes, so older clients of every other
// route are unaffected. The browser API is unchanged.
// 68: BROWSER OPERATIONS (internal/daemon/browser_ops.go), so a browser client with
// one endpoint and one credential reaches tickets, directory listing, blobs and the
// machine list through the browser hub: owner-routed POST /v1/browser/tickets
// {,/status,/set,/delete,/send-prompt} and POST /v1/browser/blobs take
// BrowserRoutedRequest {machine, request} and forward `request` unchanged to the
// owner's canonical route; GET /v1/browser/tickets/get and /v1/browser/fs/list take
// ?machine=; GET /v1/browser/tickets/{find,list-all} and POST
// /v1/browser/tickets/move run on the hub; POST /v1/browser/blobs/expand expands
// @blob() tokens on the owner (browser sends deliver text verbatim); GET
// /v1/browser/machines lists machines
// with `routable`. Capabilities browser.tickets-v1, browser.fs-list-v1,
// browser.blobs-v1, browser.machines-v1. BrowserThreadSummary gains cwd_rel and
// created_at_unix. Additive: a pre-68 daemon 404s the routes and omits the fields.
// 69: BACKGROUND-ONLY BUSY. Row/snapshot gain `background_busy`: busy only because
// of reported background tasks, no turn in flight (the TUI gutter's ▷). Additive: a
// pre-69 peer omits it, so its background-busy threads draw as an ordinary ▶.
// 70: TICKET LIST SUMMARY. GET /v1/tickets/list-all (and /v1/browser/tickets/list-all)
// take `summary=1`: every entry's prompt and notes are left out and the response says
// `summary: true`. Prompts and notes are most of a mesh listing's bytes, and Obsidian's
// periodic ticket reconcile reads neither. `sesh ticket list --all-machines --summary`.
// Additive: a pre-70 daemon ignores the parameter and answers in full without
// `summary`; a 70 hub strips entries from pre-70 peers itself.
// 71: BROWSER MESH + THREAD OPS (internal/daemon/browser_mesh.go), so a browser can
// be a full `sesh tui`: GET /v1/browser/mesh[?archived=1] is the TUI's merged mesh
// snapshot (by default without the archived threads its active view hides) with a
// per-machine `routable`; POST /v1/browser/threads/op {op, request} forwards one
// canonical thread mutation (flag, hold, pin, notify, tag, rename, reparent,
// archive, delete, stop, resume, realize, model) unchanged to the thread's owner.
// Capabilities browser.mesh-v1, browser.thread-ops-v1. Additive.
// 72: BROWSER TUI CONFIG. GET /v1/browser/tui-config returns the hub's `sesh tui`
// configuration resolved as the TUI resolves it (columns, views in display order with
// custom filters, view ring, key overrides, colours, column widths); the browser mesh
// gains per-machine `cwd_labels` (the hub's [[cwd_label]] rules applied). Capability
// browser.tui-config-v1. Additive.
// 73: THE TUI'S REMAINING COMMANDS FOR A BROWSER. Owner-routed reads GET
// /v1/browser/threads/{context,env}?id= and machine-scoped reads GET
// /v1/browser/{models,models/defaults,shells/sessions}?machine=; thread ops gain
// `context` and `env`; owner-routed POSTs /v1/browser/{models/default,shells/promote,
// tmux/kill-session} ({machine, request}). Each forwards the canonical request unchanged.
// Capabilities browser.models-v1, browser.thread-context-v1, browser.thread-env-v1,
// browser.shells-v1. Additive.
// 74: HOST COMMANDS AND THE BLOCKED SEND GUARD. Named commands declared per machine
// in <SESH_HOME>/host-commands/*.toml: GET /v1/host-commands, POST
// /v1/host-commands/run {provider, command, args, request_id} starts a run and GET
// /v1/host-commands/run?id=&wait_ms= long-polls it (async: a run may outlast the 15 s
// hop timeout); browser twins GET /v1/browser/host-commands?machine=, POST
// /v1/browser/host-commands/run {machine, request} and GET
// /v1/browser/host-commands/run?machine=&id=&wait_ms=, capability
// browser.host-commands-v1. Every typed send refuses or holds a paste into a thread
// the hooks report as blocked on a dialog: send responses gain held_reason
// ("typing" | "blocked") and the browser send gains the outcome refused_blocked.
// 75: HEADLESS QUEUE (lukastk/sesh#26). `thread send` works on a headless thread
// (no live pane): on an idle one it starts a turn at once, on a busy one it queues the
// message as the thread's next turn and answers deferred with held_reason "turn" and
// queue_seq. Queued messages run in order, one turn each, and never vanish silently: a
// delivery that cannot start flags the thread with the message. GET /v1/threads/queue
// lists them, POST /v1/threads/queue/drop removes one, and ThreadStatusResponse gains
// queued_messages. `send-headless` keeps its strict refusal while a turn is in flight.
// Browser envelopes are unchanged (the browser send_headless path is still strict).
// 76: BROWSER API VERSION. The browser thread page (GET /v1/browser/threads) gains
// `browser_api` (BrowserAPIVersion), the version graphical clients gate on instead of
// this whole-API number. No other envelope changed.
// 77: HELD PASTES (lukastk/sesh#28). A paste into a pane held for a typing viewer is
// recorded before it waits, so a deadline or a restart no longer discards its text. A
// failed paste stays as an undelivered message (ThreadQueueResponse.undelivered) until
// POST /v1/threads/queue/resend delivers it again, or POST /v1/threads/queue/drop with
// undelivered=true removes it. A daemon restart fails every held paste (text kept) and
// flags its thread. Additive; browser envelopes are unchanged.
// 78: PARTIAL DELTAS (lukastk/sesh#30). GET /v1/snapshot?since=<cursor>&partial=1
// answers a delta in which a thread the cursor already covers is a ThreadPatch in
// `patches` (the top-level fields changed since the cursor: `set` with their new
// values, `unset` for fields the row no longer carries) instead of a whole row in
// `threads`. Threads created since the cursor still arrive whole, `removed` is
// unchanged, and so is every cursor rule. Opt-in per request: without partial=1 the
// response is the schema-41 delta, and a daemon that predates 78 ignores the
// parameter and sends whole rows. Additive; browser envelopes are unchanged.
// 79: LONG-POLLING (lukastk/sesh#31). GET /v1/snapshot?since=<cursor>&wait=<duration>
// holds a request that has nothing to send until the cursor's delta is no longer
// empty, the wait expires (an empty delta) or the daemon stops, instead of
// answering at once. While it holds, the response body is preceded by one newline
// per second (JSON whitespace), which is the caller's proof that the daemon is
// alive. Every /v1/snapshot response carries the LongPollHeader, which is how a
// caller knows `wait` will be honoured: a daemon that predates 79 ignores `wait`,
// answers immediately and sends no such header. Additive; browser envelopes are
// unchanged.
const SchemaVersion = 79

// BrowserAPIVersion is the version of the browser seam: the /v1/browser/* routes and
// the envelopes, rows and actions they carry (internal/api/browser.go,
// internal/daemon/browser*.go). Graphical clients (sesh-ui, Sesh in Obsidian) refuse
// a browser_api they do not know and accept any SchemaVersion, so a sesh release that
// does not touch the browser seam never strands them.
//
// Bump it ONLY when an existing browser client would misread or misuse a browser
// answer: a field it reads is removed, retyped or changes meaning; an envelope it
// checks strictly gains a field; a route or action it calls changes behaviour. A new
// route, a new capability token, or a new row field is additive and does not bump
// it. Every bump must be accepted in ~/mysetup/sesh-ui src/sesh/live-adapter.ts
// (KNOWN_BROWSER_APIS) before the daemon carrying it is deployed.
// 1: the browser seam as of schema 76.
const BrowserAPIVersion = 1

// LongPollHeader is on every GET /v1/snapshot response of a daemon that honours
// `wait` (schema 79). A caller must not send `wait` to a daemon whose last
// response lacked it: that daemon would answer immediately every time, and a
// caller that re-asks as soon as it is answered would spin.
const LongPollHeader = "X-Sesh-Long-Poll"

// RoutedByHeader is stamped on EVERY response /v1/route produces (schema 51) — the
// proxied peer's answer and the route's own refusals alike — naming the machine it
// was routed to. A 404 WITHOUT it means the local daemon predates the route.
const RoutedByHeader = "X-Sesh-Routed-To"

// RouteRefusedHeader marks a response the /v1/route handler produced ITSELF (the
// request never reached, or could not reach, the peer — offline, unknown machine, an
// ssh peer, the dial failed), as opposed to the peer's own answer. The routed client
// turns these into an error carrying the message whatever method made the call, so a
// refusal is never reduced to a bare status code.
const RouteRefusedHeader = "X-Sesh-Route-Refused"

// StatusResponse is returned by GET /v1/status.
type StatusResponse struct {
	Schema        int    `json:"schema"`
	Machine       string `json:"machine"`
	PID           int    `json:"pid"`
	Version       string `json:"version"`
	StartedAtUnix int64  `json:"started_at_unix"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	DBPath        string `json:"db_path"`
	SocketPath    string `json:"socket_path"`
	SchemaVersion int    `json:"schema_version"`
	// Daemon IDENTITY (schema 20): the machine + tmux sockets + home this daemon
	// owns, so a client (the TUI) can learn them from the daemon instead of from
	// its own SESH_* env — making `sesh tui` work correctly even when launched
	// without the shell wrapper that exports those (e.g. a fast `zsh -fc` popup).
	TmuxSocket   string `json:"tmux_socket,omitempty"`
	MasterSocket string `json:"master_socket,omitempty"`
	Home         string `json:"home,omitempty"`
	// MeshCadence (schema 40) is the mesh sync's current pace, so a peer showing
	// "synced 45s ago" is diagnosable as deliberate idling rather than degraded
	// sync: "active" (recent mesh demand), "idle" (backed off to idle_interval),
	// "hooks-pinned" ([[hooks]] configured — never idles), or "always" (idling
	// disabled via idle_interval = "0s").
	MeshCadence string `json:"mesh_cadence,omitempty"`
}

// ErrorResponse is the uniform error body.
type ErrorResponse struct {
	Schema int    `json:"schema"`
	Error  string `json:"error"`
}

// --- hooks (PARITY_ROADMAP B1) ---

// HookInfo is one configured hook + its runtime mute state.
type HookInfo struct {
	Name    string `json:"name"`
	Event   string `json:"event"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Machine string `json:"machine,omitempty"`
	Tag     string `json:"tag,omitempty"`
	Command string `json:"command"`
	Muted   bool   `json:"muted"`
}

// HooksListResponse is GET /v1/hooks.
type HooksListResponse struct {
	Schema int        `json:"schema"`
	Hooks  []HookInfo `json:"hooks"`
}

// HookMuteRequest is POST /v1/hooks/mute (enable = muted false).
type HookMuteRequest struct {
	Name  string `json:"name"`
	Muted bool   `json:"muted"`
}

// HookTestRequest is POST /v1/hooks/test — run a hook synchronously with a
// synthetic (or a real thread's) event.
type HookTestRequest struct {
	Name     string `json:"name"`
	ThreadID string `json:"thread_id,omitempty"`
}

// HookTestResponse carries the synchronous run's combined output.
type HookTestResponse struct {
	Schema int    `json:"schema"`
	Name   string `json:"name"`
	Output string `json:"output"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

// TranscriptResponse is GET /v1/threads/transcript?id=&tail= — the OWNER-side
// read of a thread conversation's raw transcript lines + the last assistant
// reply (with its monotone count, the dedup marker).
type TranscriptResponse struct {
	Schema     int      `json:"schema"`
	ID         string   `json:"id"`
	Path       string   `json:"path"`
	Lines      []string `json:"lines"`
	LastReply  string   `json:"last_reply"`
	ReplyCount int      `json:"reply_count"`
}

// --- subscriptions (PARITY_ROADMAP C3) ---

// SubscribeRequest creates/removes a delivery edge: the subscribee's
// completed turns are sent into the subscriber thread.
type SubscribeRequest struct {
	Subscriber string `json:"subscriber"`
	Subscribee string `json:"subscribee"`
	AllowCycle bool   `json:"allow_cycle,omitempty"`
}

// SubscriptionInfo is one edge.
type SubscriptionInfo struct {
	Subscriber string `json:"subscriber"`
	Subscribee string `json:"subscribee"`
}

// SubscriptionsResponse is GET /v1/subscriptions[?id=].
type SubscriptionsResponse struct {
	Schema        int                `json:"schema"`
	Subscriptions []SubscriptionInfo `json:"subscriptions"`
}

// --- doctor (PARITY_ROADMAP E2) ---

// DoctorCheck is one diagnostic line. Status: "ok" | "warn" | "fail".
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// DoctorResponse is GET /v1/doctor — the DAEMON-side checks (the daemon's own
// environment is what runs agents/tmux, and it differs from the caller's
// shell — the deploy-env failure class).
type DoctorResponse struct {
	Schema int           `json:"schema"`
	Checks []DoctorCheck `json:"checks"`
}
