# ADR-005: A booking can be retried safely

## Status
Accepted, 5 December 2026 (P11). Extends ADR-003 (the booking rule in the database); does not replace it.

## Context
A client that sends `POST /reservations` and gets no reply cannot know what happened. L06 named the three
cases it cannot tell apart: the request never reached the server; the server crashed before COMMIT; or the
booking was committed and the reply was lost on the way back. Only the third leaves a reservation, and nothing
the client has - no status code, no body - says which of the three it was.

So a blind retry is right in two cases and wrong in the third, and the third is not rare: it is a phone going
into a tunnel. In the third case P09's exclusion constraint does its job and refuses the retry with
`409 Unavailable`, because the room is now booked - by the same guest. We reproduced exactly that against the
P10 app: with `HOTEL_SLOW_STEP=2` and `curl --max-time 1` the first attempt gave up with no answer, the booking
`R351` was committed anyway, and the retry got `409 Conflict`. The guest is told her room is taken while the
hotel holds it for her. The only honest advice to a P10 client was "do not retry", which turns every lost reply
into a lost booking from the guest's point of view.

## Decision
- A client may send an `Idempotency-Key` header with `POST /reservations`. The key stands for the guest's
  intention to book: the client makes it once, when the guest taps Book, and sends it unchanged on every
  attempt at that booking. Without the header the endpoint behaves exactly as in P10.
- The key lives in the Reservations module, in the table `idempotency_keys (key PRIMARY KEY, request_hash,
  reservation_id, created_at)`, next to the reservations it describes.
- The server claims the key and makes the booking in ONE transaction: insert the key with the request hash,
  book exactly as before, write the reservation id next to the key, commit. The unit of work commits only when
  the answer is a 2xx; a refused booking (409, 400) rolls back and leaves no key, so a later attempt is free.
- The key is the primary key, so a repeat collides there. The store catches exactly SQLSTATE `23505` (inside a
  savepoint, so the transaction stays usable), reads the row, and compares the stored hash with the hash of
  this request - md5 of `guestName|guestEmail|room|checkIn|checkOut`, nothing that changes between attempts:
  - the hash matches → `201` with the reservation it already made, the same body as the first time;
  - the hash differs → `422 IdempotencyKeyReused`: the key was reused for a different request.
- Two requests with the same key at the same moment cannot both book: the second INSERT of the key waits for
  the first transaction, then finds the key taken and answers like any retry (measured: the second request
  waited 1.5 s and got the same `R102`).
- The repeat answers with the reservation id stored under the key and the status of a successful booking. It
  does not replay the first answer from storage byte for byte: if the reservation was cancelled in between, the
  repeat still says `Confirmed`, and `GET`/`DELETE` is how a client learns the current state.
- Because the key and the booking now share a transaction, a deadlocked reservation INSERT (`40P01`) is retried
  once from its savepoint instead of throwing the claimed key away with a 500.
- Clients retry with `with_backoff` (`hotel_booking/api_retry.py`): exponential backoff from 100 ms doubling to
  a 3200 ms ceiling, full jitter (a random wait between 0 and the ceiling), and they stop at the caller's
  deadline, measured on a clock that counts the attempts as well as the waits. They retry only what might
  succeed next time - a timeout, a refused connection, a 503 - never a 400 or a 422.
- `docs/openapi.yaml` 1.3.0 documents the header and the 422.

## Consequences
- A retry after a lost reply gets the booking the first attempt made, so the guest is never told her own room
  is taken, and the client never has to work out what happened. Measured: the lost reply that ended in 409 in
  P10 now ends in `201 {"id":"R101",...}` twice, with one reservation and one key; a client using
  `with_backoff` timed out once, waited 62 ms and got `201 R103` on its second attempt.
- It costs a table, one row per booking attempt made with a key, and a cleanup job. Keys must be kept for
  24 hours - comfortably longer than any client keeps retrying (a client deadline is seconds, a person pressing
  Book again is minutes). The cleanup is `DELETE FROM idempotency_keys WHERE created_at < now() - interval '24 hours'`;
  it is not scheduled yet, and the table grows until it is. **A key deleted too early turns a retry back into a
  new booking attempt** - which P09's constraint then refuses with the very 409 this ADR exists to stop. Do not
  shorten the lifetime to save space.
- Each request is now one explicit transaction, and every handler returns its answer to the unit of work so it
  can decide commit or roll back. The key row is locked until the booking commits, so a retry that arrives early
  waits for the first attempt rather than racing it - that wait counts against the client's deadline.
- The guarantee covers only what happens inside one database. If a later practice calls a payment provider, no
  transaction spans PostgreSQL and the provider; the attempt will have to be recorded before the call and marked
  complete after it, and the provider must accept its own idempotency key.
- The confirmation email is still handed to the in-memory queue during the request, before COMMIT (ADR-004). A
  retry does not send a second email (the repeat never reaches `reserve`), but a booking that rolls back after the
  hand-over could still be emailed; the transactional outbox (P17) closes that.
- It does not replace the exclusion constraint from P09. The constraint stops two bookings of one room for the
  same nights; the key makes a repeated request get the answer the first one got. Both are needed, and neither
  does the other's job.
- md5 is used to catch client mistakes, not attackers; it is short and PostgreSQL has it built in.

## Rejected
- **Check whether a matching booking already exists before booking.** The check would run on the server, but the
  client that needs its result is on the other side of the network that just failed. And "a booking like this one"
  is not well defined: a guest may genuinely want two rooms, or the same room again after cancelling, and a
  matching row cannot tell a retry from a second intention. Only the client knows that, which is why the client
  makes the key.
- **Ask the client to look before retrying** (search, or list its bookings, then decide). It has nobody reliable to
  ask - the same network is down - and a look followed by a retry is itself a check-then-act race with the first
  attempt still in flight.
- **Write the key in its own transaction first, then book.** If the server dies between the two commits, the key
  exists and the booking does not, and every retry from then on is answered with a reservation id that points at
  nothing. One transaction makes both or neither.
- **Return 200 or 409 to a repeat.** 409 tells the guest her own room is taken; 200 makes the client care which
  attempt succeeded. The repeat answers exactly as the first did: 201.
- **Book anyway when a key comes back with a different body.** Then nobody knows what the key means any more, and
  a client bug ships quietly. 422 says exactly what is wrong.
- **Retry in a fixed loop with no jitter or no deadline.** Clients that fail together come back together and keep
  the overload going, and a loop without a deadline keeps working after nobody is waiting for the answer.
