// P03 · Hotel booking, first version: one file, everything kept in memory.
// go run .          -> the normal demo
// go run . --race   -> two guests book the same room at the same moment
package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// The stay: check-in day included, check-out day excluded (half-open).
type DateRange struct {
	CheckIn  time.Time
	CheckOut time.Time
}

func (stay DateRange) IsValid() bool {
	return stay.CheckOut.After(stay.CheckIn)
}

// Two stays overlap when they share at least one night.
func (stay DateRange) Overlaps(other DateRange) bool {
	return stay.CheckIn.Before(other.CheckOut) && other.CheckIn.Before(stay.CheckOut)
}

type Guest struct {
	Name  string
	Email string
}

type Room struct {
	Number string
	Type   string
}

// Go has no enum keyword: a named string type with two constants does the same job.
type ReservationStatus string

const (
	Confirmed ReservationStatus = "Confirmed"
	Cancelled ReservationStatus = "Cancelled"
)

type Reservation struct {
	ID     string
	Guest  Guest
	Room   Room
	Stay   DateRange
	Status ReservationStatus
}

func NewReservation(id string, guest Guest, room Room, stay DateRange) *Reservation {
	return &Reservation{ID: id, Guest: guest, Room: room, Stay: stay, Status: Confirmed}
}

// A reservation blocks a request when it is still Confirmed for the same room and shares a night.
func (reservation *Reservation) Blocks(room Room, stay DateRange) bool {
	return reservation.Status == Confirmed && reservation.Room == room && reservation.Stay.Overlaps(stay)
}

func (reservation *Reservation) Cancel() bool {
	if reservation.Status == Cancelled {
		return false
	}
	reservation.Status = Cancelled
	return true
}

// Keeps reservations in a list. A later practice replaces it with a database.
type ReservationStore struct {
	rows []*Reservation
}

func (store *ReservationStore) Count() int {
	return len(store.rows)
}

func (store *ReservationStore) HasOverlap(room Room, stay DateRange) bool {
	for _, row := range store.rows {
		if row.Blocks(room, stay) {
			return true
		}
	}
	return false
}

func (store *ReservationStore) Save(reservation *Reservation) {
	store.rows = append(store.rows, reservation)
}

// Returns nil when no reservation has that id.
func (store *ReservationStore) Find(id string) *Reservation {
	for _, row := range store.rows {
		if row.ID == id {
			return row
		}
	}
	return nil
}

func (store *ReservationStore) CountConfirmed(room Room, stay DateRange) int {
	confirmed := 0
	for _, row := range store.rows {
		if row.Blocks(room, stay) {
			confirmed++
		}
	}
	return confirmed
}

// Simulated: sends nothing and needs no network. P04 moves this dependency behind an interface.
type EmailSender struct {
	Sent int
}

func (email *EmailSender) SendConfirmation(reservation *Reservation) {
	email.Sent++
}

type BookingResult struct {
	Outcome       string
	ReservationID string
}

// Printing a BookingResult uses this method, the way ToString does in C#.
func (result BookingResult) String() string {
	if result.ReservationID == "" {
		return result.Outcome
	}
	return result.Outcome + " " + result.ReservationID
}

type BookingService struct {
	rooms    []Room
	store    *ReservationStore
	email    *EmailSender
	slowStep time.Duration
}

func NewBookingService(rooms []Room, store *ReservationStore, email *EmailSender, slowStep time.Duration) *BookingService {
	return &BookingService{rooms: rooms, store: store, email: email, slowStep: slowStep}
}

func (service *BookingService) FindFreeRooms(stay DateRange) []Room {
	free := []Room{}
	for _, room := range service.rooms {
		if !service.store.HasOverlap(room, stay) {
			free = append(free, room)
		}
	}
	return free
}

func (service *BookingService) Reserve(guest Guest, room Room, stay DateRange) BookingResult {
	if !stay.IsValid() {
		return BookingResult{Outcome: "InvalidDates"}
	}
	if service.store.HasOverlap(room, stay) {
		return BookingResult{Outcome: "Unavailable"}
	}

	time.Sleep(service.slowStep) // zero normally; the race demo makes this step slow

	reservation := NewReservation(fmt.Sprintf("R%d", 101+service.store.Count()), guest, room, stay)
	service.store.Save(reservation)
	service.email.SendConfirmation(reservation)
	return BookingResult{Outcome: "Accepted", ReservationID: reservation.ID}
}

func (service *BookingService) Cancel(reservationID string) bool {
	reservation := service.store.Find(reservationID)
	return reservation != nil && reservation.Cancel()
}

var (
	r7   = Room{Number: "R7", Type: "Standard"}
	r8   = Room{Number: "R8", Type: "Deluxe"}
	maya = Guest{Name: "Maya", Email: "maya@example.com"}
	omar = Guest{Name: "Omar", Email: "omar@example.com"}
	nora = Guest{Name: "Nora", Email: "nora@example.com"}
)

func main() {
	if slices.Contains(os.Args[1:], "--race") {
		runRace()
	} else {
		runDemo()
	}
}

func runDemo() {
	store := &ReservationStore{}
	email := &EmailSender{}
	service := NewBookingService([]Room{r7, r8}, store, email, 0)

	fmt.Printf("Free rooms 12-14 Nov: %s\n", names(service.FindFreeRooms(nov(12, 14))))
	fmt.Printf("Maya books R7 12-14 Nov: %s\n", service.Reserve(maya, r7, nov(12, 14)))
	fmt.Printf("Omar books R7 13-15 Nov: %s\n", service.Reserve(omar, r7, nov(13, 15)))
	fmt.Printf("Nora books R7 14-16 Nov: %s\n", service.Reserve(nora, r7, nov(14, 16)))
	fmt.Printf("Omar books R8 15-15 Nov: %s\n", service.Reserve(omar, r8, nov(15, 15)))
	fmt.Printf("Free rooms 12-14 Nov: %s\n", names(service.FindFreeRooms(nov(12, 14))))
	fmt.Printf("Maya cancels R101: %s\n", boolText(service.Cancel("R101")))
	fmt.Printf("Free rooms 12-14 Nov: %s\n", names(service.FindFreeRooms(nov(12, 14))))
	fmt.Printf("Confirmation emails sent: %d\n", email.Sent)
}

func runRace() {
	store := &ReservationStore{}
	// Each request now spends half a second between checking and saving.
	service := NewBookingService([]Room{r7, r8}, store, &EmailSender{}, 500*time.Millisecond)
	stay := nov(12, 14)
	var mayaResult, omarResult BookingResult
	var requests sync.WaitGroup

	fmt.Println("Maya and Omar both book R7 for 12-14 Nov at the same moment...")
	requests.Add(2)
	go func() {
		defer requests.Done()
		mayaResult = service.Reserve(maya, r7, stay)
	}()
	time.Sleep(100 * time.Millisecond) // Omar clicks a moment after Maya
	go func() {
		defer requests.Done()
		omarResult = service.Reserve(omar, r7, stay)
	}()
	requests.Wait()

	fmt.Printf("Maya: %s\n", mayaResult)
	fmt.Printf("Omar: %s\n", omarResult)
	confirmed := store.CountConfirmed(r7, stay)
	fmt.Printf("Confirmed reservations for R7 on 12-14 Nov: %d\n", confirmed)
	if confirmed > 1 {
		fmt.Println("Double booking! Both requests checked before either one saved.")
	} else {
		fmt.Println("Only one guest has R7.")
	}
}

func nov(checkIn, checkOut int) DateRange {
	return DateRange{
		CheckIn:  time.Date(2026, time.November, checkIn, 0, 0, 0, 0, time.UTC),
		CheckOut: time.Date(2026, time.November, checkOut, 0, 0, 0, 0, time.UTC),
	}
}

func names(rooms []Room) string {
	numbers := make([]string, len(rooms))
	for index, room := range rooms {
		numbers[index] = room.Number
	}
	return strings.Join(numbers, ", ")
}

// Go prints booleans as true/false; the course output says True, so the demo spells it out.
func boolText(value bool) string {
	if value {
		return "True"
	}
	return "False"
}
