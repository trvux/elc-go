package domain

import "testing"

func TestNewRejection(t *testing.T) {
	by := "u-admin"
	rev := "rev-1"

	r := NewRejection("p1", &rev, "thiếu bảo hành", &by)
	if r.ProductID != "p1" || r.Reason != "thiếu bảo hành" {
		t.Errorf("unexpected rejection: %+v", r)
	}
	if r.RevisionID == nil || *r.RevisionID != "rev-1" {
		t.Errorf("expected revision id, got %v", r.RevisionID)
	}
	if r.RejectedBy == nil || *r.RejectedBy != "u-admin" {
		t.Errorf("expected rejected_by, got %v", r.RejectedBy)
	}
	if r.RejectedAt.IsZero() {
		t.Error("expected rejected_at set")
	}

	orig := NewRejection("p1", nil, "sai giá", nil)
	if orig.RevisionID != nil {
		t.Error("rejecting the original (proposed) product has no revision id")
	}
}
