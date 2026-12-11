package domain

import "time"

// Rejection is one row of a product's rejection history (#96): every time an
// admin sends a product (or, from #95, a pending revision) back, one row is
// appended and never removed — approving later keeps the history, unlike
// products.rejection_reason which only ever held the latest note.
//
// RevisionID is nil when the original proposed product was rejected.
// RejectedBy is nil only for rows backfilled from rejection_reason, where the
// rejecting admin was never recorded.
type Rejection struct {
	ID         string
	ProductID  string
	RevisionID *string
	Reason     string
	RejectedBy *string
	RejectedAt time.Time
}

func NewRejection(productID string, revisionID *string, reason string, rejectedBy *string) Rejection {
	return Rejection{
		ProductID:  productID,
		RevisionID: revisionID,
		Reason:     reason,
		RejectedBy: rejectedBy,
		RejectedAt: time.Now(),
	}
}
