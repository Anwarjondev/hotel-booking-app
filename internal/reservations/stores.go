package reservations

import (
	"errors"
	"fmt"
	"sync"

	"hotelbooking/internal/rooms"
)

// ErrOverlap is returned when saving a confirmed reservation that overlaps an existing one.
var ErrOverlap = errors.New("overlapping reservation")

// ReservationStore abstracts persistence of reservations.
type ReservationStore interface {
	HasOverlap(room rooms.Room, stay DateRange) bool
	Save(reservation *Reservation) error
	Find(id string) *Reservation
	Cancel(id string) bool
	CountConfirmed(room rooms.Room, stay DateRange) int
	NextID() string
}

// InMemoryReservationStore keeps reservations in a mutex-protected slice in memory.
type InMemoryReservationStore struct {
	mu   sync.Mutex
	rows []*Reservation
	next int
}

// NewInMemoryReservationStore creates an empty in-memory reservation store.
func NewInMemoryReservationStore() *InMemoryReservationStore {
	return &InMemoryReservationStore{next: 100}
}

func (s *InMemoryReservationStore) NextID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return fmt.Sprintf("R%d", s.next)
}

func (s *InMemoryReservationStore) HasOverlap(room rooms.Room, stay DateRange) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, row := range s.rows {
		if row.Blocks(room, stay) {
			return true
		}
	}
	return false
}

// Save enforces the no-overlap rule atomically under the store mutex.
func (s *InMemoryReservationStore) Save(reservation *Reservation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reservation.Status == Confirmed {
		for _, row := range s.rows {
			if row.Blocks(reservation.Room, reservation.Stay) {
				return ErrOverlap
			}
		}
	}
	s.rows = append(s.rows, reservation)
	return nil
}

func (s *InMemoryReservationStore) Find(id string) *Reservation {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, row := range s.rows {
		if row.ID == id {
			return row
		}
	}
	return nil
}

func (s *InMemoryReservationStore) Cancel(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, row := range s.rows {
		if row.ID == id {
			return row.Cancel()
		}
	}
	return false
}

func (s *InMemoryReservationStore) CountConfirmed(room rooms.Room, stay DateRange) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	confirmed := 0
	for _, row := range s.rows {
		if row.Blocks(room, stay) {
			confirmed++
		}
	}
	return confirmed
}
