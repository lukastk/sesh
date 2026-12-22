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

## Results: changed fields only (#30, commit e67b19a), live mesh, 2026-12-22

mymain owns 5182 threads, 7 to 10 of them busy during the measurements. All figures
are with gzip negotiated (#29).

Following mymain's delta feed once a second for 60 s, as a peer does (`measure.py feed`):

| | whole rows | changed fields only |
|---|---|---|
| JSON per changed row | 699 to 826 B | 104 to 111 B |
| gzip body per changed row | ~185 B | ~32 B |
| wire bytes per second, headers included | 1718 to 2224 B/s | 704 to 742 B/s |

About 390 B of every round is HTTP request and response headers, which this change
does not touch; that floor is what long-polling (#31) removes for quiet rounds.

The daemon's whole TCP traffic on its API port over 300 s (`measure.py conns`):

| | before | after the fleet-wide rollout |
|---|---|---|
| served to one actively syncing peer | 2513 B/s (macstudio) | 705 to 892 B/s (macbook, macstudio, pixel11) |
| of which responses | 2231 B/s | 470 to 590 B/s |
| mymain's own sync of each peer (quiet 1 Hz rounds) | 613 to 648 B/s | 513 to 620 B/s |
| total | 5529 B/s = 19.9 MB/hour, one peer syncing actively | 4685 B/s = 16.9 MB/hour, three peers syncing actively |

The totals are not like for like: how many peers sync at full pace depends on who has
a TUI or hooks running, and it was one peer before and three after. Per actively
syncing peer the cost fell about 3.2 times. The after total excludes one connection
from mymain to its own API (620 B/s, counted on both ends) that was not there before.
