package domain

import (
	"encoding/json"
	"testing"
)

func TestNeedsReview(t *testing.T) {
	cases := []struct {
		status     ProductStatus
		canPublish bool
		want       bool
	}{
		{ProductStatusPublished, false, true},
		{ProductStatusArchived, false, true}, // unarchive skips review (owner 08/12)
		{ProductStatusDraft, false, false},
		{ProductStatusProposed, false, false},
		{ProductStatusPublished, true, false},
		{ProductStatusArchived, true, false},
	}
	for _, c := range cases {
		if got := NeedsReview(c.status, c.canPublish); got != c.want {
			t.Errorf("NeedsReview(%s, publish=%v) = %v, want %v", c.status, c.canPublish, got, c.want)
		}
	}
}

func TestRevisionDecide(t *testing.T) {
	by := "u-staff"
	r := NewRevision("p1", json.RawMessage(`{"name":"Mới"}`), &by)
	if r.Status != RevisionPending || r.ProductID != "p1" || r.CreatedBy == nil {
		t.Fatalf("new revision: %+v", r)
	}
	if err := r.EnsureDecidable(); err != nil {
		t.Errorf("pending revision must be decidable: %v", err)
	}
	for _, s := range []RevisionStatus{RevisionRejected, RevisionApplied} {
		r.Status = s
		if err := r.EnsureDecidable(); err == nil {
			t.Errorf("%s revision must not be decidable", s)
		}
	}
}
