package app

import "net/http"

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	a.auth.Register(mux)
	a.avatars.Register(mux)
	a.snake.Register(mux)
	a.apiTokens.Register(mux)
	a.mcp.Register(mux)
	a.audit.Register(mux)
	a.chat.Register(mux)
	a.templates.Register(mux)
	a.placeholders.Register(mux)
	a.scripts.Register(mux)
	a.loadjobs.Register(mux)
	a.correlation.Register(mux)
	a.runtime.Register(mux)
	a.notifications.Register(mux)
	a.updates.Register(mux)
	a.system.Register(mux)
	a.httpClient.Register(mux)
	a.ssh.Register(mux)
	a.gitlab.Register(mux)
	a.executors.Register(mux)
	a.settings.Register(mux)
	a.ldap.Register(mux)
	return mux
}
