package booking

import "time"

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
	rooms         []Room
	store         ReservationStore
	notifications NotificationSender
	SlowStep      time.Duration
}

// NewBookingService constructs a BookingService with injected dependencies.
func NewBookingService(rooms []Room, store ReservationStore, notifications NotificationSender) *BookingService {
	return &BookingService{
		rooms:         rooms,
		store:         store,
		notifications: notifications,
	}
}

// FindFreeRooms returns rooms that have no overlapping confirmed reservations.
func (s *BookingService) FindFreeRooms(stay DateRange) []Room {
	if !stay.IsValid() {
		return nil
	}
	var free []Room
	for _, room := range s.rooms {
		if !s.store.HasOverlap(room, stay) {
			free = append(free, room)
		}
	}
	return free
}

// Reserve attempts to book a room for guest and stay.
func (s *BookingService) Reserve(guest Guest, room Room, stay DateRange) BookingResult {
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
	s.store.Save(res)
	_ = s.notifications.SendConfirmation(res)
	return BookingResult{Outcome: OutcomeAccepted, ReservationID: res.ID}
}

// Cancel cancels an existing reservation by ID.
func (s *BookingService) Cancel(reservationID string) bool {
	res := s.store.Find(reservationID)
	if res == nil {
		return false
	}
	return res.Cancel()
}
