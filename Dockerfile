FROM golang:1.27-alpine AS build

WORKDIR /src

ENV CGO_ENABLED=0 GOOS=linux GOARCH=amd64

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY VERSION version.go ./
COPY cmd ./cmd
COPY internal ./internal
COPY docs ./docs

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags="-s -w" -o /out/epsgen ./cmd/epsgen \
    && go build -trimpath -ldflags="-s -w" -o /out/epsgen-generator ./cmd/epsgen-generator \
    && go build -trimpath -ldflags="-s -w" -o /out/epsgen-script-runner ./cmd/epsgen-script-runner

FROM alpine:3.24 AS backend

RUN apk add --no-cache openssl \
    && addgroup -S epsgen \
    && adduser -S -G epsgen epsgen

WORKDIR /app

COPY --from=build /out/epsgen /usr/local/bin/epsgen
COPY --from=build /out/epsgen-generator /usr/lib/epsgen/epsgen-generator
COPY --from=build /out/epsgen-script-runner /usr/lib/epsgen/epsgen-script-runner

RUN mkdir -p /var/lib/epsgen && chown epsgen:epsgen /var/lib/epsgen && chmod 700 /var/lib/epsgen

VOLUME ["/var/lib/epsgen"]

USER epsgen

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/epsgen"]

FROM alpine:3.24 AS generator

RUN apk add --no-cache libcap \
    && addgroup -S -g 10001 epsgen \
    && adduser -S -u 10001 -G epsgen epsgen

WORKDIR /app

COPY --from=build /out/epsgen-generator /usr/local/bin/epsgen-generator

RUN setcap cap_net_raw+ep /usr/local/bin/epsgen-generator || true

USER epsgen

EXPOSE 8081

ENTRYPOINT ["/usr/local/bin/epsgen-generator"]

FROM alpine:3.24 AS script-runner

RUN apk add --no-cache docker-cli

WORKDIR /app

COPY --from=build /out/epsgen-script-runner /usr/local/bin/epsgen-script-runner

EXPOSE 8082

ENTRYPOINT ["/usr/local/bin/epsgen-script-runner"]
