package notifications

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// ErrQueueFull is returned when the confirmation queue is at capacity.
var ErrQueueFull = errors.New("confirmation queue is full")

// ConfirmationMessage is the public contract passed to NotificationSender.
// Notifications does not depend on Reservations.
type ConfirmationMessage struct {
	ReservationID string
	GuestName     string
	GuestEmail    string
	RoomNumber    string
}

// NotificationSender abstracts sending booking confirmations.
type NotificationSender interface {
	SendConfirmation(msg ConfirmationMessage) error
}

// EmailNotificationSender is a simulated email sender with optional delay.
type EmailNotificationSender struct {
	Delay time.Duration
	sent  atomic.Int64
}

// SendConfirmation records that a confirmation email was sent.
func (e *EmailNotificationSender) SendConfirmation(_ ConfirmationMessage) error {
	if e.Delay > 0 {
		time.Sleep(e.Delay)
	}
	e.sent.Add(1)
	return nil
}

// Sent returns the total number of emails sent.
func (e *EmailNotificationSender) Sent() int64 {
	return e.sent.Load()
}

// QueueStats reports bounded queue counters.
type QueueStats struct {
	Accepted  int64 `json:"accepted"`
	Completed int64 `json:"completed"`
	Rejected  int64 `json:"rejected"`
	Queued    int   `json:"queued"`
}

// QueuedConfirmationSender sends confirmations asynchronously from a bounded queue.
type QueuedConfirmationSender struct {
	inner     NotificationSender
	ch        chan ConfirmationMessage
	wg        sync.WaitGroup
	closeOnce sync.Once

	accepted  atomic.Int64
	completed atomic.Int64
	rejected  atomic.Int64
}

// NewQueuedConfirmationSender starts workers reading from a bounded channel.
func NewQueuedConfirmationSender(inner NotificationSender, capacity, workers int) *QueuedConfirmationSender {
	if capacity <= 0 {
		capacity = 10
	}
	if workers <= 0 {
		workers = 1
	}
	q := &QueuedConfirmationSender{
		inner: inner,
		ch:    make(chan ConfirmationMessage, capacity),
	}
	for i := 0; i < workers; i++ {
		q.wg.Add(1)
		go func() {
			defer q.wg.Done()
			for msg := range q.ch {
				_ = q.inner.SendConfirmation(msg)
				q.completed.Add(1)
			}
		}()
	}
	return q
}

// SendConfirmation enqueues without blocking; if full, it refuses and counts.
func (q *QueuedConfirmationSender) SendConfirmation(msg ConfirmationMessage) error {
	select {
	case q.ch <- msg:
		q.accepted.Add(1)
		return nil
	default:
		q.rejected.Add(1)
		return ErrQueueFull
	}
}

// Stats returns a snapshot of queue counters.
func (q *QueuedConfirmationSender) Stats() QueueStats {
	return QueueStats{
		Accepted:  q.accepted.Load(),
		Completed: q.completed.Load(),
		Rejected:  q.rejected.Load(),
		Queued:    len(q.ch),
	}
}

// Drain closes the queue and waits for all accepted confirmations to finish.
func (q *QueuedConfirmationSender) Drain() QueueStats {
	q.closeOnce.Do(func() {
		close(q.ch)
	})
	q.wg.Wait()
	return q.Stats()
}
