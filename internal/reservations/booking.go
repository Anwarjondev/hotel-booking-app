package reservations

import (
	"time"

	"hotelbooking/internal/notifications"
	"hotelbooking/internal/rooms"
)

// BookingOutcome describes the result of a Reserve attempt.
type BookingOutcome string

const (
	OutcomeAccepted     BookingOutcome = "Accepted"
	OutcomeUnavailable  BookingOutcome = "Unavailable"
	OutcomeInvalidDates BookingOutcome = "InvalidDates"
)

// BookingResult holds the outcome and optional reservation ID.
type BookingResult struct {
	Outcome       BookingOutcome
	ReservationID string
}

func (r BookingResult) String() string {
	if r.ReservationID != "" {
		return string(r.Outcome) + " " + r.ReservationID
	}
	return string(r.Outcome)
}

// BookingService coordinates availability search, reservation, and cancellation.
type BookingService struct {
	catalog       *rooms.Catalog
	store         ReservationStore
	notifications notifications.NotificationSender
	SlowStep      time.Duration
}

// NewBookingService constructs a BookingService with injected module dependencies.
func NewBookingService(catalog *rooms.Catalog, store ReservationStore, sender notifications.NotificationSender) *BookingService {
	return &BookingService{
		catalog:       catalog,
		store:         store,
		notifications: sender,
	}
}

// FindFreeRooms returns rooms that have no overlapping confirmed reservations.
func (s *BookingService) FindFreeRooms(stay DateRange) []rooms.Room {
	if !stay.IsValid() {
		return nil
	}
	var free []rooms.Room
	for _, room := range s.catalog.All() {
		if !s.store.HasOverlap(room, stay) {
			free = append(free, room)
		}
	}
	return free
}

// Reserve attempts to book a room for guest and stay.
func (s *BookingService) Reserve(guest Guest, room rooms.Room, stay DateRange) BookingResult {
	if !stay.IsValid() {
		return BookingResult{Outcome: OutcomeInvalidDates}
	}
	if s.store.HasOverlap(room, stay) {
		return BookingResult{Outcome: OutcomeUnavailable}
	}
	if s.SlowStep > 0 {
		time.Sleep(s.SlowStep)
	}
	res := NewReservation(s.store.NextID(), guest, room, stay)
	if err := s.store.Save(res); err != nil {
		return BookingResult{Outcome: OutcomeUnavailable}
	}
	_ = s.notifications.SendConfirmation(notifications.ConfirmationMessage{
		ReservationID: res.ID,
		GuestName:     guest.Name,
		GuestEmail:    guest.Email,
		RoomNumber:    room.Number,
	})
	return BookingResult{Outcome: OutcomeAccepted, ReservationID: res.ID}
}

// Cancel cancels an existing reservation by ID.
func (s *BookingService) Cancel(reservationID string) bool {
	return s.store.Cancel(reservationID)
}

// FindReservation retrieves a reservation by ID.
func (s *BookingService) FindReservation(reservationID string) *Reservation {
	return s.store.Find(reservationID)
}
