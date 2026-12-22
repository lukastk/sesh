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

## Results: long-polling (#31, commit 1963b81), 2026-12-22

Change-propagation latency, two isolated daemons on one host (`interop.py --latency 20`):
20 renames per direction, each timed from the rename returning on the owner until the
other daemon's `/v1/mesh` shows it, read every 5 ms.

| | median | p90 | max |
|---|---|---|---|
| polling (schema 78 on both sides) | 710 to 839 ms | 1100 ms | 1232 ms |
| new build against a schema-78 peer (falls back to polling) | 701 to 709 ms | 1099 ms | 1102 ms |
| long-polling (schema 79 on both sides) | 158 to 162 ms | 271 to 289 ms | 290 ms |

What is left under long-polling is the owner's own 300 ms maintainer tick.

One quiet peer on the live mesh (macstudio, 68 threads, nothing changing), followed as a
syncing peer does (`measure.py feed`, gzip negotiated):

| | polling | long-polling (`--wait 25s`) |
|---|---|---|
| exchanges | one per second, 501 to 511 B each | one per 25 s, 725 B each |
| bytes per second | 505 B/s | 29 B/s |
| bytes per hour | 1.8 MB | 0.10 MB |

The 725 B exchange contains 25 one-byte heartbeats. `measure.py feed` does not count the
chunk framing around each heartbeat; the kernel counters below do.

mymain's daemon traffic on its API port over 300 s (`measure.py conns`), every machine on
the same build:

| | before (schema 78 fleet) | after (schema 79 fleet) |
|---|---|---|
| mymain's sync of one quiet peer | 614 to 650 B/s (2.2 to 2.3 MB/hour) | 34 to 39 B/s (0.12 to 0.14 MB/hour) |
| served to a peer that is idling | 12 to 15 B/s | 13 B/s |
| served to a peer syncing at full pace | 897 B/s | 784 B/s |
| total | 3096 B/s = 11.1 MB/hour | 815 B/s = 2.9 MB/hour |

mymain itself is never quiet (7 to 10 busy threads, each changing once a second), so a peer
that syncs it at full pace is answered about once a second either way: that row is what
changed fields only (#30) reduced, and long-polling leaves it where it was. The "after"
total includes about a minute in which three peers synced mymain at full pace.

Before either change the same total was 5529 B/s = 19.9 MB/hour.

A daemon restart with requests held: supervisord stopped mymain's daemon in 0.2 s (exit
status 0) while peers were long-polling it.
