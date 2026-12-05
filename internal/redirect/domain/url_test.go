package domain

import "testing"

func TestDecide(t *testing.T) {
	cases := []struct {
		name     string
		from     URLStatus
		keepGone bool
		decision Decision
		want     URLStatus
		wantKeep bool
		ok       bool
	}{
		{"gone from undecided", StatusUndecided, false, DecisionGone, StatusGone, true, true},
		{"gone from draft", StatusDraft, false, DecisionGone, StatusGone, true, true},
		{"gone refused on live", StatusLive, false, DecisionGone, "", false, false},
		{"gone refused on redirect", StatusRedirect, false, DecisionGone, "", false, false},
		{"gone refused twice", StatusGone, true, DecisionGone, "", false, false},
		{"undo gone", StatusGone, true, DecisionUndo, StatusUndecided, false, true},
		{"undo remembered decision on a draft", StatusDraft, true, DecisionUndo, StatusUndecided, false, true},
		{"undo refused without a decision", StatusUndecided, false, DecisionUndo, "", false, false},
		{"unknown decision", StatusUndecided, false, Decision("x"), "", false, false},
	}
	for _, c := range cases {
		got, keep, err := Decide(c.from, c.keepGone, c.decision)
		if (err == nil) != c.ok || got != c.want || keep != c.wantKeep {
			t.Errorf("%s: got %q keep=%v err=%v", c.name, got, keep, err)
		}
	}
}
