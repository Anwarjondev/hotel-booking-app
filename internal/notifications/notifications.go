package notifications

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

// EmailNotificationSender is a simulated email sender.
type EmailNotificationSender struct {
	Sent int
}

// SendConfirmation records that a confirmation email was sent.
func (e *EmailNotificationSender) SendConfirmation(_ ConfirmationMessage) error {
	e.Sent++
	return nil
}
