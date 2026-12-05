package domain

import (
	"fmt"
	"reflect"
	"testing"
)

func TestFlattenRedirects(t *testing.T) {
	redirect := func(from, to string) RouteRow { return RouteRow{Path: from, Status: StatusRedirect, Target: to} }
	row := func(path string, s URLStatus) RouteRow { return RouteRow{Path: path, Status: s} }
	var long []RouteRow
	for i := range 11 {
		long = append(long, redirect(fmt.Sprintf("/h%02d", i), fmt.Sprintf("/h%02d", i+1)))
	}
	var longWant []RouteRedirect
	for i := 1; i < 11; i++ {
		longWant = append(longWant, RouteRedirect{fmt.Sprintf("/h%02d", i), "/h11"})
	}

	cases := []struct {
		name string
		in   []RouteRow
		want []RouteRedirect
	}{
		{"chain", []RouteRow{redirect("/b", "/c"), redirect("/a", "/b"), row("/c", StatusLive)},
			[]RouteRedirect{{"/a", "/c"}, {"/b", "/c"}}},
		{"loop", []RouteRow{redirect("/a", "/b"), redirect("/b", "/a")}, []RouteRedirect{}},
		{"gone target", []RouteRow{redirect("/a", "/d"), row("/d", StatusGone)}, []RouteRedirect{}},
		{"draft target", []RouteRow{redirect("/a", "/d"), row("/d", StatusDraft)}, []RouteRedirect{}},
		{"undecided target", []RouteRow{redirect("/a", "/d"), row("/d", StatusUndecided)}, []RouteRedirect{}},
		{"unknown target", []RouteRow{redirect("/a", "/thong-tin")}, []RouteRedirect{{"/a", "/thong-tin"}}},
		{"external", []RouteRow{redirect("/a", "https://x.vn/p/?q=1")}, []RouteRedirect{{"/a", "https://x.vn/p/?q=1"}}},
		{"trailing slash", []RouteRow{redirect("/a/", "/c/"), row("/c", StatusLive)}, []RouteRedirect{{"/a", "/c"}}},
		{"live source", []RouteRow{row("/a", StatusLive)}, []RouteRedirect{}},
		{"target to root", []RouteRow{redirect("/a", "/")}, []RouteRedirect{{"/a", "/"}}},
		{"vietnamese source", []RouteRow{redirect("/máy-lạnh", "/c"), redirect("/m%C3%A1y", "/c")},
			[]RouteRedirect{{"/m%C3%A1y", "/c"}, {"/máy-lạnh", "/c"}}},
		{"too long", long, longWant},
		{"md of dead page", []RouteRow{redirect("/a", "/d.md"), row("/d", StatusGone)}, []RouteRedirect{}},
		{"md of live page", []RouteRow{redirect("/a", "/c.md"), row("/c", StatusLive)}, []RouteRedirect{{"/a", "/c.md"}}},
		{"index.md follows the root", []RouteRow{redirect("/a", "/index.md"), row("/", StatusDraft)}, []RouteRedirect{}},
		{"live wins over its slash twin", []RouteRow{row("/a", StatusLive), redirect("/a/", "/b")}, []RouteRedirect{}},
		{"live wins in either order", []RouteRow{redirect("/a/", "/b"), row("/a", StatusLive)}, []RouteRedirect{}},
		{"empty", nil, []RouteRedirect{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FlattenRedirects(c.in); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestBuildRouteTable(t *testing.T) {
	row := func(path string, s URLStatus) RouteRow { return RouteRow{Path: path, Status: s} }
	redirect := func(from, to string) RouteRow { return RouteRow{Path: from, Status: StatusRedirect, Target: to} }
	kept := func(path string, s URLStatus) RouteRow { return RouteRow{Path: path, Status: s, KeepGone: true} }
	table := func(redirects []RouteRedirect, live, gone []string) RouteTable {
		return RouteTable{Redirects: append([]RouteRedirect{}, redirects...), Live: append([]string{}, live...), Gone: append([]string{}, gone...)}
	}
	cases := []struct {
		name string
		in   []RouteRow
		want RouteTable
	}{
		{"empty lists are not nil", nil, table(nil, nil, nil)},
		{"each status in its list", []RouteRow{row("/l", StatusLive), redirect("/r", "/l"), row("/g", StatusGone),
			kept("/k", StatusDraft), row("/d", StatusDraft), row("/u", StatusUndecided)},
			table([]RouteRedirect{{"/r", "/l"}}, []string{"/l"}, []string{"/g", "/k"})},
		{"sorted, slash dropped, no twins", []RouteRow{row("/b/", StatusLive), row("/a", StatusLive), row("/a/", StatusLive),
			row("/g/", StatusGone), row("/g", StatusGone)}, table(nil, []string{"/a", "/b"}, []string{"/g"})},
		{"live beats redirect and gone", []RouteRow{redirect("/a/", "/b"), row("/a", StatusLive), row("/c/", StatusGone), row("/c", StatusLive)},
			table(nil, []string{"/a", "/c"}, nil)},
		{"redirect beats gone", []RouteRow{row("/a", StatusGone), redirect("/a/", "/x")},
			table([]RouteRedirect{{"/a", "/x"}}, nil, nil)},
		{"dropped redirect is nowhere", []RouteRow{redirect("/a", "/a2"), redirect("/a2", "/a"), redirect("/b", "/dead"), row("/dead", StatusGone)},
			table(nil, nil, []string{"/dead"})},
		{"dropped redirect leaves its gone twin", []RouteRow{row("/a", StatusGone), redirect("/a/", "/dead"), row("/dead", StatusGone)},
			table(nil, nil, []string{"/a", "/dead"})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := BuildRouteTable(c.in); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
