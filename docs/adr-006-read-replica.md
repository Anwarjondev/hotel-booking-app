# ADR-006: reads that may be a moment old go to a replica

## Status
Accepted (P12)

## Context
The hotel app sends every read and every write to one PostgreSQL. Reads far outnumber writes: every
booking is preceded by searches, and every booking page is refreshed. Redis (ADR-002) already answers
repeated searches, but every cache miss and every booking page still reaches the one server the
bookings need. A second PostgreSQL that copies the first by streaming replication (a replica) can take
the reads - but it copies a moment later.

Measured on my laptop (docs/replica-lag.md, PostgreSQL 18 in Docker, both servers on one machine): the
replica was 0 bytes and about 2 ms behind when nothing was happening, and 17-30 MB behind straight after
a burst of 200 000 rows; it had the burst's last row 144-169 ms after the primary's COMMIT. Straight
after a burst `replay_lag` still showed an old, small figure, so `bytes_behind` is the number to watch.

With the replica's replay paused (Step 3), a guest who booked R101 and refreshed her booking page was
told `404 NotFound` by the replica, although the booking was committed on the primary. A guest who
books and refreshes within the lag sees the same thing, only for a shorter time.

## Decision
Writes, and every read inside a write, go to the primary in the request's transaction (the unit of
work from ADR-005): the pre-check, the idempotency key, the INSERT, the cancel's lookup.

Reads that may be a moment old go to the replica:
  - GET /rooms/availability, on a cache miss (a cache hit is answered by Redis, as since P08)
  - GET /reservations/{id}, the guest's booking page

Except for a guest who has just written. A booking (201) or a cancel (204) sets the cookie
`hotel-wrote-at` (milliseconds since 1970, Max-Age 5 s, HttpOnly, SameSite=lax); while it is younger
than 5 seconds, that client's two reads above go to the primary (`ReadYourWrites` in
hotel_booking/api_reads.py, window from `HOTEL_READ_YOUR_WRITES_SECONDS`). 5 s is about thirty times the
worst lag measured (169 ms) and over a thousand times the lag of a single booking.

The reads run outside any transaction (a `Session` that is closed, never committed). If the replica is
stopped, restarting or refusing connections - anything psycopg reports as an `OperationalError` - the
read is asked again on the primary. Every read that reached a database answers with
`Hotel-Read-From: primary` or `replica`.

The primary does not wait for the replica before it confirms a booking (asynchronous replication,
`sync_state = async`). The replica is the `replica` service in docker-compose.yml on host port 5433,
fed through the physical replication slot `replica` (at most 1 GB of log kept for it).

## Consequences
The replica takes every read except those of guests who wrote in the last five seconds. A guest always
sees her own booking and her own cancel on the device she made them from - shown live in Step 4: with
replay paused, her refresh with the cookie answered 200 from the primary, the same refresh without it
404 from the replica.

Someone else may see the hotel up to the replica's lag behind. A search that misses the cache straight
after a booking can read the replica before it has the booking and put that answer in the cache, where
it stays for the cache's 30 seconds (the booking raised the version *before* that search ran, so the
version does not help). The guest who acts on it is refused with 409 by the primary's exclusion
constraint (ADR-003), so the room is never sold twice - she is told late. That cached answer reaches the
guest who booked too: her search with the cookie still asks Redis first. Her booking page is never
cached, so it is always right.

The promise belongs to the device. Maya on her laptop has no cookie and reads the replica like anybody
else. Nothing on the server remembers her, so any number of app instances keep the promise.

Five seconds is a guess about the future: a replica that falls further behind than that (a long burst,
a replica catching up after a restart) breaks the promise again.

A stopped replica does not stop the app (Step 5, experiment 1): reads answered from the primary, a
booking answered 201 in 5 ms. After the replica comes back, each pooled connection to it is dead once:
the first read on it fails ("terminating connection due to administrator command") and is answered by
the primary, then the pool replaces it - seen live after the Step 5 restart.

A replica that takes the connection and then never answers - frozen, or behind a network that drops
packets silently - is not detected. Reads sent to it wait, and in Python, where waiting reads hold
threads the bookings also need, that can stall the bookings too. Limiting that wait is a timeout
(L06.1); P12 does not add one.

If the primary is lost, bookings the replica had not received yet are lost with it: the guest was told
they were made. A replica for reads does not protect bookings, and nothing promotes it automatically.

## Rejected
Every read on the primary: correct, and the replica does nothing - the reads keep competing with the
bookings for one server.

Waiting for the replica before confirming (`synchronous_commit = remote_apply` with
`synchronous_standby_names = '*'`): no read is ever stale, and on one laptop it cost little per commit
(median 2.41 ms instead of 1.96 ms; between two cities it adds a network round trip to every booking).
But every booking now needs a second machine: with the replica stopped (Step 5, experiment 2) Ali's
booking waited in `SyncRep` on its COMMIT, curl gave up after 10 s with no answer, and the booking was
saved anyway the moment the replica came back - P11's lost reply, made by our own configuration.

Remembering the guest's last write position (the LSN) and using the replica only once it has replayed
that far: precise, and no window to guess. It needs a query to the replica on every read
(`pg_last_wal_replay_lsn()`) and the position carried in the cookie; worth it when five seconds is too
long or too short to be safe.

A list of recent writers in the app's memory instead of a cookie: invisible to a second instance
(P09 runs two), and lost on restart.
