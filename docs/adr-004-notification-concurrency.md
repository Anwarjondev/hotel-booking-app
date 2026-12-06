# ADR-004: Send confirmation emails from a bounded queue

Status: Accepted, 5 December 2026 (P10)
Supersedes: nothing. Extends ADR-003 (the booking rule in the database).

## Context
Since P04 `BookingService.reserve` calls the `NotificationSender` after saving the reservation, inside the
request. The simulated sender never took any time, so nobody noticed. With `HOTEL_EMAIL_SECONDS=1` (a sender
as slow as a real mail server) one booking over HTTP went from `0.039 s` to `1.040 s`, and a burst of 30
bookings from 0.3 s to `30.4 s` (`docs/queue-trace.md`). In-process the booking itself is 0.11 ms; the rest
was the email. The guest waits for a mail server to tell them about a room that is already theirs, and a
mail server that is down would make every booking wait for its timeout.

Taking the email out of the request needs somewhere to put it, and the first answer - a queue that never
refuses - trades a slow request for unbounded memory. With `HOTEL_QUEUE_CAPACITY=10000` the burst was
answered at once (slowest booking 53 ms) and left `notificationsQueued: 29` behind a worker that sends one a
second. Driven in-process, 30,000 confirmations were accepted in 0.33 s and held 8.4 MiB and 8.3 hours of
sending; 300,000 held 84.5 MiB. Nothing refused any of them: the limit would be the machine's memory, and
running out of it takes the bookings down with the emails.

## Decision
Send confirmations from a **bounded in-memory queue drained by a background worker**:
`QueuedNotificationSender` in `hotel_booking/notifications/internal.py`, wired in `main.py`.

- It keeps the `NotificationSender` contract, so `BookingService` did not change.
- The queue holds **10** jobs (`HOTEL_QUEUE_CAPACITY`, default 10) and there is **1** worker thread
  (`HOTEL_WORKERS`, default 1). The sender's delay comes from `HOTEL_EMAIL_SECONDS` (default 0).
- Offering a job uses `put_nowait`. When the queue is full the confirmation is **refused and counted**, not
  waited for. The booking still succeeds and answers `201`: a confirmation is not a booking.
- Four counters, read through the Notifications contract (`NotificationCounts`) and published on
  `GET /stats` (openapi 1.2.0): `notificationsAccepted`, `notificationsRejected`, `notificationsCompleted`,
  `notificationsQueued`. Once nothing is in flight, `accepted = completed + queued`.
- Stopping the app (Ctrl+C, SIGTERM) drains the queue before the worker stops.

Measured with this design (`docs/queue-trace.md`): a booking answers in 12-40 ms with a one-second sender;
the burst of 30 gives 30 bookings `201` and emails `accepted 11, rejected 19, queued 10`, then 11 s later
`completed 11, queued 0`; Ctrl+C after a burst prints `Draining the notification queue: 8 to go` and ends with
`accepted=11  completed=11  queued=0`. Three tests keep it: the booking does not wait, a burst larger than the
bound is refused and counted, a drained close finishes everything it accepted (19 tests + 3 contracts = 22 green).

The shape was chosen by four questions about the work: the request does not own it (it only causes it),
it has one stage, it needs a limit, and it shares no state except the queue. A bounded queue with one worker
is the simplest thing that has a limit.

## Alternatives considered
**No queue: keep sending inside the request.** Simplest, and rejected by the measurement: every guest waited
1.04 s instead of 0.04 s, and a mail server that is down becomes a slow or failed booking.

**An unbounded queue.** One argument shorter, and it has no answer to "what if the consumer is slower than
the producer for long enough": 30 bookings left 29 jobs in memory, 30,000 would leave 8.4 MiB and 8 hours of
sending, and nothing refuses. Rejected: without a bound the limit is the machine, chosen by accident.

**An actor per room.** One mailbox per room, messages handled one at a time. The work is per booking, not
per room, and serialising a room's bookings in an actor would move the booking rule out of the database,
which ADR-003 has just put there. Rejected.

**A reactive pipeline.** Backpressure built into the protocol, excellent when there are many stages. There
is one stage (send one email), so there is nothing for the protocol to connect. Rejected for now.

**Fork-join.** Splits one piece of work into parts and waits for all of them. The email is not a part of the
booking, and nobody waits for it. Wrong shape twice. Rejected.

**Structured concurrency.** The right default for work a request owns, because a task cannot outlive the
scope that started it. That is exactly why it does not fit: the email must outlive the request. Rejected.

**Software transactional memory.** Composes changes to shared in-memory state without locks. There is no
shared state to compose; the queue is the only shared thing and `queue.Queue` is already thread-safe. Rejected.

## Consequences
- A booking answers in milliseconds and no longer depends on the mail server being fast, or being up:
  with a sender that raises, five bookings were accepted in 1 ms (inside the request they took 502 ms).
- **Under a burst some guests get a room and no email.** In the measured burst 19 of 30 guests were never
  told. That is a counted, visible number (`notificationsRejected`), not a silent delay, but it is a real cost
  paid by real guests.
- **A killed process loses the queue and nothing records it.** Measured: `kill -9` with 8 queued and 1 in
  flight left all 30 reservations Confirmed in PostgreSQL and those 9 confirmations gone, with no counter
  change and no log line. The drain only helps a polite shutdown, and makes that shutdown as slow as the queue.
- The `201` can no longer report `notificationFailed: true`: the email has not been tried when the guest gets
  the answer. A failed send now shows only in the counters (`accepted != completed + queued`), with no retry.
- The counters are the monitoring. `notificationsRejected` should be zero in normal running; climbing when
  nothing unusual is happening means the bound, the worker count or the sender is wrong, and
  `notificationsQueued` sitting at the bound says the worker is the bottleneck.
- The counters are per instance, like the P08 cache counters: two instances have two queues and two sets
  of numbers.

## When to revisit
- When a lost confirmation stops being acceptable: write the job into the database in the same transaction
  as the reservation (the transactional outbox). P17 builds it.
- When `notificationsRejected` is regularly above zero: raise the bound or the worker count (3 workers
  drained the same burst in about 4 s instead of 11 s), or fix the sender.
- When a second kind of background job appears: two hand-rolled queues and workers is the point at which a
  real job runner becomes cheaper than maintaining our own.
