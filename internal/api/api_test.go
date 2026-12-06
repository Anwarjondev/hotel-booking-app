package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hotelbooking/internal/notifications"
	"hotelbooking/internal/reservations"
	"hotelbooking/internal/rooms"
)

func newTestServer() *Server {
	catalog := rooms.NewCatalog([]rooms.Room{
		{Number: "R7", Type: "Standard"},
		{Number: "R8", Type: "Deluxe"},
	})
	store := reservations.NewInMemoryReservationStore()
	emails := &notifications.EmailNotificationSender{}
	svc := reservations.NewBookingService(catalog, store, emails)
	cache := NewInMemoryAvailabilityCache(30 * time.Second)
	srv := NewServer(svc, catalog, emails, cache)
	srv.Idempotency = reservations.NewInMemoryIdempotencyStore()
	return srv
}

func TestSearchAnswers200WithFreeRooms(t *testing.T) {
	srv := newTestServer()
	req := httptest.NewRequest(http.MethodGet, "/rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Rooms []map[string]string `json:"rooms"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Rooms) != 2 {
		t.Fatalf("expected 2 rooms, got %d", len(payload.Rooms))
	}
}

func TestWrongDatesAnswer400WithProblemDetails(t *testing.T) {
	srv := newTestServer()
	req := httptest.NewRequest(http.MethodGet, "/rooms/availability?checkIn=2026-11-15&checkOut=2026-11-15", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("expected application/problem+json, got %s", ct)
	}
}

func TestBookingAnswers201Then409ForASharedNight(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	maya := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya)))
	if rec1.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec1.Code, rec1.Body.String())
	}

	omar := []byte(`{"room":"R7","checkIn":"2026-11-13","checkOut":"2026-11-15","guestName":"Omar","guestEmail":"omar@example.com"}`)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(omar)))
	if rec2.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestCancelAnswers204Then404(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	maya := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya)))
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec1.Body.Bytes(), &created)

	del1 := httptest.NewRecorder()
	h.ServeHTTP(del1, httptest.NewRequest(http.MethodDelete, "/reservations/"+created.ID, nil))
	if del1.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", del1.Code)
	}

	del2 := httptest.NewRecorder()
	h.ServeHTTP(del2, httptest.NewRequest(http.MethodDelete, "/reservations/"+created.ID, nil))
	if del2.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", del2.Code)
	}
}

func TestTheSecondSearchIsAnsweredByTheCache(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14", nil))

	if srv.Stats.AvailabilityQueries.Load() != 1 {
		t.Fatalf("expected 1 DB query, got %d", srv.Stats.AvailabilityQueries.Load())
	}
	if srv.Stats.CacheHits.Load() != 1 {
		t.Fatalf("expected 1 cache hit, got %d", srv.Stats.CacheHits.Load())
	}
}

func TestABookingAndACancelMakeTheNextSearchFresh(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14", nil))

	maya := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)
	recBook := httptest.NewRecorder()
	h.ServeHTTP(recBook, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya)))
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(recBook.Body.Bytes(), &created)

	recAfterBook := httptest.NewRecorder()
	h.ServeHTTP(recAfterBook, httptest.NewRequest(http.MethodGet, "/rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14", nil))
	var afterBook struct {
		Rooms []map[string]string `json:"rooms"`
	}
	_ = json.Unmarshal(recAfterBook.Body.Bytes(), &afterBook)
	if len(afterBook.Rooms) != 1 || afterBook.Rooms[0]["number"] != "R8" {
		t.Fatalf("expected only R8 after booking R7, got %+v", afterBook.Rooms)
	}

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/reservations/"+created.ID, nil))
	recAfterCancel := httptest.NewRecorder()
	h.ServeHTTP(recAfterCancel, httptest.NewRequest(http.MethodGet, "/rooms/availability?checkIn=2026-11-12&checkOut=2026-11-14", nil))
	var afterCancel struct {
		Rooms []map[string]string `json:"rooms"`
	}
	_ = json.Unmarshal(recAfterCancel.Body.Bytes(), &afterCancel)
	if len(afterCancel.Rooms) != 2 {
		t.Fatalf("expected 2 rooms after cancel, got %+v", afterCancel.Rooms)
	}
}

func TestABookingDoesNotWaitForASlowConfirmation(t *testing.T) {
	catalog := rooms.NewCatalog([]rooms.Room{{Number: "R7", Type: "Standard"}})
	store := reservations.NewInMemoryReservationStore()
	emails := &notifications.EmailNotificationSender{Delay: 250 * time.Millisecond}
	queue := notifications.NewQueuedConfirmationSender(emails, 10, 1)
	defer queue.Drain()
	svc := reservations.NewBookingService(catalog, store, queue)
	srv := NewServer(svc, catalog, emails, NewInMemoryAvailabilityCache(30*time.Second))
	srv.Queue = queue

	maya := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)
	start := time.Now()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya)))
	elapsed := time.Since(start)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}
	if elapsed >= 150*time.Millisecond {
		t.Fatalf("booking waited for slow email: %v", elapsed)
	}
}

func TestABurstLargerThanTheBoundIsRefusedAndCounted(t *testing.T) {
	catalog := rooms.NewCatalog([]rooms.Room{{Number: "R7", Type: "Standard"}})
	store := reservations.NewInMemoryReservationStore()
	emails := &notifications.EmailNotificationSender{Delay: 100 * time.Millisecond}
	queue := notifications.NewQueuedConfirmationSender(emails, 10, 1)
	defer queue.Drain()
	svc := reservations.NewBookingService(catalog, store, queue)
	srv := NewServer(svc, catalog, emails, NewInMemoryAvailabilityCache(30*time.Second))
	srv.Queue = queue
	h := srv.Handler()

	for i := 1; i <= 30; i++ {
		dayIn := fmt.Sprintf("2026-12-%02d", i)
		dayOut := fmt.Sprintf("2026-12-%02d", i+1)
		if i == 30 {
			dayIn = "2027-01-01"
			dayOut = "2027-01-02"
		}
		payload := fmt.Sprintf(`{"room":"R7","checkIn":"%s","checkOut":"%s","guestName":"G%d","guestEmail":"g%d@example.com"}`, dayIn, dayOut, i, i)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewBufferString(payload)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("booking %d expected 201, got %d: %s", i, rec.Code, rec.Body.String())
		}
	}

	qs := queue.Stats()
	if qs.Accepted+qs.Rejected != 30 || qs.Rejected == 0 {
		t.Fatalf("expected some rejected out of 30, got %+v", qs)
	}
}

func TestADrainedShutdownFinishesEverythingItAccepted(t *testing.T) {
	catalog := rooms.NewCatalog([]rooms.Room{{Number: "R7", Type: "Standard"}})
	store := reservations.NewInMemoryReservationStore()
	emails := &notifications.EmailNotificationSender{Delay: 20 * time.Millisecond}
	queue := notifications.NewQueuedConfirmationSender(emails, 10, 1)
	svc := reservations.NewBookingService(catalog, store, queue)
	srv := NewServer(svc, catalog, emails, NewInMemoryAvailabilityCache(30*time.Second))
	srv.Queue = queue
	h := srv.Handler()

	for i := 1; i <= 5; i++ {
		payload := fmt.Sprintf(`{"room":"R7","checkIn":"2026-12-%02d","checkOut":"2026-12-%02d","guestName":"G%d","guestEmail":"g%d@example.com"}`, i, i+1, i, i)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewBufferString(payload)))
	}

	qs := queue.Drain()
	if qs.Accepted != 5 || qs.Completed != 5 || qs.Queued != 0 {
		t.Fatalf("expected 5 accepted/completed and 0 queued, got %+v", qs)
	}
}

func TestTheSameKeyTwiceMakesOneBookingAndReturnsTheSameID(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()
	maya := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)

	req1 := httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya))
	req1.Header.Set("Idempotency-Key", "k-7f3a")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)

	req2 := httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya))
	req2.Header.Set("Idempotency-Key", "k-7f3a")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)

	if rec1.Code != http.StatusCreated || rec2.Code != http.StatusCreated {
		t.Fatalf("expected 201 and 201, got %d and %d", rec1.Code, rec2.Code)
	}
	var b1, b2 map[string]any
	_ = json.Unmarshal(rec1.Body.Bytes(), &b1)
	_ = json.Unmarshal(rec2.Body.Bytes(), &b2)
	if b1["id"] != b2["id"] {
		t.Fatalf("expected same id, got %v vs %v", b1["id"], b2["id"])
	}
	if srv.Stats.BookingsAccepted.Load() != 1 {
		t.Fatalf("expected 1 accepted booking, got %d", srv.Stats.BookingsAccepted.Load())
	}
}

func TestTheSameKeyForADifferentRoomIsRefusedWith422(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()
	mayaR7 := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)
	mayaR8 := []byte(`{"room":"R8","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)

	req1 := httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(mayaR7))
	req1.Header.Set("Idempotency-Key", "k-reuse")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec1.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(mayaR8))
	req2.Header.Set("Idempotency-Key", "k-reuse")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestTwoDifferentKeysMakeTwoBookings(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()
	mayaR7 := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)
	noraR7 := []byte(`{"room":"R7","checkIn":"2026-11-14","checkOut":"2026-11-16","guestName":"Nora","guestEmail":"nora@example.com"}`)

	req1 := httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(mayaR7))
	req1.Header.Set("Idempotency-Key", "k-1")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)

	req2 := httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(noraR7))
	req2.Header.Set("Idempotency-Key", "k-2")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)

	if rec1.Code != http.StatusCreated || rec2.Code != http.StatusCreated {
		t.Fatalf("expected both 201, got %d and %d", rec1.Code, rec2.Code)
	}
	if srv.Stats.BookingsAccepted.Load() != 2 {
		t.Fatalf("expected 2 accepted bookings, got %d", srv.Stats.BookingsAccepted.Load())
	}
}

func TestTheRetryHelperStopsAtItsDeadline(t *testing.T) {
	attempts := 0
	start := time.Now()
	err := WithBackoff(context.Background(), 180*time.Millisecond, func() error {
		attempts++
		return errors.New("still failing")
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected error after deadline")
	}
	if attempts < 2 {
		t.Fatalf("expected multiple attempts, got %d", attempts)
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("retry took too long past deadline: %v", elapsed)
	}
}

func newReplicaTestServer() (*Server, *reservations.InMemoryReservationStore, *reservations.InMemoryReservationStore) {
	catalog := rooms.NewCatalog([]rooms.Room{
		{Number: "R7", Type: "Standard"},
		{Number: "R8", Type: "Deluxe"},
	})
	primaryStore := reservations.NewInMemoryReservationStore()
	replicaStore := reservations.NewInMemoryReservationStore()
	emails := &notifications.EmailNotificationSender{}
	primarySvc := reservations.NewBookingService(catalog, primaryStore, emails)
	replicaSvc := reservations.NewBookingService(catalog, replicaStore, emails)
	srv := NewServer(primarySvc, catalog, emails, NewInMemoryAvailabilityCache(30*time.Second))
	srv.ReplicaService = replicaSvc
	srv.Idempotency = reservations.NewInMemoryIdempotencyStore()
	return srv, primaryStore, replicaStore
}

func TestABookingCanBeReadBack(t *testing.T) {
	srv := newTestServer()
	h := srv.Handler()
	maya := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya)))

	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/reservations/"+created.ID, nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", getRec.Code)
	}
}

func TestSomeoneWhoHasNotWrittenReadsTheReplica(t *testing.T) {
	srv, _, replicaStore := newReplicaTestServer()
	_ = replicaStore.Save(reservations.NewReservation("R101", reservations.Guest{Name: "Maya"}, rooms.Room{Number: "R7"}, reservations.DateRange{
		CheckIn:  time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
		CheckOut: time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC),
	}))

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/reservations/R101", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from replica, got %d", rec.Code)
	}
	if from := rec.Header().Get("Hotel-Read-From"); from != "replica" {
		t.Fatalf("expected Hotel-Read-From: replica, got %q", from)
	}
}

func TestAGuestSeesHerOwnBookingWhileTheReplicaIsBehind(t *testing.T) {
	srv, _, _ := newReplicaTestServer()
	h := srv.Handler()
	maya := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)

	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya)))
	if postRec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", postRec.Code)
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(postRec.Body.Bytes(), &created)

	getReq := httptest.NewRequest(http.MethodGet, "/reservations/"+created.ID, nil)
	for _, c := range postRec.Result().Cookies() {
		getReq.AddCookie(c)
	}
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from primary via read-your-writes cookie, got %d", getRec.Code)
	}
	if from := getRec.Header().Get("Hotel-Read-From"); from != "primary" {
		t.Fatalf("expected Hotel-Read-From: primary, got %q", from)
	}
}

func TestHerReadsGoBackToTheReplicaWhenTheWindowEnds(t *testing.T) {
	srv, _, _ := newReplicaTestServer()
	now := time.Now()
	srv.ReadYourWrites = &ReadYourWrites{
		Window: 5 * time.Second,
		Now:    func() time.Time { return now },
	}
	h := srv.Handler()
	maya := []byte(`{"room":"R7","checkIn":"2026-11-12","checkOut":"2026-11-14","guestName":"Maya","guestEmail":"maya@example.com"}`)

	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/reservations", bytes.NewReader(maya)))
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(postRec.Body.Bytes(), &created)

	now = now.Add(6 * time.Second)
	getReq := httptest.NewRequest(http.MethodGet, "/reservations/"+created.ID, nil)
	for _, c := range postRec.Result().Cookies() {
		getReq.AddCookie(c)
	}
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if from := getRec.Header().Get("Hotel-Read-From"); from != "replica" {
		t.Fatalf("expected Hotel-Read-From: replica after window, got %q", from)
	}
	if getRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 from behind replica after window, got %d", getRec.Code)
	}
}
