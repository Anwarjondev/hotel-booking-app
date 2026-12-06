Peak: 1,440 visitors × 20 searches = 28,800 searches a day → 0.33 a second on average × peak factor 10 = 3.33 searches a second = 200 a minute (S1).

# L04 notes: from one laptop to a web app

Our three answers from lecture L04 (load estimate and the path of a request to the database).
The first line above is the peak; P07 Step 1 (docs/capacity.md) starts from it.

## 1. How busy is the booking page at the peak?
- 1,440 visitors a day (about one a minute), each tries about 20 date combinations: 28,800 searches a day.
- 28,800 ÷ 86,400 s = 0.33 searches a second on average; the busiest minutes (Friday evenings, holiday sales) are about 10× the average.
- Peak: 3.33 searches a second = 200 a minute. That is exactly quality scenario S1 (200 guests search within one minute, p95 ≤ 1 s).
- Each search asks the store once per room, so with 40 rooms the database answers 3.33 × 40 ≈ 133 questions a second at the peak.

## 2. What stops the console app from serving guests?
1. No network entry: only the person at the laptop can search or book; there is no address to send a request to.
2. Data lost on restart: the reservations are a list in memory, so stopping the program deletes every booking.
3. Two copies do not share bookings: each copy of the app has its own list, so both can accept R7 for the same nights.

Fixes: an HTTP API on an address (1), the reservations as rows in a database (2), and instances that keep no state
between requests so any copy sees the same rows (3, a "stateless instance"; scaling out comes later).

## 3. How does a booking travel from the guest to the database and back?
1. The client sends `POST /reservations` with a JSON body (guestName, guestEmail, room, checkIn, checkOut).
2. The endpoint reads and checks the shape of the request, then calls `BookingService.reserve` once.
3. BookingService asks the store for an overlap; the store asks the database; the new reservation is saved as a row.
4. toHttp turns the booking answer into HTTP: Accepted → 201 with the id, Unavailable → 409, InvalidDates → 400.
   Every error has the same shape, problem details (RFC 9457): `title`, `status`, `detail`; clients compare `title`.
5. A long list of results is paged with a cursor: `limit` and `after` (the last item the client has seen), and `next` in the answer.
