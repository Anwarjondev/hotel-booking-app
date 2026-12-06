# Cache experiment: the free-room search

PostgreSQL is the source of truth. Redis keeps copies of search answers for 30 seconds.

## Measurements

1,000 searches for 12–14 Nov, one after another, with the measurement tool
(`.venv/bin/python tools/measure.py`, one HTTP connection, app on http://localhost:5080,
PostgreSQL 18 in Docker on host port 15432). Times from this laptop (Linux, Python 3.14,
uvicorn); yours will differ.

| Run | Searches | Database queries | Cache hits | Average | p95 |
|---|---|---|---|---|---|
| No cache | 1,000 | 2,000 | 0 | 4.4 ms | 4.9 ms |
| Cache-aside, TTL 30 s | 1,000 | 2 | 999 | 2.4 ms | 2.7 ms |

S1 asks for p95 ≤ 1 second: both runs meet it here (4.9 ms and 2.7 ms), with two rooms and one user.
The cache removes 1,998 of 2,000 database queries and roughly halves the time per search; with 40 rooms
it would remove 39,960 of 40,000.

Output of the "No cache" run (the database held P07's R101 Cancelled and R102 Confirmed, so the answer was R8 only):

```
1000 searches for 2026-11-12 to 2026-11-14
Average: 4.4 ms
p95: 4.9 ms
Total: 4.4 s
GET /stats difference: {"searches":1000,"databaseQueries":2000,"cacheHits":0,"cacheMisses":0}
```

A second run right after it gave 4.3 ms average, 4.8 ms p95, 4.3 s total and the same counts.
One search costs exactly 2 database queries: `has_overlap` for R7 and for R8.

Output of the "Cache-aside, TTL 30 s" run, right after `docker compose exec cache redis-cli FLUSHALL` → `OK`:

```
1000 searches for 2026-11-12 to 2026-11-14
Average: 2.4 ms
p95: 2.7 ms
Total: 2.4 s
GET /stats difference: {"searches":1000,"databaseQueries":2,"cacheHits":999,"cacheMisses":1}
```

A second FLUSHALL + run gave 2.3 ms average, 2.6 ms p95, 2.3 s total and the same counts. Only the first
search missed (2 queries: R7 and R8); the other 999 came within the 30 seconds and stopped at Redis.
What is left of the 2.3–2.4 ms is mostly HTTP and FastAPI plus two Redis round trips (GET of the version, GET of the copy).

## Stale result (Step 5, before invalidation)

Started from an empty database and an empty cache: app stopped, `docker compose down -v`, `docker compose up -d`
(`select count(*) from reservations` → 0), app started again. Then the four requests with curl, all within
0.3 seconds of the first search:

```
GET /rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14
200 {"checkIn":"2026-11-12","checkOut":"2026-11-14","rooms":[{"number":"R7","type":"Standard"},{"number":"R8","type":"Deluxe"}],"next":null}

POST /reservations   {"guestName":"Maya","guestEmail":"maya@example.com","room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14"}
201 {"id":"R101","status":"Confirmed","notificationFailed":false}

GET /rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14
200 {"checkIn":"2026-11-12","checkOut":"2026-11-14","rooms":[{"number":"R7","type":"Standard"},{"number":"R8","type":"Deluxe"}],"next":null}

POST /reservations   {"guestName":"Omar","guestEmail":"omar@example.com","room":"R7","checkIn":"2026-11-13","checkOut":"2026-11-15"}
409 {"title":"Unavailable","status":409,"detail":"The room is booked for at least one night of this stay."}
```

1. Empty cache. Search 12–14 Nov: R7 and R8 (a miss: the answer "R7,R8" is cached for 30 s).
2. Maya books R7 for 12–14 Nov: 201 R101. PostgreSQL now has `R101 | R7 | 2026-11-12 | 2026-11-14 | Confirmed`;
   the copy in Redis is not touched.
3. Search again within 30 s: R7 and R8. **STALE**: R7 is booked. Redis still held
   `availability:v0:2026-11-12:2026-11-14` = `R7,R8` (TTL 25 s left five seconds later).
4. Omar asks for R7 for 13–15 Nov: 409 Unavailable. Booking reads PostgreSQL,
   not the cache, so the booking rule still holds: nobody is double-booked.

`GET /stats` afterwards: `{"searches":2,"databaseQueries":6,"cacheHits":1,"cacheMisses":1}`: the first search 2 queries,
Maya's booking 3 (has_overlap, count, save), Omar's 1 (has_overlap, then 409); the stale second search cost 0.

How long it stayed stale: the copy was stored at 17:54:01. A search at 17:54:30 was still a hit with R7 and R8;
at 17:54:33 `KEYS "availability:*"` was empty (the 30 s TTL had ended) and the search was a miss that answered
R8 only (`{"searches":4,"databaseQueries":8,"cacheHits":2,"cacheMisses":2}`). Without invalidation the TTL is the
only limit: the list can be wrong for up to 30 seconds after a booking.

## After invalidation (Step 6)

A successful POST /reservations (201) or DELETE /reservations/{id} (204) now runs `INCR availability:version`
after the unit of work has saved the change in PostgreSQL. 409, 400 and 404 change nothing and leave the version alone.

The same four requests, again from an empty database and cache (app stopped, `docker compose down -v`, `up -d`, app started):

```
GET /rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14
200 {"checkIn":"2026-11-12","checkOut":"2026-11-14","rooms":[{"number":"R7","type":"Standard"},{"number":"R8","type":"Deluxe"}],"next":null}

POST /reservations   {"guestName":"Maya","guestEmail":"maya@example.com","room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14"}
201 {"id":"R101","status":"Confirmed","notificationFailed":false}
                                                 (redis-cli GET availability:version → 1)
GET /rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14
200 {"checkIn":"2026-11-12","checkOut":"2026-11-14","rooms":[{"number":"R8","type":"Deluxe"}],"next":null}

POST /reservations   {"guestName":"Omar","guestEmail":"omar@example.com","room":"R7","checkIn":"2026-11-13","checkOut":"2026-11-15"}
409 {"title":"Unavailable","status":409,"detail":"The room is booked for at least one night of this stay."}
                                                 (redis-cli GET availability:version → still 1)
```

The third answer is now fresh: R8 only. Maya's booking raised the version to 1, so the second search built the key
`availability:v1:2026-11-12:2026-11-14`, missed, and asked PostgreSQL. `GET /stats` →
`{"searches":2,"databaseQueries":8,"cacheHits":0,"cacheMisses":2}`. `KEYS "availability:*"` right after showed
`availability:v0:…` (the old copy, unreachable, gone when its 30 s end), `availability:v1:…` and `availability:version`.

Tests: `test_the_second_search_is_answered_by_the_cache` and `test_a_booking_and_a_cancel_make_the_next_search_fresh`;
`python -m unittest` → `Ran 14 tests ... OK`, `lint-imports` → `Contracts: 3 kept, 0 broken.` (17 green).
With the POST invalidate line removed, the second test failed at its second search, exactly as expected:

```
FAIL: test_a_booking_and_a_cancel_make_the_next_search_fresh (test_api.ApiTests.test_a_booking_and_a_cancel_make_the_next_search_fresh)
AssertionError: '{"ch[60 chars]r":"R8","type":"Deluxe"}],"next":null}' != '{"ch[60 chars]r":"R7","type":"Standard"},{"number":"R8","typ[22 chars]ull}'
FAILED (failures=1)
```

The line was put back: 14 tests OK again.

## Hot key and the next bottleneck (Step 7)

The New Year search, measured the same way:

```
.venv/bin/python tools/measure.py 2026-12-31 2027-01-02
1000 searches for 2026-12-31 to 2027-01-02
Average: 2.3 ms
p95: 2.7 ms
Total: 2.3 s
GET /stats difference: {"searches":1000,"databaseQueries":2,"cacheHits":999,"cacheMisses":1}
```

`redis-cli KEYS "availability:*"` then listed one key per stay searched, all on version 1, plus the version itself
(and the unreachable v0 copy from Step 6, not yet expired):
`availability:v1:2026-12-31:2027-01-02`, `availability:v1:2026-11-12:2026-11-14`, `availability:v0:2026-11-12:2026-11-14`, `availability:version`.

Then one New Year booking (a copy of maya-r7.json with Nora, R8, 2026-12-31 → 2027-01-02) → `201 R102`,
one search for 31 Dec–2 Jan → R7 only, and `KEYS` again: `availability:v2:2026-12-31:2027-01-02` next to the old
`availability:v1:2026-12-31:2027-01-02`; `GET availability:version` → 2. The v1 copy is never read again and Redis
drops it when its 30 seconds are over.

- New Year: everyone searches 31 Dec–2 Jan, so one key answers almost every search:
  `availability:v{version}:2026-12-31:2027-01-02`. That is a hot key: even with Redis on several servers,
  one key lives on one of them, so that one server does most of the work. Fixes for later: a short copy
  inside each app instance, or several copies of the key.
- Every booking raises the version, so in a busy sale each booking throws that copy (and every other copy) away,
  and the next search asks PostgreSQL again. The busier the sale, the lower the hit rate.
- Searches now cost Redis, not PostgreSQL: 2 queries per 1,000 searches instead of 2,000. What is left for
  PostgreSQL is mostly POST /reservations: 3 questions per booking (has_overlap, count, save), and they must be
  exact. That is the next bottleneck. And two bookings for R7 at the same moment can still both pass the check
  (`main.py --race` still double-books): P09 fixes that in PostgreSQL.
