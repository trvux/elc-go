package application

import (
	"context"
	"strings"
	"testing"

	"github.com/u-huey/elc-go/internal/event/domain"
)

func logSearch(t *testing.T, term string, results int) []*domain.Event {
	t.Helper()
	repo := newFakeEventRepository()
	err := LogEvent(context.Background(), repo, domain.CreateEventInput{
		Name: domain.EventSearch, SearchTerm: &term, ResultCount: &results,
	})
	if err != nil {
		t.Fatalf("%q: %v", term, err)
	}
	stored := []*domain.Event{}
	for _, e := range repo.events {
		stored = append(stored, e)
	}
	return stored
}

// One spelling per term, so the counts add up.
func TestLogEvent_SearchStoresTheNormalizedTerm(t *testing.T) {
	for term, want := range map[string]string{
		"  Daikin   1.5HP ":                 "daikin 1.5hp",
		"9000-12000 btu":                    "9000-12000 btu",
		"12 000 btu":                        "12 000 btu",
		"18000btu 24000btu":                 "18000btu 24000btu",
		"9.000btu 12.000btu 18.000btu":      "9.000btu 12.000btu 18.000btu",
		"daikin 12000btu inverter 2025 r32": "daikin 12000btu inverter 2025 r32",
		"máy lạnh 12000btu 1.5hp 220v":      "máy lạnh 12000btu 1.5hp 220v",
		"84 000 - 96 000 btu":               "84 000 - 96 000 btu",
		"120 000 - 150 000 btu":             "120 000 - 150 000 btu",
		"1.0 9000 12000 btu":                "1.0 9000 12000 btu",
		"fbfc125dvm9 rzfc125":               "fbfc125dvm9 rzfc125",
		"1.0 - 1.5 - 2.0 - 2.5 hp":          "1.0 - 1.5 - 2.0 - 2.5 hp",
		// Capacities must not look like phone numbers.
		"12.000 - 24.000 btu":      "12.000 - 24.000 btu",
		"48 000 - 60 000 btu":      "48 000 - 60 000 btu",
		"ftkb35zvmv 9000 12000":    "ftkb35zvmv 9000 12000",
		"daikin 1.0 1.5 2.0 2.5hp": "daikin 1.0 1.5 2.0 2.5hp",
	} {
		stored := logSearch(t, term, 3)
		if len(stored) != 1 || *stored[0].EntityID() != want {
			t.Errorf("%q: stored %v", term, stored)
		}
	}
}

// Shoppers may type who they are into the box; none of that is kept.
func TestLogEvent_SearchDropsPersonalOrUselessTerms(t *testing.T) {
	for _, term := range []string{
		"0901234567", "090 123 4567", "090.123.4567", "+84 90 123 4567", "gọi em 0901-234-567",
		"a@b.com", "12345678",
		"090 1200 567", "091 5000 600", "0903 5000 123", "0909 100 000", "090 9000 900", "0912 3000 00", "090 12 000 00",
		"+84 909 100 000", "84 91 5000 600",
		"090 - - 1234567", "0901 . - . 234567", "0901 và 234567", "090x123x4567", "９０１２３４５６７８",
		"9 012 345 678", "901.234.567", "0901 234 500",
		"5 090 123 4567", "12.090 123 4567", "quận 7 090 123 4567",
		"(090) 123 4567", "(090)1234567", "+84 (0)901 234 567", "0901 - 234 - 567", "090,123,4567",
		"090/123/4567", "090_123_4567", "090–123–4567", "84 901 234 567", "sdt0901 234 567",
		"zalo0901.234.567", "sđt0901234 567", "   ", strings.Repeat("a", 201), "a\x00",
	} {
		if stored := logSearch(t, term, 0); len(stored) != 0 {
			t.Errorf("%q was stored", term)
		}
	}
}

func TestLogEvent_SearchNeedsTermAndCount(t *testing.T) {
	term, negative, huge := "daikin", -1, 3_000_000_000
	for _, in := range []domain.CreateEventInput{
		{Name: domain.EventSearch},
		{Name: domain.EventSearch, SearchTerm: &term},
		{Name: domain.EventSearch, SearchTerm: &term, ResultCount: &negative},
		// Past int4 it would break the report query for everyone.
		{Name: domain.EventSearch, SearchTerm: &term, ResultCount: &huge},
	} {
		if err := LogEvent(context.Background(), newFakeEventRepository(), in); err == nil {
			t.Errorf("%+v: want a validation error", in)
		}
	}
}
