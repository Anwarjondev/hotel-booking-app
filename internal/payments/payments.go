package payments

// PaymentRequest is the public contract for charging a stay.
// Payments does not depend on Reservations.
type PaymentRequest struct {
	ReservationID string
	GuestName     string
	AmountCents   int64
}

// PaymentGateway abstracts payment authorization/capture.
type PaymentGateway interface {
	Charge(req PaymentRequest) error
}

// SimulatedPaymentGateway succeeds immediately for local demos/tests.
type SimulatedPaymentGateway struct{}

// Charge records a simulated payment.
func (SimulatedPaymentGateway) Charge(_ PaymentRequest) error {
	return nil
}
