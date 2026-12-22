#!/usr/bin/env python3
"""Mixed-version mesh interop check with two REAL sesh binaries.

  interop.py <sesh-binary-A> <sesh-binary-B>

Starts one isolated daemon per binary (own SESH_HOME, tmux sockets and API port;
every inherited SESH_* variable is stripped, so the live rig is never touched),
registers each as the other's http peer, then drives the same changes on both —
new thread, rename, tag, flag on, flag off, delete — and after each step requires
that each daemon's replicated copy of the other equals the other's own snapshot,
field for field. Run it with an old and a new build to prove both directions of a
mixed-version fleet (old client <-> new server, new client <-> old server); the
order of the two arguments does not matter. Exits non-zero on any mismatch, and
prints what each daemon logged about the mesh.

  interop.py --latency <N> <sesh-binary-A> <sesh-binary-B>

additionally measures change-propagation latency in both directions: N renames
on one daemon, each timed until the other daemon's merged view shows it. The
daemons share a host, so the figure is the sync's own delay with no network in it.
"""
import http.client
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time


def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


class Node:
    def __init__(self, name, binary, root):
        self.name, self.bin = name, os.path.abspath(binary)
        self.home = os.path.join(root, name)
        os.makedirs(self.home)
        self.addr = f"127.0.0.1:{free_port()}"
        self.token = f"interop-{name}-{os.getpid()}"
        tag = f"interop{os.getpid()}{name}"
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("SESH_")}
        self.env.update({
            "SESH_HOME": self.home, "SESH_MACHINE": name,
            "SESH_TMUX_SOCKET": tag, "SESH_MASTER_SOCKET": tag + "m",
            "SESH_CODEX_HOME": os.path.join(self.home, "codex"),
            "SESH_API_ADDR": self.addr, "SESH_API_TOKEN": self.token,
        })

    def run(self, *args, check=True):
        p = subprocess.run([self.bin, *args], env=self.env, capture_output=True, text=True, timeout=60)
        if check and p.returncode != 0:
            raise SystemExit(f"[{self.name}] sesh {' '.join(args)} failed ({p.returncode}):\n{p.stdout}{p.stderr}")
        return p.stdout

    def own_rows(self):
        rows = [json.loads(line) for line in self.run("thread", "snapshot", "--json").splitlines() if line.strip()]
        return sorted(rows, key=lambda r: r["id"])

    def view_of(self, other):
        mesh = json.loads(self.run("mesh", "--json"))
        for mv in mesh["machines"]:
            if mv["machine"] == other.name:
                return mv["reachable"], sorted(mv["threads"] or [], key=lambda r: r["id"])
        return False, None


def converge(a, b, what):
    deadline = time.time() + 30
    why = ""
    while time.time() < deadline:
        ok = True
        for viewer, owner in ((a, b), (b, a)):
            reachable, seen = viewer.view_of(owner)
            want = owner.own_rows()
            if not reachable or seen != want:
                ok = False
                why = (f"{viewer.name}'s copy of {owner.name} differs after {what}:\n"
                       f"  has  {json.dumps(seen)}\n  want {json.dumps(want)}")
        if ok:
            print(f"ok: {what}")
            return
        time.sleep(0.3)
    raise SystemExit("MISMATCH: " + why)


class UnixHTTP(http.client.HTTPConnection):
    def __init__(self, path):
        super().__init__("unix")
        self.path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.connect(self.path)


def latency(a, b, rounds):
    """Change-propagation latency: rename a thread on the owner, time until the
    other daemon's /v1/mesh shows the new name. Read over the unix socket (no
    process spawn), every 5 ms; that reading is also the demand that keeps the
    sync at full pace."""
    for owner, viewer in ((a, b), (b, a)):
        tid = json.loads(owner.run("thread", "new", "--virtual", "--name", "latency-probe", "--json"))["id"]
        conn = UnixHTTP(os.path.join(viewer.home, "daemon.sock"))

        def seen():
            conn.request("GET", "/v1/mesh")
            mesh = json.loads(conn.getresponse().read())
            for mv in mesh["machines"]:
                if mv["machine"] == owner.name:
                    for th in mv["threads"] or []:
                        if th["id"] == tid:
                            return th["name"]
            return None

        deadline = time.time() + 30
        while seen() != "latency-probe":
            if time.time() > deadline:
                raise SystemExit(f"{viewer.name} never saw {owner.name}'s probe thread")
            time.sleep(0.05)
        lags = []
        for i in range(rounds):
            # Spread the changes over the sync tick, and leave time for a
            # long-polling viewer to be holding a request again.
            time.sleep(1.5 + (i % 7) * 0.13)
            name = f"probe-{i}"
            owner.run("thread", "rename", "--id", tid, "--name", name)
            t0 = time.monotonic()  # the rename is committed on the owner
            while seen() != name:
                if time.monotonic() - t0 > 10:
                    raise SystemExit(f"{viewer.name} never saw rename {i} on {owner.name}")
                time.sleep(0.005)
            lags.append(time.monotonic() - t0)
        lags.sort()
        print(f"latency, change on {owner.name} ({os.path.basename(owner.bin)}) seen by {viewer.name} "
              f"({os.path.basename(viewer.bin)}), {rounds} changes: "
              f"median {lags[len(lags) // 2] * 1000:.0f} ms, mean {sum(lags) / len(lags) * 1000:.0f} ms, "
              f"p90 {lags[int(len(lags) * 0.9)] * 1000:.0f} ms, max {lags[-1] * 1000:.0f} ms")


def main():
    rounds = 0
    if len(sys.argv) == 5 and sys.argv[1] == "--latency":
        rounds = int(sys.argv[2])
        del sys.argv[1:3]
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    root = tempfile.mkdtemp(prefix="sesh-interop-")
    a, b = Node("alpha", sys.argv[1], root), Node("beta", sys.argv[2], root)
    nodes = (a, b)
    try:
        for n in nodes:
            n.run("daemon", "start")
            print(f"{n.name}: {n.bin}  ->  {n.run('daemon', 'status').strip().splitlines()[0]}")
        for n, o in ((a, b), (b, a)):
            n.run("peer", "add", "--machine", o.name, "--ssh", "http-only.invalid", "--home", o.home,
                  "--binary", o.bin, "--tmux-socket", o.env["SESH_TMUX_SOCKET"],
                  "--api-addr", o.addr, "--api-token", o.token)
        ids = {}
        for n in nodes:
            for i in range(4):
                out = json.loads(n.run("thread", "new", "--virtual", "--name", f"{n.name}-{i}", "--json"))
                ids.setdefault(n.name, []).append(out["id"])
        converge(a, b, "seeding 4 threads on each side")
        steps = [
            ("rename", lambda n, i: n.run("thread", "rename", "--id", i, "--name", "renamed")),
            ("tag add", lambda n, i: n.run("thread", "tag", "--id", i, "--add", "wip", "--add", "x")),
            ("flag on", lambda n, i: n.run("thread", "flag", "--on", "--id", i)),
            ("flag off (a field back to its zero value)", lambda n, i: n.run("thread", "flag", "--off", "--id", i)),
            ("tag remove (a list back to empty)", lambda n, i: n.run("thread", "tag", "--id", i, "--remove", "wip", "--remove", "x")),
            ("rename to something else", lambda n, i: n.run("thread", "rename", "--id", i, "--name", "again")),
        ]
        for what, fn in steps:
            for n in nodes:
                fn(n, ids[n.name][0])
            converge(a, b, what)
        for n in nodes:
            out = json.loads(n.run("thread", "new", "--virtual", "--name", "late", "--json"))
            ids[n.name].append(out["id"])
        converge(a, b, "a new thread")
        for n in nodes:
            n.run("thread", "delete", "--id", ids[n.name][1])
        converge(a, b, "a deletion")
        # Several changes between two sync rounds.
        for n in nodes:
            for k in range(5):
                n.run("thread", "rename", "--id", ids[n.name][2], "--name", f"burst-{k}")
            n.run("thread", "flag", "--on", "--id", ids[n.name][3])
        converge(a, b, "a burst of changes")
        print("PASS: both directions replicate identically")
        if rounds:
            latency(a, b, rounds)
    finally:
        for n in nodes:
            n.run("daemon", "stop", check=False)
            log = os.path.join(n.home, "daemon.log")
            if os.path.exists(log):
                lines = [l for l in open(log, errors="replace") if "mesh" in l.lower()]
                print(f"--- {n.name} daemon log, mesh lines ({len(lines)}) ---")
                sys.stdout.writelines(lines[-10:])
        shutil.rmtree(root, ignore_errors=True)


if __name__ == "__main__":
    main()
