# ADR-003: Protect the booking rule in the database

Status: Accepted, 5 December 2026 (P09)
Supersedes: nothing. Extends ADR-001 (the modular monolith) and ADR-002 (the cache).

## Context
The booking rule (S2) is: a room never has two Confirmed reservations covering the same night. Until P09
that rule lived only in `BookingService.reserve`, which checks for an overlap and then saves. With one
request at a time it holds, and all 17 P08 checks were green. With two requests at the same moment it does
not: both read "no clash", both insert, both commit. `tools/race_http.py` (with `HOTEL_SLOW_STEP=1`)
reproduced it on every run: Maya and Omar both got `201 Created` (R101 and R102) and psql showed two
Confirmed rows for R7, 12-14 Nov. `docs/interleaving.md` has the statement-by-statement trace from
PostgreSQL's own log.

The anomaly is write skew: each transaction reads the same (empty) set of overlapping reservations and then
inserts a different row. Repeatable Read does not stop it, because no row either transaction read ever
changed, and `SELECT ... FOR UPDATE` on the reservations does not stop it either, because at check time there
is no overlapping row to lock. `docs/capacity.md` already plans for more than one app instance.

## Decision
Enforce the rule in PostgreSQL with a named exclusion constraint, in the running database and in
`db/init.sql`:

```sql
CREATE EXTENSION IF NOT EXISTS btree_gist;

ALTER TABLE reservations
    ADD CONSTRAINT reservations_no_overlap
    EXCLUDE USING gist (
        room WITH =,
        daterange(check_in, check_out, '[)') WITH &&
    ) WHERE (status = 'Confirmed');
```

Keep the existing pre-check in `BookingService.reserve`. The pre-check answers the ordinary case with a
readable `409 Unavailable`; the constraint is what makes the rule true. When the constraint fires,
`PostgresReservationStore.save` (inside a SAVEPOINT) recognises SQLSTATE `23P01` on
`reservations_no_overlap` and raises `OverlapRejected`, which `reserve` turns into the same `Unavailable`,
so a guest never sees a database error. Every store promises this (`ReservationStore.save` contract): the
list store keeps it with a check under a lock, which lets the tests check the rule without a database.

Reservation ids come from the sequence `reservation_ids`, so two concurrent bookings can never both be
R101 and fail on the primary key instead of on the booking rule.

## Alternatives considered
**An in-process lock.** A `threading.Lock` around check-then-save in the store. Correct with one instance:
`python main.py --race` went from "Double booking!" to "Only one guest has R7.". Worthless with two: a
second process has its own lock and neither waits for the other. Measured in Step 4: two instances on
ports 5080 and 5081, the same race, both `201`, two Confirmed rows. Rejected: capacity planning already
assumes we can add instances, and on the API path (PostgreSQL store) the lock is not even involved.

**`SELECT ... FOR UPDATE` on a guard row.** One row per room in a `room_booking_guard` table owned by
Reservations, locked at the start of every booking. Correct: the second booking waited, then saw the first
one's row and refused. Measured cost: Omar waited **0.91 s** at his `FOR UPDATE` for a room he was never
going to get (701 ms in a plain-psql repeat). Rejected because it serialises every booking for a room for
as long as its transaction lasts (including any email or payment call inside it), needs a guard row to exist
for every room forever, including rooms added later, and protects only code that remembers to take the lock.
It is the repair to reach for when a rule is too complicated for a constraint.

**Optimistic version checking.** The same guard row with a `version` column; claim it with
`UPDATE ... SET version = version + 1 WHERE room = 'R7' AND version = <read>`; zero rows matched means
someone else booked first, so roll back and retry from the start. Correct, and measured: nobody waited
(no statement over 1.9 ms), the loser's `UPDATE` matched 0 rows and it did its work twice. Better than a
lock when clashes are rare, which for a hotel they are. Rejected because it costs a bounded retry loop in
every write path and still leaves the rule enforced only by code that remembers to do it.

**Serializable isolation.** Correct, and it needs no schema change. Rejected for now because every
transaction in the app would have to handle serialization failures and retry, which is a larger change
than this one rule needs. Worth revisiting if a second write-skew rule appears.

## Consequences
- The rule is true no matter which code path writes a reservation. Shown: a direct `INSERT` typed into psql
  was refused with `conflicting key value violates exclusion constraint "reservations_no_overlap"`, and the
  race through two instances now gives one `201` and one `409`, with exactly one Confirmed row for R7.
- A booking can now fail at the INSERT with a constraint violation that the app must catch and map to
  `409`. The mapping matches both the SQLSTATE and the constraint name, so a duplicate id (23505) is still a
  real error. Two tests keep the promise: two bookings at the same moment give `[201, 409]`, and `save`
  refuses an overlap even without the pre-check (16 tests + 3 contracts = 19 green).
- The constraint only covers a rule that lives inside the `reservations` table. A rule that spans tables (or
  modules) needs one of the rejected alternatives.
- Writing a reservation also maintains a GiST index, so writes cost slightly more. At the load in
  `docs/capacity.md` (3.33 searches a second at the peak, 20 bookings a day, 0.0023 a second) this does not
  matter.
- A sequence value is not given back when a booking is refused, so ids can have gaps (Omar's refused booking
  used R102). Ids are names, not counts.
- `db/init.sql` and the running database must both be changed, because `init.sql` runs only when the
  database is created.
- The constraint could not be added while R7 already had two overlapping Confirmed reservations: the
  `ALTER TABLE` failed with `could not create exclusion constraint "reservations_no_overlap"` until R102 was
  cancelled. Turning any rule on over live data means finding and fixing the rows that already break it
  first, and someone deciding which guest to call.

## When to revisit
- When a second rule needs protecting that does not fit in one table (for example a limit across rooms or a
  payment that must exist before a reservation is Confirmed): then a guard row or Serializable is needed.
- When bookings become frequent enough for the GiST index writes to show up in a measurement.
- When reservations are written by more than one service, at which point the constraint is the only thing
  holding the rule and must never be dropped during a migration.
