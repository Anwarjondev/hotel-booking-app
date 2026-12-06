# How far behind the replica runs

Measured on my laptop (Linux, Docker), PostgreSQL 18 in Docker, one replica on the same machine
(`db` on host port 15432, `replica` on host port 5433). Measured in psql on the primary with
`SELECT replay_lag, pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn) AS bytes_behind FROM pg_stat_replication;`
and a burst of `INSERT INTO lag_test SELECT g, repeat('x', 100) FROM generate_series(1, 200000) g;`.

| Moment | replay_lag | bytes_behind |
| --- | --- | --- |
| Nothing happening | 2 ms (13 ms, 12 ms on other quiet readings) | 0 |
| Straight after inserting 200 000 rows | 55 ms (old) | 27 865 064 |
| One second later | 130 ms | 0 |

The burst twice more (straight after → one second later):

| Burst | replay_lag straight after | bytes_behind straight after | replay_lag one second later | bytes_behind one second later |
| --- | --- | --- | --- | --- |
| 2 | 159 ms (old) | 17 202 456 | 94 ms | 0 |
| 3 | 54 ms (old) | 30 027 880 | 2 ms | 0 |

Three bursts, timed from the primary's COMMIT until a query on the replica found row 200 000
(a Python script polling the replica every millisecond): **161, 144 and 169 ms**.

Straight after the burst, replay_lag still showed an older measurement: it is the lag of the last
change the replica confirmed, not of the change it is still applying - at that moment the replica
had 17-30 MB of log left to replay, and replay_lag said nothing about it. bytes_behind is the honest
number at that moment. (Burst 3's "one second later" of 2 ms is the same effect the other way round:
by then the last thing confirmed was a small change.)

So a read sent to the replica within about 150-170 ms of a large write can miss it, and a read within
a millisecond or two of a single booking can too.

**Which number to trust right after a large write: bytes_behind** - it is the distance between the
primary's current log position and what the replica has replayed, measured now; replay_lag is a
timing of the past and still shows a small number while megabytes are waiting.

## When a machine stops (Step 5)

**Experiment 1 - replica stopped, asynchronous replication (as built):** reads fell back to the primary
(`GET /reservations/R101` → 200, `Hotel-Read-From: primary`; the app printed "The replica did not answer
(... port 5433 failed: Connection refused ...); reading from the primary.") and the booking never needed the replica
(`nora-r7.json` → `201 in 0.005118 s`, R103). After `docker compose start replica` it was `streaming | async` again
and R103 read from the replica.

**Experiment 2 - every commit waits for the replica (`synchronous_commit = remote_apply`, `sync_state = sync`), then the
replica stopped:** with the replica running a booking still worked (`nora-r8.json` → `201 in 0.034206 s`, R104, read
straight away with no cookie → 200 from the replica). With the replica stopped, `ali-r7.json` got **no answer at all**
(`000 in 10.000796 s`, curl gave up); on the primary the request sat in `wait_event = SyncRep | active | COMMIT`, and
Ali's booking counted **0** - then **1** (R105) the moment the replica started again: saved, without Ali ever being told.
Then `ALTER SYSTEM RESET` both settings → `sync_state = async`, which is how P12 leaves the hotel.

What one single-row INSERT (autocommit) cost, 20 commits each, both servers on this laptop:

| synchronous_commit | min | median | max |
| --- | --- | --- | --- |
| local (do not wait for the replica) | 1.94 ms | 1.96 ms | 2.14 ms |
| on (wait until the replica has it on disk) | 2.37 ms | 2.43 ms | 3.08 ms |
| remote_apply (wait until the replica has applied it) | 2.34 ms | 2.41 ms | 2.67 ms |
