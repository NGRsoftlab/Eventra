package exchange

import (
	"context"

	"epsgen/internal/httpclient"
)

type HTTP struct{}

func NewHTTP() HTTP {
	return HTTP{}
}

func (HTTP) Normalize(request httpclient.Request) (httpclient.Request, error) {
	return httpclient.Normalize(request)
}

func (HTTP) Do(ctx context.Context, request httpclient.Request) (*httpclient.Response, error) {
	return httpclient.Do(ctx, request)
}
