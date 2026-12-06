package reservations

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrIdempotencyKeyReused is returned when the same Idempotency-Key is used with a different request.
var ErrIdempotencyKeyReused = errors.New("idempotency key reused with different request")

// KeyClaim describes the state of an idempotency key claim.
type KeyClaim struct {
	Owned      bool
	StatusCode int
	Body       []byte
}

// IdempotencyStore manages Idempotency-Key records.
type IdempotencyStore interface {
	Claim(ctx context.Context, key, requestHash string) (KeyClaim, error)
	Complete(ctx context.Context, key string, statusCode int, body []byte) error
	Release(ctx context.Context, key string) error
}

type idempotencyRecord struct {
	requestHash string
	completed   bool
	statusCode  int
	body        []byte
}

// InMemoryIdempotencyStore is a mutex-protected map store for tests and local runs.
type InMemoryIdempotencyStore struct {
	mu      sync.Mutex
	records map[string]idempotencyRecord
}

// NewInMemoryIdempotencyStore creates an empty in-memory IdempotencyStore.
func NewInMemoryIdempotencyStore() *InMemoryIdempotencyStore {
	return &InMemoryIdempotencyStore{
		records: make(map[string]idempotencyRecord),
	}
}

func (s *InMemoryIdempotencyStore) Claim(_ context.Context, key, requestHash string) (KeyClaim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, exists := s.records[key]
	if !exists {
		s.records[key] = idempotencyRecord{requestHash: requestHash}
		return KeyClaim{Owned: true}, nil
	}
	if rec.requestHash != requestHash {
		return KeyClaim{}, ErrIdempotencyKeyReused
	}
	if rec.completed {
		copied := make([]byte, len(rec.body))
		copy(copied, rec.body)
		return KeyClaim{Owned: false, StatusCode: rec.statusCode, Body: copied}, nil
	}
	return KeyClaim{Owned: false}, nil
}

func (s *InMemoryIdempotencyStore) Complete(_ context.Context, key string, statusCode int, body []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, exists := s.records[key]
	if !exists {
		return nil
	}
	copied := make([]byte, len(body))
	copy(copied, body)
	rec.completed = true
	rec.statusCode = statusCode
	rec.body = copied
	s.records[key] = rec
	return nil
}

func (s *InMemoryIdempotencyStore) Release(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.records, key)
	return nil
}

// PostgresIdempotencyStore stores idempotency keys in PostgreSQL.
type PostgresIdempotencyStore struct {
	pool *pgxpool.Pool
}

// NewPostgresIdempotencyStore creates a PostgreSQL-backed IdempotencyStore.
func NewPostgresIdempotencyStore(pool *pgxpool.Pool) *PostgresIdempotencyStore {
	return &PostgresIdempotencyStore{pool: pool}
}

func (s *PostgresIdempotencyStore) Claim(ctx context.Context, key, requestHash string) (KeyClaim, error) {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO idempotency_keys (key, request_hash)
		VALUES ($1, $2)
	`, key, requestHash)
	if err == nil {
		return KeyClaim{Owned: true}, nil
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return KeyClaim{}, err
	}

	var storedHash string
	var statusCode *int
	var body []byte
	err = s.pool.QueryRow(ctx, `
		SELECT request_hash, status_code, response_body
		FROM idempotency_keys
		WHERE key = $1
	`, key).Scan(&storedHash, &statusCode, &body)
	if err != nil {
		return KeyClaim{}, err
	}
	if storedHash != requestHash {
		return KeyClaim{}, ErrIdempotencyKeyReused
	}
	if statusCode != nil {
		return KeyClaim{Owned: false, StatusCode: *statusCode, Body: body}, nil
	}
	return KeyClaim{Owned: false}, nil
}

func (s *PostgresIdempotencyStore) Complete(ctx context.Context, key string, statusCode int, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := s.pool.Exec(ctx, `
		UPDATE idempotency_keys
		SET status_code = $2, response_body = $3
		WHERE key = $1
	`, key, statusCode, body)
	return err
}

func (s *PostgresIdempotencyStore) Release(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := s.pool.Exec(ctx, `DELETE FROM idempotency_keys WHERE key = $1`, key)
	return err
}
