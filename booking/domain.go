package booking

import "time"

// DateRange represents a stay where CheckIn is inclusive and CheckOut is exclusive.
type DateRange struct {
	CheckIn  time.Time
	CheckOut time.Time
}

// IsValid reports whether CheckOut is strictly after CheckIn.
func (stay DateRange) IsValid() bool {
	return stay.CheckOut.After(stay.CheckIn)
}

// Overlaps reports whether two stays share at least one night.
func (stay DateRange) Overlaps(other DateRange) bool {
	return stay.CheckIn.Before(other.CheckOut) && other.CheckIn.Before(stay.CheckOut)
}

// Guest represents a hotel guest.
type Guest struct {
	Name  string
	Email string
}

// Room represents a hotel room.
type Room struct {
	Number string
	Type   string
}

// ReservationStatus tracks whether a reservation is Confirmed or Cancelled.
type ReservationStatus string

const (
	Confirmed ReservationStatus = "Confirmed"
	Cancelled ReservationStatus = "Cancelled"
)

// Reservation represents a room booking for a guest and stay.
type Reservation struct {
	ID     string
	Guest  Guest
	Room   Room
	Stay   DateRange
	Status ReservationStatus
}

// NewReservation creates a confirmed reservation.
func NewReservation(id string, guest Guest, room Room, stay DateRange) *Reservation {
	return &Reservation{
		ID:     id,
		Guest:  guest,
		Room:   room,
		Stay:   stay,
		Status: Confirmed,
	}
}

// Blocks reports whether this reservation blocks a request for room and stay.
func (r *Reservation) Blocks(room Room, stay DateRange) bool {
	return r.Status == Confirmed && r.Room == room && r.Stay.Overlaps(stay)
}

// Cancel transitions a confirmed reservation to Cancelled.
func (r *Reservation) Cancel() bool {
	if r.Status == Cancelled {
		return false
	}
	r.Status = Cancelled
	return true
}
