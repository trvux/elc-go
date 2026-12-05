package infrastructure

import (
	"slices"
	"testing"
)

// Shoppers give cooling capacity in BTU; product names carry horsepower.
func TestSearchWordsReadsBTUAsHorsepower(t *testing.T) {
	for query, want := range map[string]string{
		"9000btu": "1hp", "9200 BTU": "1hp",
		"12000 btu": "1.5hp", "12.000 btu": "1.5hp", "12,000BTU": "1.5hp", "11900btu/h": "1.5hp",
		"18000btu": "2hp", "21000btu": "2.5hp",
		"12000 BTU / h": "1.5hp", "12000btu/hr": "1.5hp", "12 000 btu": "1.5hp",
		// A range means every size it spans.
		"9000-12000 btu": "1hp|1.5hp", "9000 btu đến 18000 btu": "1hp|1.5hp|2hp",
		"12 000 - 9 000btu": "1hp|1.5hp", "18000 – 24000 btu": "2hp|2.5hp|3hp",
		"9000-9200btu": "1hp",
		"24000btu":     "2.5hp|3hp",
		"28000btu":     "3hp", "30000btu": "3.5hp", "36000btu": "4hp",
		"42000btu": "4.5hp|5hp", "48000btu": "5hp|5.5hp",
		// Outside household sizes, or no unit: left as typed.
		"5000btu": "5000btu", "100000 btu": "100000btu", "12000": "12000",
	} {
		if got := searchWords(query); !slices.Equal(got, []string{want}) {
			t.Errorf("%q: got %q, want %q", query, got, want)
		}
	}
}

// "rưỡi" after a size that already has a half must not make "1.5.5hp".
func TestSearchWordsKeepsAnExistingHalf(t *testing.T) {
	if got := searchWords("1.5hp rưỡi"); !slices.Equal(got, []string{"1.5hp", "rưỡi"}) {
		t.Errorf("got %q", got)
	}
}
