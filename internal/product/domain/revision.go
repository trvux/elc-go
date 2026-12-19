package domain

import (
	"encoding/json"
	"time"

	"github.com/u-huey/elc-go/internal/platform/apperr"
)

// Revision is an employee's edit of a product customers can already reach
// (#95). The live product stays as it was until an admin approves; approving
// replays Payload through the normal update path (same validation, same slug
// redirect trigger), rejecting keeps the live product and hands the revision
// back to the employee.
//
// Payload is the PUT /products/{id} body exactly as sent, so the admin UI can
// show and re-edit it in the same shape and absent fields stay "leave as is".
//
// A product has at most one open revision (pending or rejected); a new edit
// overwrites it and makes it pending again. Applied revisions are kept as a
// record, as are discarded ones.
type Revision struct {
	ID        string
	ProductID string
	Payload   json.RawMessage
	Status    RevisionStatus
	// Version goes up each time the open revision is overwritten. Approve
	// and reject must name the version the admin reviewed, so an edit saved
	// after they opened it is never applied or rejected unseen.
	Version   int
	CreatedBy *string
	CreatedAt time.Time
	DecidedBy *string
	DecidedAt *time.Time
}

type RevisionStatus string

const (
	RevisionPending  RevisionStatus = "pending"
	RevisionRejected RevisionStatus = "rejected"
	RevisionApplied  RevisionStatus = "applied"
	// RevisionDiscarded: the employee dropped the edit. Kept, not deleted,
	// so rejection history rows still point at it.
	RevisionDiscarded RevisionStatus = "discarded"
)

// IsOpen: pending or rejected — the one revision a product may have in
// progress.
func (s RevisionStatus) IsOpen() bool {
	return s == RevisionPending || s == RevisionRejected
}

func NewRevision(productID string, payload json.RawMessage, createdBy *string) *Revision {
	return &Revision{
		ProductID: productID,
		Payload:   payload,
		Status:    RevisionPending,
		Version:   1,
		CreatedBy: createdBy,
		CreatedAt: time.Now(),
	}
}

// NeedsReview reports whether an edit by someone without content:publish
// must wait as a revision: the product is published (customers see it) or
// archived (unarchive re-lists it without review, owner decision 08/12).
// Drafts and proposed products are not public yet, so edits save directly.
func NeedsReview(status ProductStatus, canPublish bool) bool {
	if canPublish {
		return false
	}
	return status == ProductStatusPublished || status == ProductStatusArchived
}

// EnsureDecidable: only a pending revision can be approved or rejected — a
// rejected one is back with the employee until they edit again — and only
// the revision and version the admin actually reviewed. Both are needed: the
// revision that replaces a discarded or applied one starts at version 1 again.
func (r *Revision) EnsureDecidable(id string, version int) error {
	if id != r.ID || version != r.Version {
		return apperr.NewConflictError("revision changed since it was reviewed")
	}
	if r.Status != RevisionPending {
		return apperr.NewValidationError("validation failed", map[string][]string{
			"revision": {"only a pending revision can be approved or rejected"},
		})
	}
	return nil
}
