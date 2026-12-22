# 11 — mesh traffic measurement and mixed-version interop

Tools for measuring what mesh sync costs on a live rig, and for checking that two
different sesh builds replicate each other correctly. Used for lukastk/sesh#30
(changed fields only in deltas) and lukastk/sesh#31 (long-polling).

- `measure.py feed` follows one daemon's delta feed exactly as a syncing peer does
  (same request, gzip negotiated, one keep-alive connection) and reports the wire
  bytes per round, per changed row and per hour. `--partial` asks for changed
  fields only, `--wait 25s` long-polls. Read-only.
- `measure.py conns` samples the kernel's per-connection byte counters (`ss -ti`)
  for every connection on the daemon's API port, twice, and reports the difference
  per peer and direction: the daemon's whole mesh traffic, with nothing in the path.
- `interop.py <binary-A> <binary-B>` starts one isolated daemon per binary (own
  home, sockets and port; inherited `SESH_*` stripped), peers them over http, drives
  the same record changes on both and requires each side's replicated copy to equal
  the other's own snapshot after every step. Run it with an old and a new build.

Numbers recorded with these tools are in the commit messages and on the two issues.
