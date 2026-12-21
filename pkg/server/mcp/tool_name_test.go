package mcp

import "testing"

func TestSanitizeToolName(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"/adminapi.v1.admin.Admin/Search", "adminapi_v1_admin_Admin_Search"},
		{"api.v1.docs.example.User_Create", "api_v1_docs_example_User_Create"},
		{"Already_Valid-Name", "Already_Valid-Name"},
		{"", "tool"},
		{"///", "tool"},
	}
	for _, tt := range tests {
		got := SanitizeToolName(tt.in)
		if got != tt.want {
			t.Fatalf("SanitizeToolName(%q)=%q want %q", tt.in, got, tt.want)
		}
	}
}
