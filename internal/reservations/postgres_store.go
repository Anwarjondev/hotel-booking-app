package reservations

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"hotelbooking/internal/rooms"
)

// PostgresRoomCatalog loads rooms from PostgreSQL.
type PostgresRoomCatalog struct {
	pool *pgxpool.Pool
}

// NewPostgresRoomCatalog creates a room catalog backed by PostgreSQL.
func NewPostgresRoomCatalog(pool *pgxpool.Pool) *PostgresRoomCatalog {
	return &PostgresRoomCatalog{pool: pool}
}

// All returns all rooms ordered by number.
func (c *PostgresRoomCatalog) All(ctx context.Context) ([]rooms.Room, error) {
	rows, err := c.pool.Query(ctx, `SELECT number, type FROM rooms ORDER BY number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []rooms.Room
	for rows.Next() {
		var r rooms.Room
		if err := rows.Scan(&r.Number, &r.Type); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PostgresReservationStore stores reservations in PostgreSQL.
type PostgresReservationStore struct {
	pool *pgxpool.Pool
}

// NewPostgresReservationStore creates a PostgreSQL-backed ReservationStore.
func NewPostgresReservationStore(pool *pgxpool.Pool) *PostgresReservationStore {
	return &PostgresReservationStore{pool: pool}
}

func (s *PostgresReservationStore) NextID() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var id int64
	if err := s.pool.QueryRow(ctx, `SELECT nextval('reservation_ids')`).Scan(&id); err == nil {
		return fmt.Sprintf("R%d", id)
	}
	return fmt.Sprintf("R%d", time.Now().UnixNano())
}

func (s *PostgresReservationStore) HasOverlap(room rooms.Room, stay DateRange) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM reservations
			WHERE room = $1
			  AND status = 'Confirmed'
			  AND check_in < $3
			  AND $2 < check_out
		)
	`, room.Number, stay.CheckIn, stay.CheckOut).Scan(&exists)
	if err != nil {
		return false
	}
	return exists
}

func (s *PostgresReservationStore) Save(reservation *Reservation) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := s.pool.Exec(ctx, `
		INSERT INTO reservations (id, guest_name, guest_email, room, check_in, check_out, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, reservation.ID, reservation.Guest.Name, reservation.Guest.Email, reservation.Room.Number, reservation.Stay.CheckIn, reservation.Stay.CheckOut, string(reservation.Status))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23P01" {
			return ErrOverlap
		}
		return err
	}
	return nil
}

func (s *PostgresReservationStore) Find(id string) *Reservation {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var res Reservation
	var roomNumber string
	var status string
	err := s.pool.QueryRow(ctx, `
		SELECT id, guest_name, guest_email, room, check_in, check_out, status
		FROM reservations
		WHERE id = $1
	`, id).Scan(&res.ID, &res.Guest.Name, &res.Guest.Email, &roomNumber, &res.Stay.CheckIn, &res.Stay.CheckOut, &status)
	if err != nil {
		return nil
	}
	res.Room = rooms.Room{Number: roomNumber}
	res.Status = ReservationStatus(status)
	return &res
}

func (s *PostgresReservationStore) Cancel(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tag, err := s.pool.Exec(ctx, `
		UPDATE reservations SET status = 'Cancelled'
		WHERE id = $1 AND status = 'Confirmed'
	`, id)
	if err != nil {
		return false
	}
	return tag.RowsAffected() > 0
}

func (s *PostgresReservationStore) CountConfirmed(room rooms.Room, stay DateRange) int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var count int
	_ = s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM reservations
		WHERE room = $1
		  AND status = 'Confirmed'
		  AND check_in < $3
		  AND $2 < check_out
	`, room.Number, stay.CheckIn, stay.CheckOut).Scan(&count)
	return count
}
