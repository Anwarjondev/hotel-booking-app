package booking

// ReservationStore abstracts persistence of reservations.
type ReservationStore interface {
	HasOverlap(room Room, stay DateRange) bool
	Save(reservation *Reservation)
	Find(id string) *Reservation
	CountConfirmed(room Room, stay DateRange) int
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
	return "R" + itoa(s.next)
}

func (s *InMemoryReservationStore) HasOverlap(room Room, stay DateRange) bool {
	for _, row := range s.rows {
		if row.Blocks(room, stay) {
			return true
		}
	}
	return false
}

func (s *InMemoryReservationStore) Save(reservation *Reservation) {
	s.rows = append(s.rows, reservation)
}

func (s *InMemoryReservationStore) Find(id string) *Reservation {
	for _, row := range s.rows {
		if row.ID == id {
			return row
		}
	}
	return nil
}

func (s *InMemoryReservationStore) CountConfirmed(room Room, stay DateRange) int {
	confirmed := 0
	for _, row := range s.rows {
		if row.Blocks(room, stay) {
			confirmed++
		}
	}
	return confirmed
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := make([]byte, 0, 12)
	for n > 0 {
		buf = append(buf, byte('0'+n%10))
		n /= 10
	}
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf)
}
