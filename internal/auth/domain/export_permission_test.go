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

// System alerts are for admins; customer data in lead notices is for staff (elc-go#108).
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

func TestCanReceiveLeadNotices_StaffOnly(t *testing.T) {
	cases := map[string]bool{
		string(RoleSuperAdmin): true,
		string(RoleAdmin):      true,
		string(RoleUser):       true,
		string(RoleMember):     false,
		"":                     false,
	}
	for role, want := range cases {
		if got := CanReceiveLeadNotices(role); got != want {
			t.Errorf("CanReceiveLeadNotices(%q) = %v, want %v", role, got, want)
		}
	}
}
