package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"hotelbooking/booking"
)

func date(year, month, day int) time.Time {
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

func roomNumbers(rooms []booking.Room) string {
	names := make([]string, len(rooms))
	for i, r := range rooms {
		names[i] = r.Number
	}
	return strings.Join(names, ", ")
}

func runDemo() {
	r7 := booking.Room{Number: "R7", Type: "Double"}
	r8 := booking.Room{Number: "R8", Type: "Suite"}
	store := booking.NewInMemoryReservationStore()
	emails := &booking.EmailNotificationSender{}
	service := booking.NewBookingService([]booking.Room{r7, r8}, store, emails)

	maya := booking.Guest{Name: "Maya", Email: "maya@example.com"}
	omar := booking.Guest{Name: "Omar", Email: "omar@example.com"}
	nora := booking.Guest{Name: "Nora", Email: "nora@example.com"}

	nov12To14 := booking.DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}
	nov13To15 := booking.DateRange{CheckIn: date(2026, 11, 13), CheckOut: date(2026, 11, 15)}
	nov14To16 := booking.DateRange{CheckIn: date(2026, 11, 14), CheckOut: date(2026, 11, 16)}
	nov15To15 := booking.DateRange{CheckIn: date(2026, 11, 15), CheckOut: date(2026, 11, 15)}

	fmt.Printf("Free rooms 12-14 Nov: %s\n", roomNumbers(service.FindFreeRooms(nov12To14)))
	mayaBooking := service.Reserve(maya, r7, nov12To14)
	fmt.Printf("Maya books R7 12-14 Nov: %s\n", mayaBooking)
	fmt.Printf("Omar books R7 13-15 Nov: %s\n", service.Reserve(omar, r7, nov13To15))
	fmt.Printf("Nora books R7 14-16 Nov: %s\n", service.Reserve(nora, r7, nov14To16))
	fmt.Printf("Omar books R8 15-15 Nov: %s\n", service.Reserve(omar, r8, nov15To15))
	fmt.Printf("Free rooms 12-14 Nov: %s\n", roomNumbers(service.FindFreeRooms(nov12To14)))
	fmt.Printf("Maya cancels %s: %v\n", mayaBooking.ReservationID, service.Cancel(mayaBooking.ReservationID))
	fmt.Printf("Free rooms 12-14 Nov: %s\n", roomNumbers(service.FindFreeRooms(nov12To14)))
	fmt.Printf("Confirmation emails sent: %d\n", emails.Sent)
}

func runRace() {
	r7 := booking.Room{Number: "R7", Type: "Double"}
	store := booking.NewInMemoryReservationStore()
	emails := &booking.EmailNotificationSender{}
	service := booking.NewBookingService([]booking.Room{r7}, store, emails)
	service.SlowStep = 50 * time.Millisecond

	maya := booking.Guest{Name: "Maya", Email: "maya@example.com"}
	omar := booking.Guest{Name: "Omar", Email: "omar@example.com"}
	stay := booking.DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}

	fmt.Println("Maya and Omar both book R7 for 12-14 Nov at the same moment...")
	var mayaResult, omarResult booking.BookingResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		mayaResult = service.Reserve(maya, r7, stay)
	}()
	go func() {
		defer wg.Done()
		omarResult = service.Reserve(omar, r7, stay)
	}()
	wg.Wait()

	fmt.Printf("Maya: %s\n", mayaResult)
	fmt.Printf("Omar: %s\n", omarResult)
	fmt.Printf("Confirmed reservations for R7 on 12-14 Nov: %d\n", store.CountConfirmed(r7, stay))
	if store.CountConfirmed(r7, stay) > 1 {
		fmt.Println("Double booking! Both requests checked before either one saved.")
	}
}

func main() {
	if slices.Contains(os.Args[1:], "--race") {
		runRace()
		return
	}
	runDemo()
}
