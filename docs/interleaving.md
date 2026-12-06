# The interleaving that double-books R7

## What I ran

`tools/race_http.py` sends two `POST /reservations` for room R7, 2026-11-12 to
2026-11-14, at the same moment: one for Maya, one for Omar (Omar 500 ms after
Maya). The app ran with `HOTEL_SLOW_STEP=1` (one second between the check and the
save), against PostgreSQL on port 15432, after the R7 rows were deleted and the
id sequence was set back to 101.

```
Two bookings for R7, 2026-11-12 to 2026-11-14, sent at the same moment.

Maya -> 201 Created   {"id":"R101","status":"Confirmed","notificationFailed":false}
Omar -> 201 Created   {"id":"R102","status":"Confirmed","notificationFailed":false}

Confirmed reservations for R7 on 12-14 Nov: 2
DOUBLE BOOKED: the room has two confirmed reservations for the same nights.
```

## The interleaving, statement by statement

Taken from my own run: PostgreSQL logged every statement for the race
(`ALTER SYSTEM SET log_statement = 'all'`, reset afterwards). Maya's request was
backend 126, Omar's backend 127. Times are 2026-12-05 13:01, seconds.

| # | Time | Maya's request | Omar's request | What the database holds |
|---|---|---|---|---|
| 1 | 23.125 | `BEGIN` | | no confirmed reservation for R7 |
| 2 | 23.126 | `SELECT EXISTS (... room = 'R7' AND status = 'Confirmed' AND overlap)` -> false | | unchanged |
| 3 | 23.627 | | `BEGIN` | unchanged |
| 4 | 23.628 | | `SELECT EXISTS (...)` -> false | unchanged: Maya has inserted nothing yet |
| 5 | 24.128 - 24.130 | `SELECT nextval('reservation_ids')` -> 101, `INSERT R101` | | R101 exists, uncommitted and invisible to Omar |
| 6 | 24.130 | `COMMIT` | | R101 is now visible to everyone |
| 7 | 24.629 - 24.631 | | `SELECT nextval(...)` -> 102, `INSERT R102` | both rows exist; nothing in the table forbids the second |
| 8 | 24.632 | | `COMMIT` | R101 and R102 are both Confirmed for the same nights |

Both requests read "no clash", and both were telling the truth when they read
it. The gap between row 2 and row 5 (and between row 4 and row 7) is the whole
bug: the check and the save are two separate statements, and another
transaction fits between them.

In my run Maya even committed (row 6) before Omar inserted (row 7). That did not
help Omar: his decision was made at row 4, on what was true at row 4, and nothing
re-checks it. The order of the two commits does not matter; only the order of the
checks and the inserts does.

## Which anomaly this is

Write skew. Each transaction reads a set of rows (the confirmed reservations
that overlap the stay), finds it empty, and then **inserts a different row**.
There is no lost update, because neither transaction overwrites the other's
row.

Repeatable Read does not stop it: Repeatable Read guarantees that a row you read
does not change under you, and no row that either transaction read changed.
Serializable does stop it, by detecting the dangerous read-write pattern and
aborting one transaction with a serialization failure.

## The invariant this breaks

> A room never has two Confirmed reservations covering the same night.

## Why locking the reservation rows cannot fix it

`SELECT ... FOR UPDATE` on the overlapping reservations locks the rows the query
returns, and at row 2 and row 4 the query returns **none**. You cannot lock a row
that does not exist yet, so both requests would go straight on to insert. That is
why write skew is its own anomaly, and why Step 5 locks a guard row instead.

## The four repairs, and what each one cost

| Repair | Did it stop the double booking? | What it cost, measured |
|---|---|---|
| In-process lock | With one instance, yes. With two, no. | Nothing, and it is worth nothing once there are two processes. One `threading.Lock` in the list store, held for one overlap check and one append: `python main.py --race` went from "Double booking!" to "Only one guest has R7." Two instances (5080 and 5081) on one PostgreSQL: both 201, R101 and R102 both Confirmed (Step 4 below). |
| `SELECT ... FOR UPDATE` on a guard row | Yes | Omar waited **0.91 seconds** at his `FOR UPDATE` for a room he was never going to get (and 0.70 s in the plain-psql repeat, where B started 0.3 s after A). Every booking for a room queues behind the one in front, for as long as that transaction lasts. |
| Optimistic version checking | Yes | **Nobody waited.** Both sessions read `version = 0` without a lock (no statement took longer than 1.9 ms); the loser's `UPDATE ... WHERE version = 0` matched 0 rows, so it rolled back and did its work a second time (Maya: 2 attempts, Omar: 1). Cheap when clashes are rare, wasteful when they are common. |
| Exclusion constraint | Yes - with one instance and with two | Only covers a rule that fits inside one table; the refusal arrives as a constraint violation (SQLSTATE 23P01) the app must turn into a readable 409; and it could not be switched on until the rows that already broke it were cleaned up (R102 cancelled). Every reservation write also maintains a GiST index. |

A rule that several processes must obey has to live in the thing they all share:
the database. A lock lives in one process's memory, and a second process has its
own.

## Step 4: two instances, one database

Instance 1 on http://localhost:5080 and instance 2 on http://localhost:5081
(`HOTEL_PORT=5081`), both with `HOTEL_SLOW_STEP=1`, both on PostgreSQL port 15432
and Redis port 16379. Both answered `GET /stats` with
`{"searches":0,"databaseQueries":0,"cacheHits":0,"cacheMisses":0}`. Then
`python tools/race_http.py http://localhost:5081`:

```
Two bookings for R7, 2026-11-12 to 2026-11-14, sent at the same moment.
Maya -> http://localhost:5080   Omar -> http://localhost:5081

Maya -> 201 Created   {"id":"R101","status":"Confirmed","notificationFailed":false}
Omar -> 201 Created   {"id":"R102","status":"Confirmed","notificationFailed":false}

Confirmed reservations for R7 on 12-14 Nov: 2
DOUBLE BOOKED: the room has two confirmed reservations for the same nights.
```

psql afterwards: R101 and R102, both R7, 2026-11-12 to 2026-11-14, Confirmed
(2 rows). Not one line of code changed between Step 3 and Step 4. On this path
the lock was never involved anyway: the API uses the PostgreSQL store, where
nothing enforces the rule.

## Step 5: SELECT ... FOR UPDATE on a guard row

The guard table, created in psql (Reservations owns it; it never writes the
rooms table, which belongs to Rooms):

```sql
CREATE TABLE room_booking_guard (
    room    text PRIMARY KEY,
    version integer NOT NULL DEFAULT 0
);
INSERT INTO room_booking_guard (room) VALUES ('R7'), ('R8');
```

Terminal A (Maya) and terminal B (Omar) ran the lesson's SQL as two PostgreSQL
sessions, driven by a small timing script so the times are exact: A took the
R7 guard row `FOR UPDATE`, ran the overlap check, held the transaction open for
one second, inserted R101 and committed; B started 0.1 s after A. A third
session looked at `pg_stat_activity` while B was stuck.

```
 0.02s  Maya   BEGIN
 0.02s  Maya   SELECT ... FOR UPDATE returned, so Maya holds the lock on R7
 0.02s  Maya   overlap check sees 0
 0.12s  Omar   BEGIN
 0.12s  Omar   SELECT ... FOR UPDATE  ... waiting ...
 0.62s  psql   pg_stat_activity at 0.5 s: [(189, 'Lock', 'transactionid', "SELECT version FROM room_booking_guard WHERE room = 'R7' FOR")]
 1.02s  Maya   INSERT R101
 1.03s  Maya   COMMIT, which releases the lock
 1.03s  Omar   ... the wait ends, Omar now holds the lock
 1.03s  Omar   overlap check sees 1
 1.03s  Omar   refuses: Unavailable (COMMIT, nothing inserted)

Confirmed reservations for R7: 1
Omar waited 0.91 seconds for a room he was never going to get.
```

The same with two plain `psql` sessions (A holding with `SELECT pg_sleep(1)`,
B started 0.3 s later with `\timing on`): B's `SELECT version ... FOR UPDATE`
took **701.305 ms**, and its overlap check then answered **1**, so B inserted
nothing. The wait is why the check says 1 and not 0: by the time B can read,
Maya's row is committed and visible.

## Step 6: optimistic version checking

Guard row reset (`UPDATE room_booking_guard SET version = 0;`) and Step 5's row
deleted. Same two sessions, the lesson's SQL, no `FOR UPDATE`: A read the version
and ran the overlap check, then paused one second while B did everything; then A
tried to claim version 0. The retry loop is limited to three attempts.

```
 0.02s  Maya   BEGIN
 0.02s  Maya   reads version = 0   (a plain SELECT: no lock, no wait)
 0.02s  Maya   overlap check sees 0
 0.12s  Omar   BEGIN
 0.12s  Omar   reads version = 0   (a plain SELECT: no lock, no wait)
 0.12s  Omar   overlap check sees 0
 0.12s  Omar   UPDATE ... WHERE version = 0 matched 1 row, so Omar owns the claim
 0.12s  Omar   INSERT R102
 0.12s  Omar   COMMIT
 1.02s  Maya   UPDATE ... WHERE version = 0 matched 0 rows, so somebody else booked first
 1.02s  Maya   ROLLBACK, then try again
 1.03s  Maya   reads version = 1
 1.03s  Maya   overlap check sees 1
 1.03s  Maya   refuses: Unavailable

Confirmed reservations for R7: 1   rows: [('R102', 'Omar')]   R7 guard version: 1
Attempts: Maya 2, Omar 1. Longest single statement: Maya 1.9 ms, Omar 1.5 ms
Nobody waited for a lock. The request that lost did its work twice instead.
```

The same with two plain `psql` sessions: B printed `UPDATE 1`, `INSERT 0 1`,
`COMMIT` (its slowest statement 2.07 ms, the COMMIT); A then printed `UPDATE 0`
(no error, just a fact), `ROLLBACK`, and on the second try read `version = 1`
and an overlap count of `1`, so it was refused.

The retry has to redo the overlap check too: the first decision was made on
information that has just been proven stale, so retrying only the `UPDATE` would
save a booking the check never approved.

The two middle repairs are the pessimistic and the optimistic answer to the same
question, and the timings say exactly how they differ: one makes the loser
**wait** (0.91 s), the other makes the loser **redo** (two attempts, no wait).
Neither is wrong. Which one is better depends on how often two guests really do
reach for the same room at the same moment - for a hotel, rarely. What both share
is that they only protect code that remembers to use them.

## Step 7: the exclusion constraint

```sql
CREATE EXTENSION IF NOT EXISTS btree_gist;

ALTER TABLE reservations
    ADD CONSTRAINT reservations_no_overlap
    EXCLUDE USING gist (
        room WITH =,
        daterange(check_in, check_out, '[)') WITH &&
    ) WHERE (status = 'Confirmed');
```

### What it took to turn the constraint on

The constraint could not simply be added. Steps 5 and 6 had cleaned the table,
so I first re-ran the Step 4 race (two instances, no constraint yet) to put
Step 1's state back: R101 and R102, both Confirmed for R7, 12-14 Nov. Then:

- Without btree_gist: `ERROR:  data type text has no default operator class for access method "gist"`.
- With btree_gist, over the double booking:

```
ERROR:  could not create exclusion constraint "reservations_no_overlap"
DETAIL:  Key (room, daterange(check_in, check_out, '[)'::text))=(R7, [2026-11-12,2026-11-14)) conflicts with key (room, daterange(check_in, check_out, '[)'::text))=(R7, [2026-11-12,2026-11-14)).
```

So one of the two bookings had to be cancelled first
(`UPDATE reservations SET status = 'Cancelled' WHERE id = 'R102';`), and only then
did the same statement print `ALTER TABLE`. That is what adding a constraint to a
real database is always like: the rule has been broken for as long as it went
unenforced, and the broken rows are still there. In a real hotel somebody would
have to telephone one of the two guests. The guard table was dropped afterwards
(`DROP TABLE room_booking_guard;`).

### No code path can get round it

Typed straight into psql, with the app not involved at all:

```
INSERT INTO reservations (id, guest_name, guest_email, room, check_in, check_out, status)
VALUES ('R999', 'Direct Insert', 'direct@example.com', 'R7', '2026-11-13', '2026-11-15', 'Confirmed');

ERROR:  conflicting key value violates exclusion constraint "reservations_no_overlap"
DETAIL:  Key (room, daterange(check_in, check_out, '[)'::text))=(R7, [2026-11-13,2026-11-15)) conflicts with existing key (room, daterange(check_in, check_out, '[)'::text))=(R7, [2026-11-12,2026-11-14)).
```

### The race, repaired

The app maps 23P01 on `reservations_no_overlap` to `OverlapRejected`, and
`BookingService` answers `Unavailable`. Reservations reset, then the very same
commands as Step 4, two instances (5080 and 5081), `HOTEL_SLOW_STEP=1`:

```
Two bookings for R7, 2026-11-12 to 2026-11-14, sent at the same moment.
Maya -> http://localhost:5080   Omar -> http://localhost:5081

Maya -> 201 Created   {"id":"R101","status":"Confirmed","notificationFailed":false}
Omar -> 409 Conflict  {"title":"Unavailable","status":409,"detail":"The room is booked for at least one night of this stay."}

Confirmed reservations for R7 on 12-14 Nov: 1
CORRECT: one booking was accepted and one was refused.
```

Omar's instance reported `"databaseQueries":3` in `GET /stats`: the pre-check
(it still said "free"), `nextval`, and the INSERT the constraint refused. So the
409 came from the database rule, not from the pre-check. With one instance the
output is the same (one 201, one 409). psql: exactly one Confirmed row for R7,
R101. The sequence's last value is 102: Omar's id was handed out and not given
back, as a sequence should.

Before the repair the same commands gave R101 and R102, both Confirmed (2 rows).

## What I kept

The exclusion constraint, with the pre-check left in front of it. The constraint
is the only one of the four that no code path can forget: a new endpoint, a
background job, a migration script or somebody typing `INSERT` into `psql` all
hit it. The pre-check stays so that the ordinary case still answers a clean
`409 Unavailable` with a readable message. The decision is recorded in
`docs/adr-003-booking-concurrency.md`.
