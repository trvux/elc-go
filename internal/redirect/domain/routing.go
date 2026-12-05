package domain

import (
	"cmp"
	"slices"
	"strings"
)

// maxRedirectHops is how far a chain is followed before it is dropped, as in live.py.
const maxRedirectHops = 10

// RouteRow is what routing needs from one URL ledger row.
type RouteRow struct {
	Path     string
	Status   URLStatus
	Target   string
	KeepGone bool
}

type RouteRedirect struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// RouteTable is what the web app routes by. A path is in one list at most. No list is nil.
type RouteTable struct {
	Redirects []RouteRedirect `json:"redirects"`
	Live      []string        `json:"live"`
	Gone      []string        `json:"gone"`
}

// BuildRouteTable drops the redirects that cannot be followed first, then gives each
// path to live, redirect or gone, in that order. Gone is `gone` and a draft that still
// carries the 410 decision. Only the trailing slash is folded here: other spellings of
// one path are the web app's lookup key to fold.
func BuildRouteTable(rows []RouteRow) RouteTable {
	t := RouteTable{Redirects: FlattenRedirects(rows), Live: []string{}, Gone: []string{}}
	taken := map[string]bool{}
	for _, r := range t.Redirects {
		taken[r.From] = true
	}
	for _, r := range rows {
		if r.Status == StatusLive {
			t.Live = append(t.Live, trimSlash(r.Path))
		}
	}
	slices.Sort(t.Live)
	t.Live = slices.Compact(t.Live)
	// FlattenRedirects never starts a redirect on a live path.
	for _, path := range t.Live {
		taken[path] = true
	}
	for _, r := range rows {
		if path := trimSlash(r.Path); (r.Status == StatusGone || r.Status == StatusDraft && r.KeepGone) && !taken[path] {
			t.Gone = append(t.Gone, path)
		}
	}
	slices.Sort(t.Gone)
	t.Gone = slices.Compact(t.Gone)
	return t
}

// FlattenRedirects points every redirect at the end of its chain, sorted by source.
// Loops and targets the ledger knows are not live are dropped. A target the ledger
// does not know (a route of the web app, another site) is kept.
func FlattenRedirects(rows []RouteRow) []RouteRedirect {
	status := make(map[string]URLStatus, len(rows))
	next := map[string]string{}
	for _, r := range rows {
		path := trimSlash(r.Path)
		// "/a" and "/a/" are one address: live wins, whatever order the rows come in.
		if status[path] != StatusLive {
			status[path] = r.Status
		}
		if r.Status != StatusRedirect {
			continue
		}
		target := r.Target
		if !isExternal(target) {
			target = trimSlash(target)
		}
		next[path] = target
	}

	out := []RouteRedirect{}
	for from, to := range next {
		if status[from] == StatusLive {
			continue
		}
		end, ok := chainEnd(next, to)
		if !ok {
			continue
		}
		if s, known := status[basePage(end)]; known && s != StatusLive {
			continue
		}
		out = append(out, RouteRedirect{From: from, To: end})
	}
	slices.SortFunc(out, func(a, b RouteRedirect) int { return cmp.Compare(a.From, b.From) })
	return out
}

func chainEnd(next map[string]string, path string) (string, bool) {
	seen := map[string]bool{}
	for range maxRedirectHops {
		if seen[path] {
			break
		}
		seen[path] = true
		to, ok := next[path]
		if !ok {
			return path, true
		}
		path = to
	}
	return "", false
}

// basePage is the page a Markdown twin is made from: "/a.md" is "/a", "/index.md" is "/".
func basePage(path string) string {
	base, ok := strings.CutSuffix(path, ".md")
	if !ok || isExternal(path) {
		return path
	}
	if base == "/index" {
		return "/"
	}
	return base
}

func isExternal(target string) bool { return strings.HasPrefix(target, "http") }

func trimSlash(path string) string {
	if p := strings.TrimRight(path, "/"); p != "" {
		return p
	}
	return "/"
}
