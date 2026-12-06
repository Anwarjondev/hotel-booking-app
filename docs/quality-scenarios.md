# Quality scenarios

What "good" means for the hotel app, with a number for each. Every design from P05 on is judged
against S1–S6. The "Checked in" line says which practice proves or measures each one.

## Stakeholders

| Who | What they care about |
|---|---|
| Guest | Finds a free room quickly; never loses a booking |
| Receptionist | Never promises one room twice; can cancel at the desk |
| Hotel manager (domain expert) | Knows the rules; wants deposits and SMS soon |
| Development team | Can change one area without breaking the others |
| Email/SMS and payment providers | Outside systems that can be slow or down |

## S3 · Availability: a failed message keeps the booking

| Part | S3 |
|---|---|
| Source | The email provider |
| Stimulus | It stops answering |
| Environment | For 10 minutes, during normal bookings |
| Artifact | BookingService.reserve and the notification sender |
| Response | Every valid booking is still Accepted and saved; the failed message is reported |
| Measure | 0 lost bookings; every failed message is counted |
| Checked in | P04 (R6 test, done) and P10 |

Already proven for one booking by `test_a_failed_confirmation_keeps_the_booking` in
`test_booking_service.py`: the sender raises, the result is still `Accepted R101`,
`notification_failed` is `True` and the store holds 1 reservation.

## S1 · Performance: free-room search under load

| Part | S1 |
|---|---|
| Source | 200 guests |
| Stimulus | They search free rooms for 12–14 Nov |
| Environment | Within one minute, normal operation |
| Artifact | The free-room search: BookingService.find_free_rooms |
| Response | Every guest gets the correct list of free rooms |
| Measure | p95 response time ≤ 1 second (190 of the 200 searches answer within 1 s) |
| Checked in | P08 (cache) and P23 (load test) |

## S2 · Data integrity: no double booking under concurrency

| Part | S2 |
|---|---|
| Source | 100 pairs of guests |
| Stimulus | Each pair books the same room for the same nights at the same moment |
| Environment | Concurrent requests, normal operation |
| Artifact | BookingService.reserve and the reservation store |
| Response | In each pair one guest gets Confirmed, the other gets Unavailable |
| Measure | Exactly 1 Confirmed reservation per pair; 0 double bookings |
| Checked in | P09: one pair through `tools/race_http.py`, with one instance and with two, gives one 201 and one 409 and exactly 1 Confirmed row (the exclusion constraint `reservations_no_overlap`, ADR-003); `--race` prints "Only one guest has R7."; two tests in test_api.py. The 100-pair load is left for P23. |

## S4 · Security: a guest cannot read someone else's reservation

| Part | S4 |
|---|---|
| Source | A signed-in guest |
| Stimulus | Tries 100 times to read another guest's reservation (e.g. guessing ids R101, R102 …) |
| Environment | Normal operation, the API is reachable |
| Artifact | The reservation look-up (R5 · View) |
| Response | Every attempt is refused; the guest only ever sees their own reservations |
| Measure | 0 of 100 attempts show a reservation to the wrong guest |
| Checked in | P21 |

## S5 · Modifiability: SMS confirmations

| Part | S5 |
|---|---|
| Source | The hotel manager |
| Stimulus | Asks for SMS confirmations as well as email |
| Environment | At development time |
| Artifact | The notification sender and the composition root |
| Response | A new sender class is added; BookingService is not edited |
| Measure | 0 changes to BookingService; at most 2 files change |
| Checked in | P04 (SMS sender, done: `SmsNotificationSender` in hotel_booking/notifications.py plus its test) |

## S6 · Sustainability: energy per 1,000 searches

| Part | S6 |
|---|---|
| Source | The development team |
| Stimulus | Changes the app (for example adds a cache to the free-room search) |
| Environment | The same 1,000 completed searches, run before and after the change |
| Artifact | The free-room search and the server it runs on |
| Response | The same useful work is done with less energy |
| Measure | At least 20% fewer watt-hours per 1,000 completed searches (e.g. 50 Wh → 38 Wh = 24% less) |
| Checked in | P08 and P24 |
