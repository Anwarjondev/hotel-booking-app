# The confirmation email, taken out of the request

P10 measurements. Every run: PostgreSQL 18 on localhost:15432 and Redis 8 on localhost:16379 (Docker),
the app on http://localhost:5080 with `HOTEL_DB_PORT=15432 HOTEL_REDIS_PORT=16379`, December reservations
deleted before each run so all 30 burst bookings are legal (R7 and R8, one night each, 1-15 December).
Commands: terminal 1 `HOTEL_EMAIL_SECONDS=1 .venv/bin/python main.py`, terminal 2 `.venv/bin/python tools/burst.py`.

## What the email was costing the guest

The sender is still called inside `BookingService.reserve`, so inside the request.
`HOTEL_EMAIL_SECONDS=1` makes it wait one second, like a slow mail server.

One booking, in-process (`BookingService` on the list store, timed around `reserve`):

```
send_seconds=0: BookingService.reserve(Maya, R7, 1-2 December) -> Accepted in 0.11 ms
send_seconds=1: BookingService.reserve(Maya, R7, 1-2 December) -> Accepted in 1000.58 ms
```

One booking over HTTP (`curl -w "%{time_total}"`, Maya R7 20-21 Dec): `201 in 0.039 s` with
`HOTEL_EMAIL_SECONDS=0`, `201 in 1.040 s` with `HOTEL_EMAIL_SECONDS=1`.

The burst, with `HOTEL_EMAIL_SECONDS=1` (GET /stats still has only the four P08 cache counters):

```
Sending 30 bookings, one after another...

Accepted: 30
Rejected: 0
Slowest booking: 1.03 s
Total: 30.4 s

GET /stats
{"searches":0,"databaseQueries":93,"cacheHits":0,"cacheMisses":0}
```

For comparison, the same burst with `HOTEL_EMAIL_SECONDS=0`: `Slowest booking: 26 ms`, `Total: 0.3 s`.

Thirty seconds to do about 0.3 seconds of work. Every guest waited a full second for a room that was
already theirs: of the 1.03 s, the booking (three database questions: the pre-check, `nextval`, the INSERT)
is a few milliseconds and the rest is the mail server.

## With a queue in front of the sender

`QueuedNotificationSender` wraps the same one-second `EmailNotificationSender`; a worker thread
(`notifications-0`) sends the emails. `BookingService` did not change: it still calls
`send_confirmation`, which now only puts the confirmation on the queue.

One booking, in-process, same one-second sender:

```
queued sender, send_seconds=1: BookingService.reserve(Maya, R7, 1-2 December) -> Accepted in 0.12 ms
  accepted=1 completed=0 queued=1 email.sent=0
  1.2 s later: accepted=1 completed=1 queued=0 email.sent=1
```

Over HTTP (`HOTEL_EMAIL_SECONDS=1`, three bookings with curl, Maya R7 21-22, 22-23, 23-24 Dec):

```
{"id":"R166","status":"Confirmed","notificationFailed":false}  -> 201 in 0.040515s
{"id":"R167","status":"Confirmed","notificationFailed":false}  -> 201 in 0.012528s
{"id":"R168","status":"Confirmed","notificationFailed":false}  -> 201 in 0.011976s
```

1.040 s before, 12-40 ms now (the first request also opens the database connection). The email has not
been sent when the guest gets the 201: it is on the queue, and the worker sends it a second later.
The request time is HTTP and PostgreSQL, nothing to do with the email any more.

## Why an unbounded queue is not the answer

Terminal 1: `HOTEL_EMAIL_SECONDS=1 HOTEL_QUEUE_CAPACITY=10000 .venv/bin/python main.py` (a queue so big
that nothing is ever refused). Terminal 2: `.venv/bin/python tools/burst.py`.

```
Sending 30 bookings, one after another...

Accepted: 30
Rejected: 0
Slowest booking: 53 ms
Total: 0.3 s

GET /stats
{"searches":0,"databaseQueries":90,"cacheHits":0,"cacheMisses":0,"notificationsAccepted":30,"notificationsRejected":0,"notificationsCompleted":0,"notificationsQueued":29}
```

Ten seconds later: `"notificationsAccepted":30,"notificationsRejected":0,"notificationsCompleted":10,"notificationsQueued":19`.

My three numbers: **accepted 30, rejected 0, queued 29** (the 30th was in the worker's hands, neither
queued nor completed). Every guest was answered at once, and 29 emails sat in memory waiting for a worker
that sends one a second. Nothing refused them.

How far that goes: the same queue driven in-process (scratch script, `capacity=10_000_000`, one-second
sender, `tracemalloc` around the offers):

```
burst      30: offered in 0.00 s, accepted=30 rejected=0 queued=30, held in memory 0.0 MiB, time to send them all with 1 worker: 0.0 h
burst  30,000: offered in 0.33 s, accepted=30000 rejected=0 queued=29999, held in memory 8.4 MiB, time to send them all with 1 worker: 8.3 h
burst 300,000: offered in 3.24 s, accepted=300000 rejected=0 queued=299996, held in memory 84.5 MiB, time to send them all with 1 worker: 83.3 h
peak RSS of this process: 254 MiB
```

A burst of thirty thousand would have been accepted just as happily: about 8 MiB of memory, and the last
guest's confirmation sent more than 8 hours later. Nothing would have refused it, and the growth only
stops when the process runs out of memory and takes the bookings down with the emails.

## With a bound, and counted rejections

Terminal 1: `HOTEL_EMAIL_SECONDS=1 .venv/bin/python main.py` (default bound: `HOTEL_QUEUE_CAPACITY=10`,
`HOTEL_WORKERS=1`). Terminal 2: `.venv/bin/python tools/burst.py`.

```
Sending 30 bookings, one after another...

Accepted: 30
Rejected: 0
Slowest booking: 51 ms
Total: 0.3 s

GET /stats
{"searches":0,"databaseQueries":90,"cacheHits":0,"cacheMisses":0,"notificationsAccepted":11,"notificationsRejected":19,"notificationsCompleted":0,"notificationsQueued":10}
```

Eleven seconds later:

```
{"searches":0,"databaseQueries":90,"cacheHits":0,"cacheMisses":0,"notificationsAccepted":11,"notificationsRejected":19,"notificationsCompleted":11,"notificationsQueued":0}
```

- accepted 11 + rejected 19 = 30, and queued (10) never went above the bound.
- Every booking succeeded: psql `select count(*) from reservations where check_in >= '2026-12-01' and status = 'Confirmed'` → 30.
- After the worker caught up: accepted 11 = completed 11 + queued 0. Everything the queue took, it finished.
- The split is 11/19, not 10/20: over HTTP the burst takes 0.3 s, so the worker took the first job off the
  queue and freed a slot. In the unit test (in-process, no HTTP) the split can be 10/20; the test asserts the
  invariants, not the split.

Nineteen guests have a reservation that nobody told them about. That is a real cost, but it is counted
(`notificationsRejected`), not hidden.

**What `rejected` above zero in normal running tells me:** the queue is full when nothing unusual is
happening, so the sender is slower than the bookings arrive: the bound, the worker count or the mail
server is wrong, and `queued` sitting at the bound says the worker is the bottleneck.

### Extra: three workers, and a mail server that is down

Same burst with `HOTEL_WORKERS=3`: `"notificationsAccepted":13,"notificationsRejected":17,"notificationsCompleted":0,"notificationsQueued":10`,
and 5 s later `"notificationsCompleted":13,"notificationsQueued":0`. More workers took three jobs into flight
instead of one and drained the queue in about 4 s instead of 11 s; the bound still refused the rest. The bound
decides how much waits, the workers decide how fast it goes.

A mail server that is down (scratch script: a sender that raises `ConnectionRefusedError` after 0.1 s),
five bookings each way:

```
inside the request: 5 bookings in 502 ms -> Accepted (notificationFailed), Accepted (notificationFailed), Accepted (notificationFailed), Accepted (notificationFailed), Accepted (notificationFailed)
on the queue: 5 bookings in 1 ms -> Accepted, Accepted, Accepted, Accepted, Accepted
  1 s later: accepted=5 rejected=0 completed=0 queued=0 -> accepted - completed - queued = 5 lost
```

The booking no longer depends on the mail server: all five are accepted in 1 ms. The price: the 201 can no
longer say `notificationFailed: true` (the email has not been tried yet when the guest gets the answer), and
the failure shows only in the counters, as `accepted != completed + queued`.

## What stopping the app does

`main.py` wraps `uvicorn.run` in `try/finally` and calls `notifications.close(drain=True)` when uvicorn
returns, which it does on Ctrl+C (SIGINT) and SIGTERM.

**A polite shutdown.** `HOTEL_EMAIL_SECONDS=1`, burst, then 2.5 s later `GET /stats` showed
`accepted 11, completed 2, queued 8`, and I pressed Ctrl+C (`kill -INT`). Terminal 1:

```
INFO:     Shutting down
INFO:     Waiting for application shutdown.
INFO:     Application shutdown complete.
INFO:     Finished server process [165649]
Stopping the app with 11 confirmations accepted and 3 sent so far...
Draining the notification queue: 8 to go
Notification worker stopped.
accepted=11  completed=11  queued=0
Nobody was owed an email.
```

The process took 8.8 s to exit (18:17:38.8 → 18:17:47.6): the drain waited for the eight one-second emails.

**Without the drain** (scratch script: 10 confirmations, a 0.2 s sender, stop once 3 are sent, `close(drain=True)`
then `close(drain=False)`):

```
Stopping with 10 confirmations accepted and 3 sent so far...
Notification worker stopped after 1.45 s.
accepted=10  completed=10  queued=0  email.sent=10
accepted == completed + queued: True

Stopping with 10 confirmations accepted and 3 sent so far...
(no drain) Notification worker stopped after 0.19 s.
accepted=10  completed=4  queued=6  email.sent=4
accepted == completed + queued: True
```

The second one still balances: nothing is lost *yet*. Those six are still on the queue, counted as queued.
They are lost a moment later, when the process exits and the queue goes with it, and at that moment no
counter changes and nothing is written anywhere.

**kill -9.** Same burst, `GET /stats` → `accepted 11, completed 2, queued 8`, then `kill -9`. The log ends
with the last `GET /stats` line and bash's `Killed`: no "Draining", no counters. psql afterwards: all **30**
December reservations are Confirmed. Eight (plus the one in flight) confirmations that the app had promised
are gone, and nothing records that they existed.

## What this design still loses

- A reservation is durable (a row in PostgreSQL, committed); its confirmation is not (an object in the
  memory of one process). They are saved in different places, so they can be lost separately.
- Ctrl+C or a normal deploy (SIGTERM): the queue is drained, nobody is owed an email, but the shutdown takes
  as long as the queue takes to empty (8.8 s above; with a stuck mail server it would hang until each worker's
  `join(timeout=5)` gives up). A real shutdown would stop accepting, drain with a time limit, then log what
  it dropped.
- `kill -9`, an out-of-memory kill, a crashed container, a power cut: everything queued and in flight is gone.
  No counter changes, no log line is written, nobody knows which guests were owed an email. Measured above:
  30 bookings saved, 9 promised emails lost without a trace.
- A mail server that is down: the worker swallows the exception, so the email is lost too; it shows only as
  `accepted != completed + queued`, and there is no retry.
- Under a burst, the bound refuses confirmations on purpose (19 of 30 above): those guests get a room and no
  email. Counted, but not sent.
- The honest fix is the **transactional outbox**: write the confirmation job into the database in the same
  transaction as the reservation, so the two are saved or lost together, and let the worker read jobs from
  that table (and mark them sent). A killed process then loses nothing; the worker picks up where it stopped.
  P17 builds it.
