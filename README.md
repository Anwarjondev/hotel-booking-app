# hotel-booking-app (Go)

A hotel room booking app in Go, built step by step over the course practices **P03 → P12**. Guests search for free rooms, book a room for a stay, look at their booking, and cancel it.

## Architecture (end of P12)

- **Modular monolith** (P06, `docs/adr-001-modular-monolith.md`): `internal/rooms`, `internal/reservations`, `internal/payments`, and `internal/notifications` with compile-time package boundaries.
- **HTTP API** (P07, `net/http` on `:5080`, `docs/openapi.yaml`): `GET /rooms/availability`, `POST /reservations`, `GET /reservations/{id}`, `DELETE /reservations/{id}`, `GET /stats`, `GET /openapi.yaml` with RFC 9457 Problem Details.
- **PostgreSQL** (`db/init.sql`, `pgx/v5`): rooms, reservations, and idempotency keys.
- **Concurrency protection** (P09, `docs/adr-003-booking-concurrency.md`): PostgreSQL `EXCLUDE USING gist` constraint `reservations_no_overlap` and `reservation_ids` sequence.
- **Redis cache-aside** (P08, `docs/adr-002-cache-availability.md`): 30s TTL with version bump on booking and cancel.
- **Bounded confirmation queue** (P10, `docs/adr-004-notification-concurrency.md`): buffered channel (`HOTEL_QUEUE_CAPACITY`, default `10`) with worker goroutines (`HOTEL_WORKERS`, default `1`) and graceful drain on `SIGINT`/`SIGTERM`.
- **Idempotent booking & retry** (P11, `docs/adr-005-idempotent-booking.md`): `Idempotency-Key` header (replays `201`, rejects different payload with `422`) and `WithBackoff` exponential backoff + full jitter + deadline.
- **Read replica & read-your-writes** (P12, `docs/adr-006-read-replica.md`): streaming replica on `:5433`, `hotel-wrote-at` cookie routing reads to primary for `HOTEL_READ_YOUR_WRITES_SECONDS` (default `5s`), and `Hotel-Read-From: primary|replica` response header.

## Run

```bash
docker compose up -d --wait
HOTEL_DB_PORT=15432 HOTEL_REDIS_PORT=16379 go run .
```

Other modes and tools:

```bash
go test -race -v ./...
go run . --demo
go run . --race
go run ./tools/measure
go run ./tools/race_http
go run ./tools/burst
```
