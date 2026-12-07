package domain

import "testing"

// Routing 1.8 (elc-temp#71): the page types the web app resolves by path.
func TestLiveEntityKind(t *testing.T) {
	want := map[string]string{
		"products":         "product",
		"categories":       "category",
		"group_categories": "group",
		"brands":           "brand",
		"hp_pages":         "hp_page",
		"projects":         "project",
		"project_type":     "project_type",
	}
	for table, kind := range want {
		got, ok := LiveEntityKind(table)
		if !ok || got != kind {
			t.Errorf("LiveEntityKind(%q) = %q, %v; want %q", table, got, ok, kind)
		}
	}
	for _, table := range []string{"news", "pages", "services", "branches", ""} {
		if _, ok := LiveEntityKind(table); ok {
			t.Errorf("LiveEntityKind(%q) should not resolve", table)
		}
	}
}
