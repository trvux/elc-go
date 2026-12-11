package domain

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// deploy/alert-watchdog.sh runs on the host outside Go (a dead Go cannot report itself), so it
// cannot call CanReceiveAlerts. It spells the roles out in two places; this keeps them equal to
// what Go decides (#81).
func TestWatchdogRolesMatchCanReceiveAlerts(t *testing.T) {
	raw, err := os.ReadFile("../../../deploy/alert-watchdog.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)

	var want []string
	for r := range roleRank {
		if CanReceiveAlerts(string(r)) {
			want = append(want, string(r))
		}
	}
	sort.Strings(want)

	sqlList := regexp.MustCompile(`u\.role IN \(([^)]*)\)`).FindStringSubmatch(script)
	if sqlList == nil {
		t.Fatal("alert-watchdog.sh: no `u.role IN (...)` found; update this test if the query moved")
	}
	caseList := regexp.MustCompile(`case \$role in ([a-z_ |]+)\)`).FindStringSubmatch(script)
	if caseList == nil {
		t.Fatal("alert-watchdog.sh: no `case $role in ...)` found; update this test if admin_emails moved")
	}
	got := map[string][]string{
		"SQL u.role IN (...) in db_chat_ids": split(sqlList[1], ","),
		"case $role in ... in admin_emails":  split(caseList[1], "|"),
	}
	for place, roles := range got {
		sort.Strings(roles)
		if strings.Join(roles, ",") != strings.Join(want, ",") {
			t.Errorf("%s lists %v, but CanReceiveAlerts accepts %v", place, roles, want)
		}
	}
}

func split(s, sep string) []string {
	var out []string
	for _, p := range strings.Split(s, sep) {
		if p = strings.Trim(strings.TrimSpace(p), "'\""); p != "" {
			out = append(out, p)
		}
	}
	return out
}
