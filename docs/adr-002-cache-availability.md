# ADR-002: Cache the free-room search in Redis

Status: Accepted, 5 December 2026 (P08)

## Context
Every search asks PostgreSQL once per room. Measured in P08 (docs/cache-experiment.md): 1,000 searches for
12–14 Nov cost 2,000 database queries with our two rooms (average 4.4 ms, p95 4.9 ms on this laptop). With the
40 rooms of docs/capacity.md that is one query per room per search, 133 a second at the estimated peak.
A search answer changes only when someone books or cancels, yet it was computed again for every guest.
The booking rule (S2: no two confirmed reservations share a night of the same room) must never depend on an
old copy. S6 asks for at least 20% less work per 1,000 searches.

## Decision
Cache-aside in Redis 8 (service `cache` in docker-compose.yml) for GET /rooms/availability only.
- Key `availability:v{version}:{checkIn}:{checkOut}`; value the free room numbers in text order, such as `R7,R8`;
  TTL 30 seconds (`SET … EX 30`). Paging (limit, after) runs on the copy, so one copy serves every page.
- On a hit the endpoint builds the rooms from the room list it already has: no unit of work, no database connection.
  On a miss it runs `BookingService.find_free_rooms` against PostgreSQL and stores the copy.
- A successful booking (201) or cancel (204) raises `availability:version` (`INCR`) after the unit of work has
  saved the change, so every older copy becomes unreachable at once.
- POST /reservations and DELETE /reservations/{id} never read the cache: PostgreSQL is the source of truth.
  BookingService does not know the cache exists; it lives in hotel_booking/api_cache.py next to the API.

## Alternatives considered
- No cache: always fresh and simplest, but every search costs one query per room (2,000 per 1,000 searches here).
- TTL only: simple, but a search can show a booked room for up to 30 seconds. Seen in P08 Step 5: after Maya
  booked R7 the search still listed R7 until the copy expired 30 s after it was stored.
- Invalidation only (no TTL): fresh after every change, but one missed invalidation (a crash between the commit
  and the INCR, a change made directly in the database) keeps a wrong copy until Redis restarts.
- Deleting exactly the affected keys instead of a version: every stay that overlaps the booked nights would have
  to be found and deleted; one version number is simpler and cannot miss one.

## Consequences
+ 1,000 searches for the same stay cost 2 database queries instead of 2,000 (999 hits, 1 miss), and the average
  fell from 4.4 ms to 2.4 ms, p95 from 4.9 ms to 2.7 ms (docs/cache-experiment.md). Far more than S6's 20%.
+ If an invalidation is ever missed, the copy is wrong for at most 30 seconds.
+ A stale list can mislead a guest, never a booking: Omar still got 409 for R7 while the stale list showed it free.
- Every booking empties every cached search: in a busy sale (New Year, one hot key) the hit rate falls.
- Redis is one more program to run. The app starts only when `redis.ping()` answers. While Redis is down,
  searches get no answer (tried: `docker compose stop cache` → the next search answered 500 after about 4.7 s,
  `redis.exceptions.ConnectionError`), and a booking or cancel is saved in PostgreSQL but answers with an error,
  because the version cannot be raised. There is no fallback to PostgreSQL yet. After `docker compose start cache`
  redis-py reconnected by itself and the next search answered 200.
- Two misses at the same moment both ask PostgreSQL (no lock around filling the copy).
- The counters in GET /stats belong to one app instance; with several instances each counts only its own.

## Revisit when
Bookings, not searches, limit the app (P09), or the hit rate measured under load (P23) is much lower than in
docs/cache-experiment.md, or Redis being down must not stop searches (then add a fallback to PostgreSQL).
