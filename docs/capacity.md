# Capacity estimate: hotel booking app

These are estimates from assumptions, not measurements. P08 measures the real app.

## Assumptions
| Assumption | Value | Reason |
|---|---|---|
| Visitors per day | 1,440 | the booking page today: about one visitor a minute |
| Searches per visitor | 20 | guests try several dates |
| Bookings per day | 20 | 40 rooms, most stays are two nights |
| Peak factor | 10 | Friday evenings and holiday sales |
| Queries per search | 40 | FindFreeRooms asks once per room |

## Results
| Number | Calculation | Result |
|---|---|---|
| Searches, average | 28,800 ÷ 86,400 s | 0.33 per second |
| Searches, peak | 0.33 × 10 | 3.33 per second = 200 a minute (S1) |
| Database queries, peak | 3.33 × 40 rooms | 133 per second |
| Storage | 20 × 365 × 600 bytes | 4.38 MB a year |
| Bandwidth, peak | 3.33 × 2 KB and 0.17 × 2 MB | search 6.67 KB/s, photos 333 KB/s |

The peak agrees with the first line of docs/l04-notes.md: 3.33 searches a second, 200 a minute.

Checked with L04's calculation program (the same numbers, printed line by line):

```text
Searches per day: 1440 visitors x 20 = 28800
Searches per second: average 0.33, peak 3.33 (200 per minute)
Bookings: 20 per day, 0.0023 per second at peak, 1440 searches per booking
Database queries at peak: 3.33 searches/s x 40 rooms = 133.33 per second
Reservation storage: 20 x 365 x 600 bytes = 4.38 MB per year
Bandwidth at peak: search answers 6.67 KB/s, room photos 333.33 KB/s
```

What it means: bookings are rare (0.0023 a second at the peak, one per 1,440 searches) and the data is tiny
(4.38 MB a year), so one PostgreSQL is plenty for storage. The load is the search: 133 database queries a second
at the peak, for answers that hardly change. That is what P08 measures and caches first.

## To measure later
- p95 of 1,000 searches for 12–14 Nov, target ≤ 1 s (S1): P08.
  Answered in P08: 4.9 ms without a cache, 2.7 ms with the Redis cache (docs/cache-experiment.md). S1 is met.
- Database queries per search (GET /stats): P08.
  Answered in P08: 2 per search without a cache (one per room, as estimated); 2 per 1,000 searches with the cache
  (999 hits, 1 miss). With 40 rooms the 133 queries a second at the peak become about one miss per 30 s per stay.
