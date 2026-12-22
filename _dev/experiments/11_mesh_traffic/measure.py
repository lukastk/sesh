#!/usr/bin/env python3
"""Measure sesh mesh traffic on a live rig. Read-only: it only issues the same
GET /v1/snapshot requests a peer's mesh sync issues, and reads kernel TCP counters.

  feed  — follow one daemon's delta feed the way a syncing peer does and report
          the bytes each round costs on the wire (gzip as negotiated, headers
          included), split by how many thread rows changed.
  conns — sample the kernel's per-connection byte counters (`ss -ti`) for every
          connection to or from the daemon's TCP API port, twice, and report the
          difference per peer and direction: the daemon's total mesh traffic.

Examples:
  measure.py feed --addr 100.106.17.33:7878 --token-file ~/.sesh/api-token --seconds 60
  measure.py feed --machine macstudio --seconds 60 --partial
  measure.py feed --machine macstudio --seconds 300 --wait 25s
  measure.py conns --seconds 300

`--machine` reads the peer's address and token from $SESH_HOME/peers.json (default
~/.sesh). `--partial` asks for changed-fields-only rows (lukastk/sesh#30); `--wait`
long-polls (lukastk/sesh#31). A daemon that predates either simply ignores it.
"""
import argparse
import http.client
import json
import os
import re
import subprocess
import sys
import time
import urllib.parse
import zlib


def peer_target(machine):
    home = os.environ.get("SESH_HOME", os.path.expanduser("~/.sesh"))
    with open(os.path.join(home, "peers.json")) as f:
        reg = json.load(f)
    peers = reg.get("peers", reg)
    if machine not in peers:
        sys.exit(f"no peer {machine!r} in {home}/peers.json (have: {', '.join(sorted(peers))})")
    p = peers[machine]
    if not p.get("api_addr"):
        sys.exit(f"peer {machine!r} has no api_addr: the delta feed is http-only")
    token = p.get("api_token", "")
    if not token and p.get("api_token_file"):
        with open(os.path.expanduser(p["api_token_file"])) as f:
            token = f.read().strip()
    return p["api_addr"], token


class Feed:
    """One keep-alive connection, like the daemon's reused remote client."""

    def __init__(self, addr, token, timeout):
        self.addr, self.token, self.timeout = addr, token, timeout
        self.conn = None

    def get(self, query):
        path = "/v1/snapshot" + ("?" + urllib.parse.urlencode(query) if query else "")
        headers = {"Accept-Encoding": "gzip", "User-Agent": "Go-http-client/1.1"}
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        if self.conn is None:
            host, _, port = self.addr.rpartition(":")
            self.conn = http.client.HTTPConnection(host, int(port), timeout=self.timeout)
        t0 = time.monotonic()
        self.conn.request("GET", path, headers=headers)
        resp = self.conn.getresponse()
        raw = resp.read()
        dt = time.monotonic() - t0
        # Wire cost: request line + headers, response status line + headers, body
        # as transferred (still gzip-encoded when the server compressed it).
        req_bytes = len(f"GET {path} HTTP/1.1\r\nHost: {self.addr}\r\n") + sum(
            len(k) + len(v) + 4 for k, v in headers.items()) + 2
        resp_hdr = len(f"HTTP/1.1 {resp.status} {resp.reason}\r\n") + sum(
            len(k) + len(v) + 4 for k, v in resp.getheaders()) + 2
        if resp.status != 200:
            sys.exit(f"GET {path}: HTTP {resp.status}: {raw[:200]!r}")
        body = zlib.decompress(raw, 16 + zlib.MAX_WBITS) if resp.getheader("Content-Encoding") == "gzip" else raw
        return json.loads(body), req_bytes, resp_hdr, len(raw), len(body), dt, resp


def cmd_feed(a):
    if a.machine:
        addr, token = peer_target(a.machine)
    else:
        addr = a.addr
        token = open(os.path.expanduser(a.token_file)).read().strip() if a.token_file else ""
    wait_s = float(a.wait.rstrip("s")) if a.wait else 0.0
    feed = Feed(addr, token, timeout=wait_s + 30)

    full, rq, rh, wire, plain, dt, _ = feed.get({})
    cursor = full.get("generation", "")
    if not cursor:
        sys.exit("the daemon sent no delta cursor (pre-schema-41): nothing to follow")
    print(f"full snapshot: {len(full['threads'])} threads, {wire} B on the wire ({plain} B of JSON), {dt*1000:.0f} ms")

    lat = []
    rounds = []  # (changed_rows, wire_total, body_plain, seconds_held)
    feed_started = time.monotonic()
    long_poll = None
    end = time.monotonic() + a.seconds
    while time.monotonic() < end:
        started = time.monotonic()
        q = {"since": cursor}
        if a.partial:
            q["partial"] = "1"
        if a.wait:
            q["wait"] = a.wait
        snap, rq, rh, wire, plain, dt, resp = feed.get(q)
        if long_poll is None:
            long_poll = resp.getheader("X-Sesh-Long-Poll") is not None
        if not snap.get("delta"):
            print("  (cursor rejected: full resync)")
        cursor = snap.get("generation", cursor)
        changed = len(snap.get("threads") or []) + len(snap.get("patches") or [])
        got = time.time()
        for p in snap.get("patches") or []:
            v = (p.get("set") or {}).get("last_active_unix")
            if isinstance(v, int) and v > 0:
                lat.append(got - v)
        rounds.append((changed, rq + rh + wire, plain, dt))
        if a.verbose:
            print(f"  {changed} changed  {rq + rh + wire:6d} B wire  ({wire} B body, {plain} B json)  {dt*1000:6.0f} ms"
                  f"  full={len(snap.get('threads') or [])} patch={len(snap.get('patches') or [])}")
        # The syncer's pacing: two rounds never start less than one tick (1 s)
        # apart. Under polling that IS the cadence; under long-polling a round
        # held longer than that is followed by the next one at once.
        time.sleep(max(0.0, 1.0 - (time.monotonic() - started)))

    n = len(rounds)
    total = sum(r[1] for r in rounds)
    elapsed = time.monotonic() - feed_started
    busy = [r for r in rounds if r[0] > 0]
    quiet = [r for r in rounds if r[0] == 0]
    rows = sum(r[0] for r in busy)
    print(f"mode: partial={'yes' if a.partial else 'no'} wait={a.wait or 'no'}"
          f"{'' if not a.wait else ' (server long-polls)' if long_poll else ' (server ignores wait: 1 s cadence)'}")
    print(f"{n} rounds in {elapsed:.0f} s: {total} B total = {total / elapsed:.0f} B/s = {total * 3600 / elapsed / 1e6:.2f} MB/hour")
    if busy:
        print(f"  rounds with changes: {len(busy)}, {rows} changed rows, "
              f"{sum(r[1] for r in busy) / rows:.0f} B per changed row (headers included), "
              f"{sum(r[2] for r in busy) / rows:.0f} B of JSON per changed row")
    if quiet:
        print(f"  quiet rounds: {len(quiet)}, {sum(r[1] for r in quiet) / len(quiet):.0f} B each, "
              f"held {sum(r[3] for r in quiet) / len(quiet):.1f} s on average")
    if a.latency:
        # A busy thread's last_active_unix is the owner's clock second in which it
        # was last seen active, published by the owner's ~300 ms maintainer tick.
        # Receiving value N at local time t means the change took (t - N) to get
        # here, give or take the tick and the clock difference between machines.
        lags = sorted(lat)
        if lags:
            print(f"  delay from a busy thread's last_active_unix second to its arrival here, {len(lags)} samples: "
                  f"median {lags[len(lags) // 2]:.2f} s, p90 {lags[int(len(lags) * 0.9)]:.2f} s, max {lags[-1]:.2f} s")


SS_ADDR = re.compile(r"^\S+\s+\S+\s+(\S+):(\d+)\s+(\S+):(\d+)")


def ss_sample(port):
    out = subprocess.run(["ss", "-tinH", "state", "established", f"( sport = :{port} or dport = :{port} )"],
                         check=True, capture_output=True, text=True).stdout
    conns, key = {}, None
    for line in out.splitlines():
        m = SS_ADDR.match(line)
        if m:
            key = m.groups()
            continue
        if key is None:
            continue
        sent = re.search(r"bytes_sent:(\d+)", line)
        recv = re.search(r"bytes_received:(\d+)", line)
        conns[key] = (int(sent.group(1)) if sent else 0, int(recv.group(1)) if recv else 0)
        key = None
    return conns


def cmd_conns(a):
    port = str(a.port)
    names = {}
    for spec in a.name or []:
        ip, _, name = spec.partition("=")
        names[ip] = name
    first = ss_sample(port)
    time.sleep(a.seconds)
    second = ss_sample(port)
    per = {}  # (peer, direction) -> [sent, received, conns]
    for key, (s2, r2) in second.items():
        lip, lport, rip, rport = key
        s1, r1 = first.get(key, (0, 0))  # a connection opened mid-window counts from zero
        direction = "served to peer (their sync of us)" if lport == port else "our sync of peer"
        agg = per.setdefault((names.get(rip, rip), direction), [0, 0, 0])
        agg[0] += s2 - s1
        agg[1] += r2 - r1
        agg[2] += 1
    tot_s = tot_r = 0
    print(f"daemon TCP traffic on :{port} over {a.seconds} s (payload bytes, from `ss -ti`):")
    for (peer, direction), (s, r, n) in sorted(per.items()):
        tot_s += s
        tot_r += r
        print(f"  {peer:16s} {direction:34s} sent {s:9d} B  received {r:9d} B  ({(s + r) / a.seconds:8.0f} B/s, {n} conn)")
    tot = tot_s + tot_r
    print(f"  TOTAL sent {tot_s} B, received {tot_r} B = {tot / a.seconds:.0f} B/s = {tot * 3600 / a.seconds / 1e6:.2f} MB/hour")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)
    f = sub.add_parser("feed")
    f.add_argument("--machine", help="a peer from peers.json")
    f.add_argument("--addr", help="host:port of a daemon TCP API (instead of --machine)")
    f.add_argument("--token-file")
    f.add_argument("--seconds", type=int, default=30)
    f.add_argument("--partial", action="store_true")
    f.add_argument("--wait", help="long-poll wait, e.g. 25s")
    f.add_argument("--latency", action="store_true",
                   help="with --partial: report how long busy threads' activity takes to arrive")
    f.add_argument("--verbose", "-v", action="store_true")
    f.set_defaults(fn=cmd_feed)
    c = sub.add_parser("conns")
    c.add_argument("--seconds", type=int, default=60)
    c.add_argument("--port", type=int, default=7878)
    c.add_argument("--name", action="append", help="ip=name label, repeatable")
    c.set_defaults(fn=cmd_conns)
    a = ap.parse_args()
    if a.cmd == "feed" and not (a.machine or a.addr):
        ap.error("feed needs --machine or --addr")
    a.fn(a)


if __name__ == "__main__":
    main()
