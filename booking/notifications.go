package booking

// NotificationSender abstracts sending booking confirmations.
type NotificationSender interface {
	SendConfirmation(reservation *Reservation) error
}

// EmailNotificationSender is a simulated email sender for demos and tests.
type EmailNotificationSender struct {
	Sent int
}

// SendConfirmation records that a confirmation email was sent.
func (e *EmailNotificationSender) SendConfirmation(_ *Reservation) error {
	e.Sent++
	return nil
}
