package domain

import (
	"context"
	"encoding/json"
	"time"
)

// Notification is one new lead staff still have to be told about (elc-go#55): what the message
// says, and how far the sending got.
type Notification struct {
	InquiryID   string
	Name        string
	Phone       string
	Email       *string
	Message     *string
	LeadType    LeadType
	Interest    string // name of the product, project or service asked about; may be empty
	QualifyData json.RawMessage
	Attachments int
	CreatedAt   time.Time

	Attempts int
	// Delivered are the chats, and the mailboxes as "mail:<address>", that already have it, so a
	// retry does not send it to them again.
	Delivered []string
}

// NotificationStore is the queue of leads not yet announced. Create on InquiryRepository fills
// it for form submissions, in the same statement as the lead itself.
type NotificationStore interface {
	// Due returns what is waiting and whose next attempt is not in the future, oldest first.
	Due(ctx context.Context, now time.Time, limit int) ([]*Notification, error)
	// Retry records a failed attempt and when to try again.
	Retry(ctx context.Context, n *Notification, next time.Time, reason string) error
	// Sent takes it off the queue: someone has it.
	Sent(ctx context.Context, n *Notification, now time.Time) error
	// GiveUp takes it off the queue although nobody got it.
	GiveUp(ctx context.Context, n *Notification, now time.Time, reason string) error
}
