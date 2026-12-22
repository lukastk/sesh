package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lukastk/sesh/internal/api"
)

// ThreadNew posts POST /v1/threads.
func (c *Client) ThreadNew(ctx context.Context, req api.NewThreadRequest) (api.ThreadResponse, error) {
	var out api.ThreadResponse
	return out, c.postJSON(ctx, "http://unix/v1/threads", req, &out)
}

// ThreadList fetches GET /v1/threads. includeArchived also returns parked
// threads; allMachines fans out across the mesh (this machine + every peer).
func (c *Client) ThreadList(ctx context.Context, includeArchived, allMachines bool) (api.ThreadListResponse, error) {
	var out api.ThreadListResponse
	q := []string{}
	if includeArchived {
		q = append(q, "archived=1")
	}
	if allMachines {
		q = append(q, "all-machines=1")
	}
	u := "http://unix/v1/threads"
	if len(q) > 0 {
		u += "?" + strings.Join(q, "&")
	}
	return out, c.getJSON(ctx, u, &out)
}

// ThreadNotify posts POST /v1/threads/notify (the per-thread gate).
func (c *Client) ThreadNotify(ctx context.Context, id string, on bool) error {
	return c.postJSON(ctx, "http://unix/v1/threads/notify", api.NotifyThreadRequest{ID: id, On: on}, nil)
}

// ThreadHold posts POST /v1/threads/hold, writing the thread's hold state: park it
// until onHoldUntilUnix, RELEASE it from ancestors' holds until releaseUntilUnix,
// or clear both (0, 0). The caller supplies absolute instants; the two are mutually
// exclusive and both non-zero is a loud 400. The reply reports the EFFECTIVE
// deadline after the write and names the ancestor that dominates it (if any) — the
// only way a caller can tell that a cleared thread is still parked from above.
func (c *Client) ThreadHold(ctx context.Context, id string, onHoldUntilUnix, releaseUntilUnix int64) (api.HoldThreadResponse, error) {
	var resp api.HoldThreadResponse
	err := c.postJSON(ctx, "http://unix/v1/threads/hold",
		api.HoldThreadRequest{ID: id, OnHoldUntilUnix: onHoldUntilUnix, ReleaseUntilUnix: releaseUntilUnix}, &resp)
	return resp, err
}

// ThreadReportState posts POST /v1/threads/report-state — an in-agent
// reporter's turn-lifecycle fact (schema 43, _dev/STATE_AUTHORITY.md).
func (c *Client) ThreadReportState(ctx context.Context, req api.ReportStateRequest) error {
	return c.postJSON(ctx, "http://unix/v1/threads/report-state", req, nil)
}

// ThreadFlag posts POST /v1/threads/flag (schema 44): on|off|disable|enable.
func (c *Client) ThreadFlag(ctx context.Context, id, action string) error {
	return c.postJSON(ctx, "http://unix/v1/threads/flag", api.FlagThreadRequest{ID: id, Action: action}, nil)
}

// ThreadWait performs ONE bounded server-owned wait (schema 43): the daemon
// polls its maintained state until the condition or timeoutMs (server-capped
// at 10s). Callers loop until their own deadline.
func (c *Client) ThreadWait(ctx context.Context, id, until string, timeoutMs int) (api.ThreadWaitResponse, error) {
	var out api.ThreadWaitResponse
	u := "http://unix/v1/threads/wait?id=" + url.QueryEscape(id) +
		"&until=" + url.QueryEscape(until) + "&timeout_ms=" + strconv.Itoa(timeoutMs)
	return out, c.getJSON(ctx, u, &out)
}

// ThreadReparent posts POST /v1/threads/reparent (” parent = make root).
func (c *Client) ThreadReparent(ctx context.Context, id, parent string) error {
	return c.postJSON(ctx, "http://unix/v1/threads/reparent", api.ReparentThreadRequest{ID: id, Parent: parent}, nil)
}

// ThreadPin posts POST /v1/threads/pin: pin/reposition the thread at order (a
// non-nil absolute fractional key) or, with a nil order, un-pin it. The caller
// computes the float from the merged cross-machine view.
func (c *Client) ThreadPin(ctx context.Context, id string, order *float64) error {
	return c.postJSON(ctx, "http://unix/v1/threads/pin", api.PinThreadRequest{ID: id, PinOrder: order}, nil)
}

// ThreadRename posts POST /v1/threads/rename.
func (c *Client) ThreadRename(ctx context.Context, id, name string) error {
	return c.postJSON(ctx, "http://unix/v1/threads/rename", api.RenameThreadRequest{ID: id, Name: name}, nil)
}

// ThreadTag posts POST /v1/threads/tag.
func (c *Client) ThreadTag(ctx context.Context, id string, add, remove []string) error {
	return c.postJSON(ctx, "http://unix/v1/threads/tag", api.TagThreadRequest{ID: id, Add: add, Remove: remove}, nil)
}

// ThreadArchive posts POST /v1/threads/archive, reporting how many of the
// thread's message schedules the archive carried with it. Archiving goes through
// the archive gate (schema 57): a flagged or still-running thread is refused.
func (c *Client) ThreadArchive(ctx context.Context, id string, archived bool) (api.ArchiveThreadResponse, error) {
	return c.ThreadArchiveForce(ctx, id, archived, false)
}

// ThreadArchiveForce is ThreadArchive with the gate overridden — for the callers
// that archive BY CONTRACT whatever state the thread is in (a schedule's
// --on-turn-end policy, `delegate`'s ephemeral worker) and for an explicit
// `thread archive --force`. force is ignored when archiving is false.
func (c *Client) ThreadArchiveForce(ctx context.Context, id string, archived, force bool) (api.ArchiveThreadResponse, error) {
	var out api.ArchiveThreadResponse
	err := c.postJSON(ctx, "http://unix/v1/threads/archive", api.ArchiveThreadRequest{ID: id, Archived: archived, Force: force}, &out)
	return out, err
}

// ThreadStop posts POST /v1/threads/stop (end the runtime, keep the record).
func (c *Client) ThreadStop(ctx context.Context, id string) error {
	return c.ThreadStopForce(ctx, id, false)
}

// ThreadStopForce is ThreadStop with the SHELL-thread override: killing a shell
// thread kills its whole tmux session, so one hosting other threads' agent panes
// refuses unless force is set.
func (c *Client) ThreadStopForce(ctx context.Context, id string, force bool) error {
	return c.postJSON(ctx, "http://unix/v1/threads/stop", api.StopThreadRequest{ID: id, Force: force}, nil)
}

// ThreadDelete posts POST /v1/threads/delete (drop the record). force drops a
// live thread's record anyway (orphaning its agent).
func (c *Client) ThreadDelete(ctx context.Context, id string, force bool) error {
	_, err := c.ThreadDeleteReport(ctx, id, force)
	return err
}

// ThreadDeleteReport is ThreadDelete returning the daemon's report (incl. the
// message schedules removed with the thread).
func (c *Client) ThreadDeleteReport(ctx context.Context, id string, force bool) (api.DeleteThreadResponse, error) {
	var out api.DeleteThreadResponse
	return out, c.postJSON(ctx, "http://unix/v1/threads/delete", api.DeleteThreadRequest{ID: id, Force: force}, &out)
}

// Snapshot fetches GET /v1/snapshot — this machine's threads with their live state,
// served from the daemon's background maintainer (an O(1) read, never a probe).
func (c *Client) Snapshot(ctx context.Context) (api.MachineSnapshot, error) {
	snap, _, _, err := c.SnapshotConditional(ctx, "", "")
	return snap, err
}

// SnapshotConditional fetches GET /v1/snapshot conditionally (issue #1):
//   - since (a cursor from a previous response's Generation) asks a schema-41
//     daemon for a DELTA — only the rows changed since that cursor (snap.Delta
//     true, snap.Removed for deletions). An older daemon ignores it and serves
//     the full payload (snap.Generation empty).
//   - etag (from a previous fetch's ETag) is sent as If-None-Match; a daemon
//     whose full payload is byte-unchanged answers 304 with no body
//     (notModified=true, zero snapshot). Pre-schema-40 daemons ignore it.
//
// Callers use one mode at a time: the mesh sync sends `since` once it holds a
// cursor, else `etag`.
func (c *Client) SnapshotConditional(ctx context.Context, etag, since string) (snap api.MachineSnapshot, newETag string, notModified bool, err error) {
	res, err := c.SnapshotWith(ctx, SnapshotOptions{ETag: etag, Since: since})
	return res.Snapshot, res.ETag, res.NotModified, err
}

// SnapshotOptions selects the conditional form of a GET /v1/snapshot.
type SnapshotOptions struct {
	// ETag and Since are the two conditional modes of SnapshotConditional.
	ETag  string
	Since string
	// Partial (with Since) tells a schema-78 daemon that this caller can apply
	// api.ThreadPatch: a thread it already holds then arrives in snap.Patches as
	// changed fields only, instead of as a whole row in snap.Threads. Set it
	// only when the caller merges patches onto the rows the cursor describes.
	// An older daemon ignores it and sends whole rows.
	Partial bool
	// Wait (with Since) long-polls a schema-79 daemon: when nothing changed
	// since the cursor it holds the request for up to Wait and answers as soon
	// as something does. Send it only to a daemon whose previous response had
	// SnapshotResult.LongPoll set; any other answers at once, every time. The
	// client must have no overall timeout shorter than the wait (NewRemoteHeld),
	// and ctx should allow Wait plus the time an answer takes to arrive.
	Wait time.Duration
	// IdleTimeout fails the call when NO byte arrives for this long: not the
	// response headers, not a heartbeat, not the body. A holding daemon sends
	// a byte every second, so silence means the daemon or the path to it is
	// gone, long before Wait is over. Zero disables it.
	IdleTimeout time.Duration
	// OnAlive is called each time bytes arrive while the request is held: the
	// daemon is reachable and has reported no change since the cursor as of
	// now. Called on the calling goroutine.
	OnAlive func()
}

// SnapshotResult is one GET /v1/snapshot answer.
type SnapshotResult struct {
	Snapshot    api.MachineSnapshot // zero when NotModified
	ETag        string
	NotModified bool
	// LongPoll reports that the daemon honours SnapshotOptions.Wait (it sent
	// api.LongPollHeader).
	LongPoll bool
}

// ErrSnapshotSilent is returned (wrapped) when SnapshotOptions.IdleTimeout
// expired: the daemon sent nothing for that long.
var ErrSnapshotSilent = errors.New("no bytes from the daemon")

// SnapshotWith is SnapshotConditional with every option spelled out.
func (c *Client) SnapshotWith(ctx context.Context, o SnapshotOptions) (SnapshotResult, error) {
	var res SnapshotResult
	q := url.Values{}
	if o.Since != "" {
		q.Set("since", o.Since)
		if o.Partial {
			q.Set("partial", "1")
		}
		if o.Wait > 0 {
			q.Set("wait", o.Wait.String())
		}
	}
	u := "http://unix/v1/snapshot"
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	// The idle watchdog: armed now, re-armed by every byte that arrives. When
	// it fires it cancels the request, which unblocks whichever read is waiting.
	var silent atomic.Bool
	alive := func() {}
	if o.IdleTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		watchdog := time.AfterFunc(o.IdleTimeout, func() {
			silent.Store(true)
			cancel()
		})
		defer watchdog.Stop()
		alive = func() { watchdog.Reset(o.IdleTimeout) }
	}
	fail := func(err error) (SnapshotResult, error) {
		if silent.Load() {
			return SnapshotResult{}, fmt.Errorf("client: snapshot: %w for %v", ErrSnapshotSilent, o.IdleTimeout)
		}
		return SnapshotResult{}, err
	}
	req, err := c.req(ctx, http.MethodGet, u, nil)
	if err != nil {
		return res, err
	}
	if o.ETag != "" {
		req.Header.Set("If-None-Match", o.ETag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	alive() // the headers arrived
	res.LongPoll = resp.Header.Get(api.LongPollHeader) != ""
	switch resp.StatusCode {
	case http.StatusNotModified:
		res.ETag, res.NotModified = o.ETag, true
		return res, nil
	case http.StatusOK:
		body := io.Reader(resp.Body)
		if o.IdleTimeout > 0 || o.OnAlive != nil {
			body = &aliveReader{r: resp.Body, alive: func() {
				alive()
				if o.OnAlive != nil {
					o.OnAlive()
				}
			}}
		}
		if err := json.NewDecoder(body).Decode(&res.Snapshot); err != nil {
			return fail(err)
		}
		res.ETag = resp.Header.Get("ETag")
		return res, nil
	default:
		return res, fmt.Errorf("client: snapshot returned %d", resp.StatusCode)
	}
}

// aliveReader reports every read that delivered bytes.
type aliveReader struct {
	r     io.Reader
	alive func()
}

func (a *aliveReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.alive()
	}
	return n, err
}

// Mesh fetches GET /v1/mesh — the merged cross-machine view (this machine's live
// snapshot + every cached peer, with staleness), read locally from the cache.
func (c *Client) Mesh(ctx context.Context) (api.MeshSnapshot, error) {
	var out api.MeshSnapshot
	return out, c.getJSON(ctx, "http://unix/v1/mesh", &out)
}

// MeshNudge posts POST /v1/mesh/nudge (schema 45): ask the LOCAL daemon to
// re-sync its cached snapshot of `machine` immediately — called after a routed
// write to that peer so the change shows in local reads in ~an RTT.
func (c *Client) MeshNudge(ctx context.Context, machine string) error {
	var out map[string]any
	return c.postJSON(ctx, "http://unix/v1/mesh/nudge", api.MeshNudgeRequest{Machine: machine}, &out)
}

// TurnIdentity asks GET /v1/threads/turn-identity?pid=N (schema 50): is this
// process running inside a headless turn the daemon launched, and if so for
// which thread? See api.TurnIdentityResponse.
//
// Call it on the LOCAL daemon only. The turn registry is a local fact — a peer
// asked about our pid would be answering about its own process table, which is
// exactly the confident-but-wrong shape the identity model exists to prevent.
func (c *Client) TurnIdentity(ctx context.Context, pid int) (api.TurnIdentityResponse, error) {
	var out api.TurnIdentityResponse
	return out, c.getJSON(ctx, "http://unix/v1/threads/turn-identity?pid="+strconv.Itoa(pid), &out)
}

// ThreadGrid fetches GET /v1/threads/grid — every thread with live status.
func (c *Client) ThreadGrid(ctx context.Context, includeArchived, allMachines bool) (api.ThreadGridResponse, error) {
	var out api.ThreadGridResponse
	q := []string{}
	if includeArchived {
		q = append(q, "archived=1")
	}
	if allMachines {
		q = append(q, "all-machines=1")
	}
	u := "http://unix/v1/threads/grid"
	if len(q) > 0 {
		u += "?" + strings.Join(q, "&")
	}
	return out, c.getJSON(ctx, u, &out)
}

// ThreadResume posts POST /v1/threads/resume (revive a dead headed thread). force
// releases a claude background session holding the conversation — see ThreadHeadful.
func (c *Client) ThreadResume(ctx context.Context, id string, force bool) (api.ReviveThreadResponse, error) {
	var out api.ReviveThreadResponse
	if err := c.postJSON(ctx, "http://unix/v1/threads/resume", api.ThreadResumeRequest{ID: id, Force: force}, &out); err != nil {
		return out, err
	}
	return out, guardForceHonoured(out, force)
}

// ThreadHeadful posts POST /v1/threads/headful (promote a live headless thread into a
// headed tmux pane). force runs `claude stop <id>` on a background session that owns
// the thread's conversation before reviving (schema 52).
func (c *Client) ThreadHeadful(ctx context.Context, id string, force bool) (api.ReviveThreadResponse, error) {
	var out api.ReviveThreadResponse
	if err := c.postJSON(ctx, "http://unix/v1/threads/headful", api.ThreadHeadfulRequest{ID: id, Force: force}, &out); err != nil {
		return out, err
	}
	return out, guardForceHonoured(out, force)
}

// guardForceHonoured refuses LOUDLY when --force was asked of a daemon that predates
// it. A pre-52 daemon ignores the unknown `force` field and revives normally, so
// without this the CLI would report a successful revive for a call whose whole point
// (release the hold) was silently dropped — the plausible-but-wrong class. The revive
// itself either already succeeded (nothing was held: harmless) or failed with the
// daemon's own error, so this only ever converts a MISLEADING success into a clear
// instruction.
func guardForceHonoured(out api.ReviveThreadResponse, force bool) error {
	if force && out.Schema < 52 {
		return fmt.Errorf(
			"--force needs a daemon at api schema 52 or later; this one reports %d, so it IGNORED the flag "+
				"(any claude background session holding the conversation is still held). "+
				"Restart that machine's daemon through its service manager (e.g. `supervisorctl restart sesh-daemon`) after deploying the new binary",
			out.Schema)
	}
	return nil
}

// ThreadRealize posts POST /v1/threads/realize (convert a VIRTUAL grouping
// thread in place into a real, never-started headless thread).
func (c *Client) ThreadRealize(ctx context.Context, req api.RealizeThreadRequest) (api.ThreadResponse, error) {
	var out api.ThreadResponse
	return out, c.postJSON(ctx, "http://unix/v1/threads/realize", req, &out)
}

// ThreadPane fetches GET /v1/threads/pane?id= (thread.resolve-pane).
func (c *Client) ThreadPane(ctx context.Context, id string) (api.ResolvePaneResponse, error) {
	var out api.ResolvePaneResponse
	return out, c.getJSON(ctx, "http://unix/v1/threads/pane?id="+url.QueryEscape(id), &out)
}

// ThreadCapture fetches GET /v1/threads/capture?id=&lines= — the live text of a
// thread's tmux pane. lines==0 captures only the visible area; lines>0 captures the
// last N lines (including scrollback). Backs `sesh thread capture`.
func (c *Client) ThreadCapture(ctx context.Context, id string, lines int) (api.ThreadCaptureResponse, error) {
	var out api.ThreadCaptureResponse
	u := "http://unix/v1/threads/capture?id=" + url.QueryEscape(id)
	if lines > 0 {
		u += "&lines=" + strconv.Itoa(lines)
	}
	return out, c.getJSON(ctx, u, &out)
}

// ThreadStatus fetches GET /v1/threads/status?id= (thread.runtime-state).
func (c *Client) ThreadStatus(ctx context.Context, id string) (api.ThreadStatusResponse, error) {
	var out api.ThreadStatusResponse
	return out, c.getJSON(ctx, "http://unix/v1/threads/status?id="+url.QueryEscape(id), &out)
}

// ThreadSend posts POST /v1/threads/send (headful send into the live pane).
func (c *Client) ThreadSend(ctx context.Context, id, text string) error {
	return c.postJSON(ctx, "http://unix/v1/threads/send", api.ThreadSendRequest{ID: id, Text: text}, nil)
}

// ThreadSendTo is ThreadSend addressing a SPECIFIC pane of a shell thread's
// session (pane id, or a window index meaning that window's active pane). Empty
// pane + nil window is the session's active pane.
func (c *Client) ThreadSendTo(ctx context.Context, id, text, pane string, window *int) error {
	return c.postJSON(ctx, "http://unix/v1/threads/send",
		api.ThreadSendRequest{ID: id, Text: text, Pane: pane, Window: window}, nil)
}

// ThreadSendWith posts POST /v1/threads/send with the full request (the typing
// guard fields) and returns the daemon's decision: sent, deferred (held by the
// daemon), or typing (wait mode's budget spent, nothing queued).
func (c *Client) ThreadSendWith(ctx context.Context, req api.ThreadSendRequest) (api.ThreadSendResponse, error) {
	var out api.ThreadSendResponse
	return out, c.postJSON(ctx, "http://unix/v1/threads/send", req, &out)
}

// ThreadSendHeadless posts POST /v1/threads/send-headless (deliver a turn to a
// headless thread; runs in the background).
func (c *Client) ThreadSendHeadless(ctx context.Context, id, text string) error {
	return c.postJSON(ctx, "http://unix/v1/threads/send-headless", api.ThreadSendRequest{ID: id, Text: text}, nil)
}

// ThreadSendHeadlessMode is ThreadSendHeadless with a [spawn]-mode override
// for the turn (” = the config default).
func (c *Client) ThreadSendHeadlessMode(ctx context.Context, id, text, mode string) error {
	return c.postJSON(ctx, "http://unix/v1/threads/send-headless", api.ThreadSendRequest{ID: id, Text: text, Mode: mode}, nil)
}

// ThreadSendHeadlessModel is ThreadSendHeadless with a per-turn model override
// (” = the thread's pinned model / the agent default).
func (c *Client) ThreadSendHeadlessModel(ctx context.Context, id, text, model string) error {
	return c.postJSON(ctx, "http://unix/v1/threads/send-headless", api.ThreadSendRequest{ID: id, Text: text, Model: model}, nil)
}

// ThreadHeadlessReply fetches GET /v1/threads/headless-reply?id=.
func (c *Client) ThreadHeadlessReply(ctx context.Context, id string) (api.HeadlessReplyResponse, error) {
	var out api.HeadlessReplyResponse
	return out, c.getJSON(ctx, "http://unix/v1/threads/headless-reply?id="+url.QueryEscape(id), &out)
}

// ThreadTranscript fetches GET /v1/threads/transcript?id=&tail= (tail < 0 =
// the whole transcript).
func (c *Client) ThreadTranscript(ctx context.Context, id string, tail int) (api.TranscriptResponse, error) {
	var out api.TranscriptResponse
	url := "http://unix/v1/threads/transcript?id=" + id
	if tail >= 0 {
		url += "&tail=" + strconv.Itoa(tail)
	}
	return out, c.getJSON(ctx, url, &out)
}

// ThreadAdopt posts POST /v1/threads/adopt. With a pane it adopts a live agent
// (sessionID, when non-empty, asserts its conversation id, bypassing
// auto-detection). With an empty pane it is a HEADLESS adopt: sessionID +
// agentKind are required and register an existing, not-running conversation as a
// durable headless thread in cwd.
func (c *Client) ThreadAdopt(ctx context.Context, pane, name, sessionID, agentKind, cwd string) (api.ThreadResponse, error) {
	var out api.ThreadResponse
	return out, c.postJSON(ctx, "http://unix/v1/threads/adopt", api.AdoptThreadRequest{Pane: pane, Name: name, SessionID: sessionID, AgentKind: agentKind, Cwd: cwd}, &out)
}

// ThreadMeta posts POST /v1/threads/meta (” value deletes the key).
func (c *Client) ThreadMeta(ctx context.Context, id, key, value string) (api.ThreadResponse, error) {
	var out api.ThreadResponse
	return out, c.postJSON(ctx, "http://unix/v1/threads/meta", api.MetaThreadRequest{ID: id, Key: key, Value: value}, &out)
}

// ThreadImport posts POST /v1/threads/import (raw record insert; v1 migration).
func (c *Client) ThreadImport(ctx context.Context, th api.Thread) error {
	return c.postJSON(ctx, "http://unix/v1/threads/import", th, nil)
}

// --- schedules (schema 49) ---

// ScheduleCreate posts POST /v1/schedules.
func (c *Client) ScheduleCreate(ctx context.Context, req api.CreateScheduleRequest) (api.ScheduleResponse, error) {
	var out api.ScheduleResponse
	return out, c.postJSON(ctx, "http://unix/v1/schedules", req, &out)
}

// SchedulesPrune posts POST /v1/schedules/prune — the only call that DELETES
// schedule records, and only ever because someone asked for it.
func (c *Client) SchedulesPrune(ctx context.Context, req api.PruneSchedulesRequest) (api.PruneSchedulesResponse, error) {
	var out api.PruneSchedulesResponse
	err := c.postJSON(ctx, "http://unix/v1/schedules/prune", req, &out)
	return out, err
}

// SchedulesList fetches GET /v1/schedules (thread filters to one target;
// allMachines fans out; states is a comma-separated lifecycle filter, empty =
// the live set).
func (c *Client) SchedulesList(ctx context.Context, thread string, allMachines bool, states string) (api.SchedulesResponse, error) {
	u := "http://unix/v1/schedules?thread=" + url.QueryEscape(thread)
	if allMachines {
		u += "&all-machines=1"
	}
	if states != "" {
		u += "&states=" + url.QueryEscape(states)
	}
	var out api.SchedulesResponse
	return out, c.getJSON(ctx, u, &out)
}

// ScheduleGet fetches GET /v1/schedules/get?id= (full id, unique prefix, or name).
func (c *Client) ScheduleGet(ctx context.Context, ref string) (api.ScheduleResponse, error) {
	var out api.ScheduleResponse
	return out, c.getJSON(ctx, "http://unix/v1/schedules/get?id="+url.QueryEscape(ref), &out)
}

// ScheduleUpdate posts POST /v1/schedules/update.
func (c *Client) ScheduleUpdate(ctx context.Context, req api.UpdateScheduleRequest) (api.ScheduleResponse, error) {
	var out api.ScheduleResponse
	return out, c.postJSON(ctx, "http://unix/v1/schedules/update", req, &out)
}

// ScheduleRemove posts POST /v1/schedules/remove.
func (c *Client) ScheduleRemove(ctx context.Context, ref string) error {
	return c.postJSON(ctx, "http://unix/v1/schedules/remove", api.ScheduleIDRequest{ID: ref}, nil)
}

// ScheduleRunNow posts POST /v1/schedules/run-now and returns the run's outcome.
func (c *Client) ScheduleRunNow(ctx context.Context, ref string, force bool) (api.ScheduleRunNowResponse, error) {
	var out api.ScheduleRunNowResponse
	return out, c.postJSON(ctx, "http://unix/v1/schedules/run-now", api.ScheduleIDRequest{ID: ref, Force: force}, &out)
}

// ScheduleRuns fetches GET /v1/schedules/runs?id=&limit=.
func (c *Client) ScheduleRuns(ctx context.Context, ref string, limit int) (api.ScheduleRunsResponse, error) {
	var out api.ScheduleRunsResponse
	return out, c.getJSON(ctx, "http://unix/v1/schedules/runs?id="+url.QueryEscape(ref)+"&limit="+strconv.Itoa(limit), &out)
}

// ThreadQueue reads GET /v1/threads/queue (schema 75): a headless thread's queued
// messages, oldest first, and whether its turn is in flight.
func (c *Client) ThreadQueue(ctx context.Context, id string) (api.ThreadQueueResponse, error) {
	var out api.ThreadQueueResponse
	return out, c.getJSON(ctx, "http://unix/v1/threads/queue?id="+url.QueryEscape(id), &out)
}

// ThreadQueueDrop posts POST /v1/threads/queue/drop: removes one queued message
// without delivering it.
func (c *Client) ThreadQueueDrop(ctx context.Context, id string, seq int64) error {
	return c.postJSON(ctx, "http://unix/v1/threads/queue/drop", api.ThreadQueueDropRequest{ID: id, Seq: seq}, nil)
}

// ThreadQueueDropUndelivered removes a failed pane paste (schema 77) without
// delivering it.
func (c *Client) ThreadQueueDropUndelivered(ctx context.Context, id string, seq int64) error {
	return c.postJSON(ctx, "http://unix/v1/threads/queue/drop", api.ThreadQueueDropRequest{ID: id, Seq: seq, Undelivered: true}, nil)
}

// ThreadQueueResend posts POST /v1/threads/queue/resend (schema 77): deliver a
// failed pane paste again through the held-delivery path.
func (c *Client) ThreadQueueResend(ctx context.Context, id string, seq int64) (api.ThreadSendResponse, error) {
	var out api.ThreadSendResponse
	return out, c.postJSON(ctx, "http://unix/v1/threads/queue/resend", api.ThreadQueueResendRequest{ID: id, Seq: seq}, &out)
}
