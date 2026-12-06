package domain

import "testing"

func TestCanExportLeads_AdminOnly(t *testing.T) {
	cases := map[string]bool{
		string(RoleSuperAdmin): true,
		string(RoleAdmin):      true,
		string(RoleUser):       false,
		"":                     false,
	}
	for role, want := range cases {
		if got := CanExportLeads(role); got != want {
			t.Errorf("CanExportLeads(%q) = %v, want %v", role, got, want)
		}
	}
}

// Who may link a Zalo and who may receive alerts is one rule, so the route and the recipient
// query cannot drift apart.
func TestCanReceiveAlerts_AdminAndSuperAdminOnly(t *testing.T) {
	cases := map[string]bool{
		string(RoleSuperAdmin): true,
		string(RoleAdmin):      true,
		string(RoleUser):       false,
		string(RoleMember):     false,
		"":                     false,
	}
	for role, want := range cases {
		if got := CanReceiveAlerts(role); got != want {
			t.Errorf("CanReceiveAlerts(%q) = %v, want %v", role, got, want)
		}
	}
}
