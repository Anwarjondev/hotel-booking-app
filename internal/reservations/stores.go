package reservations

import (
	"fmt"

	"hotelbooking/internal/rooms"
)

// ReservationStore abstracts persistence of reservations.
type ReservationStore interface {
	HasOverlap(room rooms.Room, stay DateRange) bool
	Save(reservation *Reservation) error
	Find(id string) *Reservation
	Cancel(id string) bool
	CountConfirmed(room rooms.Room, stay DateRange) int
	NextID() string
}

// InMemoryReservationStore keeps reservations in a slice in memory.
type InMemoryReservationStore struct {
	rows []*Reservation
	next int
}

// NewInMemoryReservationStore creates an empty in-memory reservation store.
func NewInMemoryReservationStore() *InMemoryReservationStore {
	return &InMemoryReservationStore{next: 100}
}

func (s *InMemoryReservationStore) NextID() string {
	s.next++
	return fmt.Sprintf("R%d", s.next)
}

func (s *InMemoryReservationStore) HasOverlap(room rooms.Room, stay DateRange) bool {
	for _, row := range s.rows {
		if row.Blocks(room, stay) {
			return true
		}
	}
	return false
}

func (s *InMemoryReservationStore) Save(reservation *Reservation) error {
	s.rows = append(s.rows, reservation)
	return nil
}

func (s *InMemoryReservationStore) Find(id string) *Reservation {
	for _, row := range s.rows {
		if row.ID == id {
			return row
		}
	}
	return nil
}

func (s *InMemoryReservationStore) Cancel(id string) bool {
	res := s.Find(id)
	if res == nil {
		return false
	}
	return res.Cancel()
}

func (s *InMemoryReservationStore) CountConfirmed(room rooms.Room, stay DateRange) int {
	confirmed := 0
	for _, row := range s.rows {
		if row.Blocks(room, stay) {
			confirmed++
		}
	}
	return confirmed
}
