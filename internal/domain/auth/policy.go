package auth

import "strings"

func PublicPath(path string) bool {
	if path == "/healthz" || path == "/metrics" || strings.HasPrefix(path, "/swagger/") {
		return true
	}
	return path == "/api/auth/login"
}

func BearerPath(path string) bool {
	return path == "/api/mcp" || strings.HasPrefix(path, "/api/mcp/")
}

func SystemAdminOnlyPath(path string) bool {
	return strings.HasPrefix(path, "/api/settings")
}

func AllowPath(roles []string, path string) bool {
	if SystemAdminOnlyPath(path) {
		return false
	}
	if isNotificationsPath(path) || isChatPath(path) || isProfilePath(path) || BearerPath(path) {
		return true
	}
	for _, role := range roles {
		if roleAllowsPath(role, path) {
			return true
		}
	}
	return false
}

func roleAllowsPath(role string, path string) bool {
	switch role {
	case RoleAdmin:
		return true
	case RoleOperator:
		return !isAdminOnlyPath(path) && !isScriptPath(path) && !isHTTPClientPath(path) &&
			!isSSHPath(path) && !isGitLabPath(path)
	case RolePostman:
		return isSessionPath(path) || isHTTPClientPath(path)
	case RoleScript:
		return isSessionPath(path) || isScriptPath(path)
	case RoleSSH:
		return isSessionPath(path) || isSSHPath(path)
	case RoleGitLab:
		return isSessionPath(path) || (isGitLabPath(path) && !isGitLabSettingsPath(path))
	default:
		return false
	}
}

func isAdminOnlyPath(path string) bool {
	return strings.HasPrefix(path, "/api/users") ||
		strings.HasPrefix(path, "/api/audit-events") ||
		strings.HasPrefix(path, "/api/executors") ||
		strings.HasPrefix(path, "/api/executor-runs") ||
		strings.HasPrefix(path, "/api/remote-hosts") ||
		strings.HasPrefix(path, "/api/presence") ||
		strings.HasPrefix(path, "/api/placement") ||
		strings.HasPrefix(path, "/api/updates") ||
		isGitLabSettingsPath(path)
}

func isSessionPath(path string) bool {
	return strings.HasPrefix(path, "/api/auth/")
}

func isHTTPClientPath(path string) bool {
	return strings.HasPrefix(path, "/api/http/")
}

func isSSHPath(path string) bool {
	return strings.HasPrefix(path, "/api/ssh/")
}

func isNotificationsPath(path string) bool {
	return strings.HasPrefix(path, "/api/notifications")
}

func isProfilePath(path string) bool {
	return strings.HasPrefix(path, "/api/profile") || strings.HasPrefix(path, "/api/avatars")
}

func isChatPath(path string) bool {
	return strings.HasPrefix(path, "/api/chat")
}

func isScriptPath(path string) bool {
	return strings.HasPrefix(path, "/api/scripts") || strings.HasPrefix(path, "/api/script-runs")
}

func isGitLabPath(path string) bool {
	return strings.HasPrefix(path, "/api/gitlab")
}

func isGitLabSettingsPath(path string) bool {
	return strings.HasPrefix(path, "/api/gitlab/settings")
}
