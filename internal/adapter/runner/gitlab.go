package runner

import (
	"time"

	domaingitlab "epsgen/internal/domain/gitlab"
	"epsgen/internal/gitlab"
)

type Clients struct {
	timeout time.Duration
}

func NewClients(timeout time.Duration) Clients {
	return Clients{timeout: timeout}
}

func (c Clients) Client(baseURL string, token string) domaingitlab.Client {
	return gitlab.NewClient(baseURL, token, c.timeout)
}
