package reservations

import (
	"errors"
	"sync"
	"testing"
	"time"

	"hotelbooking/internal/notifications"
	"hotelbooking/internal/rooms"
)

func date(year, month, day int) time.Time {
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

type failingNotificationSender struct{}

func (failingNotificationSender) SendConfirmation(_ notifications.ConfirmationMessage) error {
	return errors.New("smtp down")
}

type smsNotificationSender struct {
	sent []string
}

func (s *smsNotificationSender) SendConfirmation(msg notifications.ConfirmationMessage) error {
	s.sent = append(s.sent, msg.ReservationID)
	return nil
}

func setupService(sender notifications.NotificationSender) (*BookingService, *InMemoryReservationStore, rooms.Room, rooms.Room) {
	r7 := rooms.Room{Number: "R7", Type: "Double"}
	r8 := rooms.Room{Number: "R8", Type: "Suite"}
	catalog := rooms.NewCatalog([]rooms.Room{r7, r8})
	store := NewInMemoryReservationStore()
	svc := NewBookingService(catalog, store, sender)
	return svc, store, r7, r8
}

func TestMayaGetsR7WhenItIsFree(t *testing.T) {
	emails := &notifications.EmailNotificationSender{}
	svc, _, r7, _ := setupService(emails)
	maya := Guest{Name: "Maya", Email: "maya@example.com"}
	stay := DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}

	res := svc.Reserve(maya, r7, stay)
	if res.Outcome != OutcomeAccepted || res.ReservationID != "R101" {
		t.Fatalf("expected Accepted R101, got %v", res)
	}
}

func TestOmarIsRefusedWhenANightIsShared(t *testing.T) {
	emails := &notifications.EmailNotificationSender{}
	svc, _, r7, _ := setupService(emails)
	maya := Guest{Name: "Maya", Email: "maya@example.com"}
	omar := Guest{Name: "Omar", Email: "omar@example.com"}

	svc.Reserve(maya, r7, DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)})
	res := svc.Reserve(omar, r7, DateRange{CheckIn: date(2026, 11, 13), CheckOut: date(2026, 11, 15)})
	if res.Outcome != OutcomeUnavailable {
		t.Fatalf("expected Unavailable, got %v", res)
	}
}

func TestNoraCanArriveOnTheDayMayaLeaves(t *testing.T) {
	emails := &notifications.EmailNotificationSender{}
	svc, _, r7, _ := setupService(emails)
	maya := Guest{Name: "Maya", Email: "maya@example.com"}
	nora := Guest{Name: "Nora", Email: "nora@example.com"}

	svc.Reserve(maya, r7, DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)})
	res := svc.Reserve(nora, r7, DateRange{CheckIn: date(2026, 11, 14), CheckOut: date(2026, 11, 16)})
	if res.Outcome != OutcomeAccepted {
		t.Fatalf("expected Accepted, got %v", res)
	}
}

func TestCheckOutMustBeAfterCheckIn(t *testing.T) {
	emails := &notifications.EmailNotificationSender{}
	svc, _, _, r8 := setupService(emails)
	omar := Guest{Name: "Omar", Email: "omar@example.com"}

	res := svc.Reserve(omar, r8, DateRange{CheckIn: date(2026, 11, 15), CheckOut: date(2026, 11, 15)})
	if res.Outcome != OutcomeInvalidDates {
		t.Fatalf("expected InvalidDates, got %v", res)
	}
}

func TestCancellingFreesTheRoomAgain(t *testing.T) {
	emails := &notifications.EmailNotificationSender{}
	svc, _, r7, _ := setupService(emails)
	maya := Guest{Name: "Maya", Email: "maya@example.com"}
	stay := DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}

	res := svc.Reserve(maya, r7, stay)
	if !svc.Cancel(res.ReservationID) {
		t.Fatal("expected Cancel to return true")
	}
	free := svc.FindFreeRooms(stay)
	if len(free) != 2 {
		t.Fatalf("expected 2 free rooms after cancel, got %d", len(free))
	}
}

func TestOneConfirmationPerAcceptedBooking(t *testing.T) {
	emails := &notifications.EmailNotificationSender{}
	svc, _, r7, _ := setupService(emails)
	maya := Guest{Name: "Maya", Email: "maya@example.com"}
	omar := Guest{Name: "Omar", Email: "omar@example.com"}

	svc.Reserve(maya, r7, DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)})
	svc.Reserve(omar, r7, DateRange{CheckIn: date(2026, 11, 13), CheckOut: date(2026, 11, 15)})
	if emails.Sent() != 1 {
		t.Fatalf("expected 1 confirmation sent, got %d", emails.Sent())
	}
}

func TestAFailedConfirmationKeepsTheBooking(t *testing.T) {
	svc, store, r7, _ := setupService(failingNotificationSender{})
	maya := Guest{Name: "Maya", Email: "maya@example.com"}
	stay := DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}

	res := svc.Reserve(maya, r7, stay)
	if res.Outcome != OutcomeAccepted {
		t.Fatalf("expected Accepted even if notification fails, got %v", res)
	}
	if store.CountConfirmed(r7, stay) != 1 {
		t.Fatalf("expected 1 confirmed booking, got %d", store.CountConfirmed(r7, stay))
	}
}

func TestSMSConfirmationsNeedNoChangeToBookingService(t *testing.T) {
	sms := &smsNotificationSender{}
	svc, _, r7, _ := setupService(sms)
	maya := Guest{Name: "Maya", Email: "maya@example.com"}
	stay := DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}

	res := svc.Reserve(maya, r7, stay)
	if len(sms.sent) != 1 || sms.sent[0] != res.ReservationID {
		t.Fatalf("expected SMS for %s, got %v", res.ReservationID, sms.sent)
	}
}

func TestTheStoreRefusesAnOverlappingSaveEvenWithoutThePreCheck(t *testing.T) {
	store := NewInMemoryReservationStore()
	r7 := rooms.Room{Number: "R7", Type: "Double"}
	stay1 := DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}
	stay2 := DateRange{CheckIn: date(2026, 11, 13), CheckOut: date(2026, 11, 15)}

	if err := store.Save(NewReservation("R101", Guest{Name: "Maya"}, r7, stay1)); err != nil {
		t.Fatalf("unexpected error saving first reservation: %v", err)
	}
	err := store.Save(NewReservation("R102", Guest{Name: "Omar"}, r7, stay2))
	if !errors.Is(err, ErrOverlap) {
		t.Fatalf("expected ErrOverlap, got %v", err)
	}
}

func TestTwoBookingsAtTheSameMomentGiveTheRoomOneReservation(t *testing.T) {
	emails := &notifications.EmailNotificationSender{}
	svc, store, r7, _ := setupService(emails)
	svc.SlowStep = 30 * time.Millisecond
	stay := DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}

	var r1, r2 BookingResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		r1 = svc.Reserve(Guest{Name: "Maya"}, r7, stay)
	}()
	go func() {
		defer wg.Done()
		r2 = svc.Reserve(Guest{Name: "Omar"}, r7, stay)
	}()
	wg.Wait()

	accepted := 0
	if r1.Outcome == OutcomeAccepted {
		accepted++
	}
	if r2.Outcome == OutcomeAccepted {
		accepted++
	}
	if accepted != 1 {
		t.Fatalf("expected exactly 1 accepted, got %d (%v, %v)", accepted, r1, r2)
	}
	if store.CountConfirmed(r7, stay) != 1 {
		t.Fatalf("expected 1 confirmed in store, got %d", store.CountConfirmed(r7, stay))
	}
}
