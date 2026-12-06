package api

import (
	"net/http"
	"strconv"
	"time"

	"hotelbooking/internal/reservations"
)

// ReadFrom identifies which database served a read request.
type ReadFrom string

const (
	ReadFromPrimary ReadFrom = "primary"
	ReadFromReplica ReadFrom = "replica"
)

const wroteAtCookieName = "hotel-wrote-at"

// ReadYourWrites routes a client's reads to the primary for a short window after a write.
type ReadYourWrites struct {
	Window time.Duration
	Now    func() time.Time
}

// NewReadYourWrites creates a ReadYourWrites policy with the given window.
func NewReadYourWrites(window time.Duration) *ReadYourWrites {
	if window <= 0 {
		window = 5 * time.Second
	}
	return &ReadYourWrites{
		Window: window,
		Now:    time.Now,
	}
}

// SetCookie records the write timestamp in the response cookie.
func (ryw *ReadYourWrites) SetCookie(w http.ResponseWriter) {
	if ryw == nil {
		return
	}
	now := ryw.Now()
	maxAge := int(ryw.Window.Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     wroteAtCookieName,
		Value:    strconv.FormatInt(now.UnixMilli(), 10),
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// ShouldReadPrimary reports whether the request's cookie is within the read-your-writes window.
func (ryw *ReadYourWrites) ShouldReadPrimary(r *http.Request) bool {
	if ryw == nil {
		return false
	}
	c, err := r.Cookie(wroteAtCookieName)
	if err != nil {
		return false
	}
	ms, err := strconv.ParseInt(c.Value, 10, 64)
	if err != nil {
		return false
	}
	wroteAt := time.UnixMilli(ms)
	return ryw.Now().Sub(wroteAt) < ryw.Window
}

// PickReader returns the BookingService to read from and whether it is primary or replica.
func (s *Server) PickReader(r *http.Request) (*reservations.BookingService, ReadFrom) {
	if s.ReplicaService == nil || s.ReadYourWrites.ShouldReadPrimary(r) {
		return s.Service, ReadFromPrimary
	}
	return s.ReplicaService, ReadFromReplica
}
