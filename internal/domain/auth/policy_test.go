package auth

import "testing"

func TestAllowPathGitLabScope(t *testing.T) {
	cases := []struct {
		name  string
		roles []string
		path  string
		want  bool
	}{
		{"gitlab role runs projects", []string{RoleGitLab}, "/api/gitlab/projects", true},
		{"gitlab role streams runs", []string{RoleGitLab}, "/api/gitlab/runs/abc/stream", true},
		{"gitlab role keeps its session", []string{RoleGitLab}, "/api/auth/me", true},
		{"gitlab role chats", []string{RoleGitLab}, "/api/chat/messages", true},
		{"gitlab role stays out of settings", []string{RoleGitLab}, "/api/gitlab/settings", false},
		{"gitlab role stays out of the settings test", []string{RoleGitLab}, "/api/gitlab/settings/test", false},
		{"gitlab role stays out of users", []string{RoleGitLab}, "/api/users", false},
		{"gitlab role stays out of load jobs", []string{RoleGitLab}, "/api/load-jobs", false},
		{"operator no longer reaches gitlab", []string{RoleOperator}, "/api/gitlab/projects", false},
		{"operator keeps load jobs", []string{RoleOperator}, "/api/load-jobs", true},
		{"admin reaches gitlab settings", []string{RoleAdmin}, "/api/gitlab/settings", true},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if got := AllowPath(item.roles, item.path); got != item.want {
				t.Fatalf("AllowPath(%v, %q) = %v, want %v", item.roles, item.path, got, item.want)
			}
		})
	}
}

func TestNormalizeRolesKeepsGitLab(t *testing.T) {
	roles := NormalizeRoles([]string{" GitLab ", "gitlab", "nonsense"})
	if len(roles) != 1 || roles[0] != RoleGitLab {
		t.Fatalf("NormalizeRoles = %v, want [%s]", roles, RoleGitLab)
	}
}

func TestAllowPathCorrelation(t *testing.T) {
	cases := []struct {
		roles []string
		want  bool
	}{
		{[]string{RoleAdmin}, true},
		{[]string{RoleOperator}, true},
		{[]string{RolePostman}, false},
		{[]string{RoleScript}, false},
		{[]string{RoleSSH}, false},
		{[]string{RoleGitLab}, false},
	}
	for _, item := range cases {
		for _, path := range []string{"/api/correlation/scenarios", "/api/correlation/runs/corr-1/verdict"} {
			if got := AllowPath(item.roles, path); got != item.want {
				t.Fatalf("AllowPath(%v, %q) = %v, want %v", item.roles, path, got, item.want)
			}
		}
	}
}

func TestAllowPathPlacementIsForAdminsOnly(t *testing.T) {
	if !AllowPath([]string{RoleAdmin}, "/api/placement") {
		t.Fatal("admin must see the placement page")
	}
	if AllowPath([]string{RoleOperator}, "/api/placement") {
		t.Fatal("operators run load but do not need the placement internals")
	}
}

func TestUpdatePathsHaveSeparateAdminAndSystemAdminScopes(t *testing.T) {
	if !AllowPath([]string{RoleAdmin}, "/api/updates") || AllowPath([]string{RoleOperator}, "/api/updates") {
		t.Fatal("release status must be available to admins only")
	}
	if SystemAdminOnlyPath("/api/updates") {
		t.Fatal("release status does not require the system account")
	}
	if !SystemAdminOnlyPath("/api/settings/update/apply") || AllowPath([]string{RoleAdmin}, "/api/settings/update/apply") {
		t.Fatal("update apply must pass the system administrator check")
	}
}

func TestMCPIsOpenToEveryRoleAndBearerOnly(t *testing.T) {
	for _, role := range []string{RoleAdmin, RoleOperator, RolePostman, RoleScript, RoleSSH, RoleGitLab} {
		if !AllowPath([]string{role}, "/api/mcp") {
			t.Fatalf("role %s must reach the MCP endpoint, tools are filtered inside", role)
		}
	}
	if !BearerPath("/api/mcp") || BearerPath("/api/mcpx") || BearerPath("/api/profile/tokens") {
		t.Fatal("bearer authentication must cover the MCP endpoint only")
	}
}
