package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"hotelbooking/internal/notifications"
	"hotelbooking/internal/reservations"
	"hotelbooking/internal/rooms"
)

// Stats tracks API observability counters.
type Stats struct {
	AvailabilityQueries atomic.Int64
	CacheHits           atomic.Int64
	CacheMisses         atomic.Int64
	BookingsAccepted    atomic.Int64
	BookingsRejected    atomic.Int64
}

// Server exposes the HTTP API for the hotel booking app.
type Server struct {
	Service        *reservations.BookingService
	ReplicaService *reservations.BookingService
	Catalog        *rooms.Catalog
	Emails         *notifications.EmailNotificationSender
	Queue          *notifications.QueuedConfirmationSender
	Cache          AvailabilityCache
	Idempotency    reservations.IdempotencyStore
	ReadYourWrites *ReadYourWrites
	Stats          Stats
}

// NewServer constructs an HTTP Server.
func NewServer(service *reservations.BookingService, catalog *rooms.Catalog, emails *notifications.EmailNotificationSender, cache AvailabilityCache) *Server {
	return &Server{
		Service:        service,
		Catalog:        catalog,
		Emails:         emails,
		Cache:          cache,
		ReadYourWrites: NewReadYourWrites(5 * time.Second),
	}
}

// Handler returns the configured http.Handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rooms/availability", s.handleAvailability)
	mux.HandleFunc("POST /reservations", s.handleCreateReservation)
	mux.HandleFunc("GET /reservations/{id}", s.handleGetReservation)
	mux.HandleFunc("DELETE /reservations/{id}", s.handleCancelReservation)
	mux.HandleFunc("GET /stats", s.handleStats)
	mux.HandleFunc("GET /openapi.yaml", s.handleOpenAPI)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeProblem(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  title,
		"status": status,
		"detail": detail,
	})
}

func parseDate(raw string) (time.Time, error) {
	return time.Parse("2006-01-02", raw)
}

func (s *Server) handleAvailability(w http.ResponseWriter, r *http.Request) {
	checkInStr := r.URL.Query().Get("checkIn")
	checkOutStr := r.URL.Query().Get("checkOut")
	checkIn, err1 := parseDate(checkInStr)
	checkOut, err2 := parseDate(checkOutStr)
	if err1 != nil || err2 != nil {
		writeProblem(w, http.StatusBadRequest, "Invalid dates", "checkIn and checkOut must be YYYY-MM-DD.")
		return
	}
	stay := reservations.DateRange{CheckIn: checkIn, CheckOut: checkOut}
	if !stay.IsValid() {
		writeProblem(w, http.StatusBadRequest, "Invalid dates", "checkOut must be after checkIn.")
		return
	}

	var free []rooms.Room
	if s.Cache != nil {
		if cached, ok := s.Cache.Get(r.Context(), checkInStr, checkOutStr); ok {
			s.Stats.CacheHits.Add(1)
			free = cached
		}
	}
	if free == nil {
		s.Stats.CacheMisses.Add(1)
		s.Stats.AvailabilityQueries.Add(1)
		reader, source := s.PickReader(r)
		w.Header().Set("Hotel-Read-From", string(source))
		free = reader.FindFreeRooms(stay)
		if free == nil {
			free = []rooms.Room{}
		}
		if s.Cache != nil {
			s.Cache.Set(r.Context(), checkInStr, checkOutStr, free)
		}
	}

	items := make([]map[string]string, 0, len(free))
	for _, rm := range free {
		items = append(items, map[string]string{
			"number": rm.Number,
			"type":   rm.Type,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"checkIn":  checkInStr,
		"checkOut": checkOutStr,
		"rooms":    items,
	})
}

type createReservationRequest struct {
	Room       string `json:"room"`
	CheckIn    string `json:"checkIn"`
	CheckOut   string `json:"checkOut"`
	GuestName  string `json:"guestName"`
	GuestEmail string `json:"guestEmail"`
}

func (s *Server) handleCreateReservation(w http.ResponseWriter, r *http.Request) {
	var req createReservationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "Invalid request body", err.Error())
		return
	}
	checkIn, err1 := parseDate(req.CheckIn)
	checkOut, err2 := parseDate(req.CheckOut)
	if err1 != nil || err2 != nil {
		writeProblem(w, http.StatusBadRequest, "Invalid dates", "checkIn and checkOut must be YYYY-MM-DD.")
		return
	}
	rm, ok := s.Catalog.Find(req.Room)
	if !ok {
		writeProblem(w, http.StatusNotFound, "Room not found", "Unknown room "+req.Room)
		return
	}

	stay := reservations.DateRange{CheckIn: checkIn, CheckOut: checkOut}
	guest := reservations.Guest{Name: req.GuestName, Email: req.GuestEmail}

	idemKey := r.Header.Get("Idempotency-Key")
	if idemKey != "" && s.Idempotency != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s", req.Room, req.CheckIn, req.CheckOut, req.GuestName, req.GuestEmail)))
		reqHash := hex.EncodeToString(sum[:])
		claim, err := s.Idempotency.Claim(r.Context(), idemKey, reqHash)
		if errors.Is(err, reservations.ErrIdempotencyKeyReused) {
			writeProblem(w, http.StatusUnprocessableEntity, "IdempotencyKeyReused", "Idempotency-Key was already used for a different booking request.")
			return
		}
		if err != nil {
			writeProblem(w, http.StatusInternalServerError, "Idempotency error", err.Error())
			return
		}
		if !claim.Owned && claim.StatusCode != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(claim.StatusCode)
			_, _ = w.Write(claim.Body)
			return
		}
	}

	res := s.Service.Reserve(guest, rm, stay)
	switch res.Outcome {
	case reservations.OutcomeInvalidDates:
		if idemKey != "" && s.Idempotency != nil {
			_ = s.Idempotency.Release(r.Context(), idemKey)
		}
		writeProblem(w, http.StatusBadRequest, "Invalid dates", "checkOut must be after checkIn.")
	case reservations.OutcomeUnavailable:
		if idemKey != "" && s.Idempotency != nil {
			_ = s.Idempotency.Release(r.Context(), idemKey)
		}
		s.Stats.BookingsRejected.Add(1)
		writeProblem(w, http.StatusConflict, "Room unavailable", "Room is already booked for overlapping nights.")
	case reservations.OutcomeAccepted:
		s.Stats.BookingsAccepted.Add(1)
		if s.Cache != nil {
			s.Cache.BumpVersion(r.Context())
		}
		payload := map[string]any{
			"id":       res.ReservationID,
			"room":     rm.Number,
			"checkIn":  req.CheckIn,
			"checkOut": req.CheckOut,
			"status":   "Confirmed",
		}
		bodyBytes, _ := json.Marshal(payload)
		if idemKey != "" && s.Idempotency != nil {
			_ = s.Idempotency.Complete(r.Context(), idemKey, http.StatusCreated, bodyBytes)
		}
		s.ReadYourWrites.SetCookie(w)
		w.Header().Set("Location", "/reservations/"+res.ReservationID)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(bodyBytes)
	}
}

func (s *Server) handleGetReservation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	reader, source := s.PickReader(r)
	w.Header().Set("Hotel-Read-From", string(source))
	res := reader.FindReservation(id)
	if res == nil {
		writeProblem(w, http.StatusNotFound, "Reservation not found", "No reservation "+id)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":         res.ID,
		"room":       res.Room.Number,
		"guestName":  res.Guest.Name,
		"guestEmail": res.Guest.Email,
		"checkIn":    res.Stay.CheckIn.Format("2006-01-02"),
		"checkOut":   res.Stay.CheckOut.Format("2006-01-02"),
		"status":     string(res.Status),
	})
}

func (s *Server) handleCancelReservation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.Service.Cancel(id) {
		writeProblem(w, http.StatusNotFound, "Reservation not found", "No active reservation "+id)
		return
	}
	if s.Cache != nil {
		s.Cache.BumpVersion(r.Context())
	}
	s.ReadYourWrites.SetCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStats(w http.ResponseWriter, _ *http.Request) {
	var emailsSent int64
	if s.Emails != nil {
		emailsSent = s.Emails.Sent()
	}
	resp := map[string]any{
		"availability_queries": s.Stats.AvailabilityQueries.Load(),
		"cache_hits":           s.Stats.CacheHits.Load(),
		"cache_misses":         s.Stats.CacheMisses.Load(),
		"bookings_accepted":    s.Stats.BookingsAccepted.Load(),
		"bookings_rejected":    s.Stats.BookingsRejected.Load(),
		"emails_sent":          emailsSent,
	}
	if s.Queue != nil {
		qs := s.Queue.Stats()
		resp["notifications_accepted"] = qs.Accepted
		resp["notifications_completed"] = qs.Completed
		resp["notifications_rejected"] = qs.Rejected
		resp["notifications_queued"] = qs.Queued
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	data, err := os.ReadFile("docs/openapi.yaml")
	if err != nil {
		writeProblem(w, http.StatusNotFound, "OpenAPI spec not found", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
