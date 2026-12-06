package api

import (
	"bytes"
	"encoding/json"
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
	return NewServer(svc, catalog, emails, cache)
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
