# Hotel contexts

## Words

The hotel's ubiquitous language: one meaning per word, and the name it has in our Python code
(package `hotel_booking/`).

| Word | Meaning here | Name in our code |
|---|---|---|
| Stay | Check-in to check-out, half-open: 12–14 Nov = the nights of the 12th and 13th | DateRange (check_in, check_out) |
| Reservation | Guest + room + stay + status, with an id such as R101 | Reservation (id, guest, room, stay, status) |
| Confirmed | The room is promised to this guest for these nights | ReservationStatus.CONFIRMED |
| Guest | The person who books and stays, known by name and email (Maya, maya@example.com) | Guest (name, email) |
| Room | One room the hotel sells, known by its number (R7, R8) | Room (number, type) |
| Room type | The kind of room, which sets what it offers and costs: R7 is Standard, R8 is Deluxe | Room.type |
| Nightly price | What one night in a room costs; Deluxe costs more than Standard | not in code yet |
| Out of service | A room taken off sale, e.g. R8 closed next week for repairs; it is not offered to guests | not in code yet |
| Cancelled | The promise is withdrawn; the reservation is kept, but its nights are free again | ReservationStatus.CANCELLED |
| Book | Ask for a room for a stay; the answer is Accepted R101, Unavailable or InvalidDates | BookingService.reserve(guest, room, stay) |
| Cancel | Withdraw a reservation by its id: Maya cancels R101 and R7 is free again for 12–14 Nov | BookingService.cancel(reservation_id) |
| Free rooms | The rooms with no Confirmed reservation sharing a night of the stay: 12–14 Nov → R7, R8 | BookingService.find_free_rooms(stay) |
| Deposit | 30% of the stay's price, taken when the guest books | not in code yet |
| Paid | The deposit was taken successfully | not in code yet |
| Declined | The payment provider refused the deposit | not in code yet |
| Confirmation message | The email or SMS telling the guest the booking is confirmed: "R101 is confirmed: room R7, 12–14 November" | NotificationSender.send_confirmation(reservation) |
| Sent | The message reached the email or SMS provider | not in code yet |
| Failed | The message could not be sent (provider down); it never changes the reservation (R6) | not in code yet (today only BookingResult.notification_failed reports it) |

## Rooms

Job: knows which rooms the hotel sells.

| Word | Meaning here |
|---|---|
| Room | One room on sale, with its number, type, nightly price and service state: R8 is Deluxe |
| Room type | Standard or Deluxe; it sets the nightly price |
| Nightly price | What one night in the room costs; Deluxe costs more than Standard |
| Out of service | The room is taken off sale (e.g. repairs) and is not offered to guests |

Rules this context owns:
- A room that is out of service is not offered to guests.
- The nightly price depends on the room type (Deluxe costs more than Standard).

Needs from other contexts: nothing.
Tells other contexts: nothing (it answers Reservations' question "which rooms exist?").

## Reservations

Job: decides whether a guest gets a room for some nights, and keeps every reservation.

This is the core domain: correct bookings are the reason the hotel wants the app.

| Word | Meaning here |
|---|---|
| Stay | Check-in to check-out, half-open: 12–14 Nov = the nights of the 12th and 13th |
| Reservation | Guest + room number + stay + status, with an id such as R101 |
| Confirmed | The room is promised to this guest for these nights |
| Cancelled | The promise is withdrawn; the nights are free again |
| Guest | The person the room is promised to: name and email (Maya, maya@example.com) |
| Book | Ask for a room for a stay; the answer is Accepted with an id, Unavailable or InvalidDates |
| Cancel | Withdraw a reservation by its id; it is kept as Cancelled |
| Free rooms | Rooms with no Confirmed reservation sharing a night of the asked stay |

Rules this context owns:
- A room never has two Confirmed reservations that share a night.
- Check-out must be after check-in.
- Cancelling a reservation frees its nights for new bookings.

Needs from other contexts: the list of rooms (Rooms); from P17, Paid or Declined for a deposit (Payments).
Tells other contexts: ReservationConfirmed (Notifications).

## Payments

Job: takes deposits and records whether they were paid.

| Word | Meaning here |
|---|---|
| Deposit | 30% of the stay's price, taken when the guest books |
| Paid | The deposit was taken successfully |
| Declined | The payment provider refused the deposit |

Rules this context owns:
- The deposit is 30% of the stay's price.
- Only a Paid deposit can be refunded.

Needs from other contexts: nothing; Reservations' question brings the reservation id and the amount.
Tells other contexts: nothing (it answers Reservations' question with Paid or Declined).

## Notifications

Job: tells guests what happened, by email or SMS.

| Word | Meaning here |
|---|---|
| Confirmation message | The email or SMS that tells the guest their booking is confirmed: "R101 is confirmed: room R7, 12–14 November" |
| Sent | The message reached the email or SMS provider |
| Failed | The message could not be sent; it is recorded, and the reservation does not change |

Rules this context owns:
- A failed message is recorded as Failed and never changes the reservation (R6).

Needs from other contexts: nothing (it only listens to ReservationConfirmed).
Tells other contexts: nothing.

## Same word, different meaning

| Word | Rooms | Reservations | Payments | Notifications |
|---|---|---|---|---|
| Room | R8 itself: Deluxe, its nightly price, in or out of service | Only the number R8 written on a reservation | Not used | Text in the message: "Room R8" |
| Status | In service / out of service | Confirmed / Cancelled | Paid / Declined | Sent / Failed |
| Cancel | Take a room off sale | Withdraw a reservation; its nights are free again | Refund a deposit | Not used |

If Notifications could change a reservation's status to Failed, one failed SMS would turn Maya's
Confirmed R101 into Failed, R7 would look free for 12–14 Nov and Maya would lose her room because of
a message, which breaks rule R6 (a failed confirmation never cancels or changes the booking).
So each context keeps its own status, next to the rules that change it.

## Rule owners

Each rule has exactly one owner: the context that keeps all the data the rule reads.

| Card | Rule | Owner | Why this owner |
|---|---|---|---|
| 1 | A room never has two Confirmed reservations that share a night. | Reservations | It keeps every reservation of the room, so it can check them all together. |
| 2 | Check-out must be after check-in. | Reservations | The stay is its word, and it refuses wrong dates before anything else happens. |
| 3 | Cancelling a reservation frees its nights for new bookings. | Reservations | It keeps the reservation status, and only Confirmed reservations block a room; Cancelled ones do not. |
| 4 | A room that is out of service is not offered to guests. | Rooms | It keeps which rooms are on sale, so it only lists rooms in service. |
| 5 | The nightly price depends on the room type (Deluxe costs more than Standard). | Rooms | It keeps each room's type and price. |
| 6 | The deposit is 30% of the stay's price. | Payments | Money rules belong to Payments; it asks Rooms for the nightly price. |
| 7 | Only a Paid deposit can be refunded. | Payments | It keeps each deposit's status (Paid or Declined). |
| 8 | A failed message is recorded as Failed and never changes the reservation. | Notifications | It keeps the message status (Sent or Failed); Reservations' status is not its data (rule R6). |

In our P04 code cards 1–3 already live in Reservations' classes: `Reservation.blocks` (card 1 and 3,
only CONFIRMED blocks), `DateRange.is_valid` (card 2) and `Reservation.cancel` (card 3). Card 8 is
half there: `BookingService.reserve` catches the sender's error and keeps the booking
(`notification_failed=True`); recording Failed comes with Notifications' own model.

## Between contexts

One subsection per arrow on the draw.io page "Context map". Only the listed fields cross a border;
everything else stays inside its context.

### Reservations → Notifications: ReservationConfirmed (event)

Sent when: a reservation is saved as Confirmed.

Fields:
- reservationId: R101
- guestEmail: maya@example.com
- roomNumber: R7
- checkIn: 2026-11-12
- checkOut: 2026-11-14

Reservations does not wait for an answer. A failed message never changes R101 (rule R6).

Never crosses: Reservations' list of reservations. Notifications never reads it.

Today (P04 code) the announcement is still a method call, `NotificationSender.send_confirmation(reservation)`,
that passes the whole `Reservation`. In P06 these five fields become Notifications' own
`Confirmation` dataclass (`reservation_id`, `guest_email`, `room_number`, `check_in`, `check_out`)
in `hotel_booking/notifications/__init__.py`, so Notifications no longer imports `Reservation`.

### Reservations → Rooms: which rooms exist? (question)

Sent when: Reservations needs the rooms on sale, to search free rooms for a stay or to check that
the room a guest asks for exists.

What Reservations sends: nothing but the question (later: the stay, so Rooms can leave out rooms that
are out of service on those nights).

The answer and its fields: the list of rooms on sale, each with
- number: R7
- type: Standard (R8: Deluxe)

Reservations waits for the list, then applies its own booking rule to it.

Never crosses: nightly prices and the out-of-service list itself; Rooms answers only with rooms on sale.
In the other direction Rooms never sees reservations, guests or stays it was not asked about.

Today (P04 code) the answer is the `rooms: list[Room]` passed to `BookingService` by `main.py`.

### Reservations → Payments: take a deposit (question, from P17)

Sent when: a guest books and the hotel wants a deposit (comes with P17).

What Reservations sends:
- reservationId: R101
- amount: 30% of the stay's price, e.g. 2 nights × 100 = 200 → 60

The answer and its fields:
- reservationId: R101
- status: Paid or Declined

Reservations waits for the answer.

Never crosses: card numbers and the payment provider's details stay in Payments; the guest's other
reservations and the booking rule stay in Reservations.

Not in code yet: the deposit and the Payments context arrive in P17.
