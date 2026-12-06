# P03 design notes

## Why design before code
Low-level design decides which classes the app has (DateRange, Guest, Room, Reservation, ReservationStore, BookingService, EmailSender), what data each one keeps and which methods it offers, and who calls whom during a request — for example that BookingService asks ReservationStore whether a room is already booked before it saves anything. Because the "does this stay share a night?" rule then has exactly one home (DateRange.overlaps), the website and the reception desk both call the same method, and a rule change is made once instead of in two copies that can drift apart. Changing a box or an arrow in a diagram is cheap; changing the same decision after the code is written is expensive.

## Where the methods live
- **Cancel()** lives in **Reservation**, because cancelling only changes the reservation's own status (Confirmed → Cancelled); the reservation is kept, not deleted, so it no longer blocks the room but stays as history. BookingService.Cancel(id) just finds the reservation in the store and asks it to cancel itself.
- **HasOverlap(room, stay)** lives in **ReservationStore**, because only the store can see all the reservations; it asks each one `Blocks(room, stay)`, and each reservation in turn uses `DateRange.Overlaps(other)`, so the night-sharing rule is written in exactly one place.

## Activity traces
- **Omar, R7, 13–15 November** (Maya has 12–14): First diamond: is check-out after check-in? Yes. Second diamond: does a Confirmed booking share a night? Yes, the 13th. The request ends at “Unavailable · save nothing”.
- **Nora, R7, 14–16 November** (Maya has 12–14): First diamond: is check-out after check-in? Yes. Second diamond: does a Confirmed booking share a night? No — Maya's last night is the 13th and Nora's first night is the 14th. The request goes on to “Save the reservation”, “Send the confirmation email” and ends at “Answer Accepted with the id” (the successful end).
- **Omar, R8, 15–15 November**: First diamond: is check-out after check-in? No — the 15th is not after the 15th, the stay has zero nights. The request ends at “InvalidDates · save nothing”; the second diamond is never reached.

## Prediction
Written before the first run: Nora's line will be `Nora books R7 14-16 Nov: Accepted R102`. She shares no night with Maya (Maya checks out on the 14th, Nora checks in on the 14th), and the id is R102 because ids are `R{101 + number of saved reservations}` and Omar's refused request saved nothing, so only R101 exists when Nora books.

## The race
**Prediction:** every single-request example passed, but if Maya and Omar book R7 for 12–14 November at the same moment, I expect R7 to end up with **2** Confirmed reservations, because nothing stops the second request from checking before the first one has saved.

**What I ran:** `python3 hotel_booking.py --race` (5 runs, every run ≈ 0.66 s, the same output every time):

```
Maya and Omar both book R7 for 12-14 Nov at the same moment...
Maya: Accepted R101
Omar: Accepted R102
Confirmed reservations for R7 on 12-14 Nov: 2
Double booking! Both requests checked before either one saved.
```

**What happened:** both requests called `store.has_overlap(R7, 12–14 Nov)` while the store was still empty (Maya at 0.0 s, Omar at 0.1 s), so both got `False`, and both then saved a Confirmed reservation (R101 at 0.5 s, R102 at 0.6 s), breaking R3 even though each request on its own is correct. The problem lives in `reserve()` between the check `self.store.has_overlap(room, stay)` and the act `self.store.save(reservation)` — the `time.sleep(self.slow_step_seconds)` gap — where another request can change the answer that was already checked (a check-then-act race condition).

Not fixed today on purpose: a lock in the code would only help while the app runs as one process, and real hotels run several copies. P09 fixes it in the database.
