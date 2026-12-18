#!/usr/bin/env sh
set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
ROOT="$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)"
VERSION="${1:-$(cat "$ROOT/VERSION")}"
PACKAGE_NAME="epsgen"
OUT_DIR="$ROOT/build/deb"
STAGE_ROOT="$ROOT/build/.deb-stage"
STAGE="$STAGE_ROOT/${PACKAGE_NAME}_${VERSION}_amd64"
APP_DIR="$STAGE/opt/epsgen"
DEB_PATH="$OUT_DIR/${PACKAGE_NAME}_${VERSION}_amd64.deb"

rm -rf "$STAGE"
mkdir -p "$STAGE/DEBIAN" "$APP_DIR" "$OUT_DIR"

cp -R "$ROOT/deploy/deb/DEBIAN/." "$STAGE/DEBIAN/"
cp -R "$ROOT/deploy/deb/root/." "$STAGE/"
sed -i "s/^Version: .*/Version: $VERSION/" "$STAGE/DEBIAN/control"
sed -i "s/^Architecture: .*/Architecture: amd64/" "$STAGE/DEBIAN/control"
if [ -n "${EPSGEN_RELEASE_PUBLIC_KEY:-}" ]; then
  sed -i "s/^EPSGEN_RELEASE_PUBLIC_KEY=.*/EPSGEN_RELEASE_PUBLIC_KEY=$EPSGEN_RELEASE_PUBLIC_KEY/" "$STAGE/usr/share/epsgen/epsgen.env.default"
fi

mkdir -p "$STAGE/usr/lib/epsgen"
if command -v go >/dev/null 2>&1; then
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$STAGE/usr/lib/epsgen/epsgen-updater" ./cmd/epsgen-updater
elif command -v docker >/dev/null 2>&1; then
  MSYS_NO_PATHCONV=1 docker run --rm -v "$ROOT:/work" -w /work -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH=amd64 golang:1.27-alpine \
    go build -trimpath -ldflags="-s -w" -o "build/.deb-stage/${PACKAGE_NAME}_${VERSION}_amd64/usr/lib/epsgen/epsgen-updater" ./cmd/epsgen-updater
else
  echo "Go or docker is required to build the host updater" >&2
  exit 1
fi

tar \
  --exclude='node_modules' \
  --exclude='frontend/dist' \
  --exclude='deploy/deb' \
  --exclude='*.exe' \
  --exclude='README.md' \
  --exclude='*.test' \
  --exclude='*.out' \
  --exclude='*.log' \
  --exclude='*.pprof' \
  --exclude='coverage.*' \
  -C "$ROOT" -cf - \
    .dockerignore \
    .gitattributes \
    .gitignore \
    Dockerfile \
    docker-compose.installer.yml \
    VERSION \
    version.go \
    go.mod \
    go.sum \
    tools.go \
    cmd \
    docs \
    internal \
    deploy \
    frontend \
  | tar -C "$APP_DIR" -xf -

find "$STAGE" -type d -exec chmod 0755 {} +
find "$STAGE" -type f -exec chmod 0644 {} +
chmod 0755 "$STAGE/DEBIAN/preinst" "$STAGE/DEBIAN/postinst" "$STAGE/DEBIAN/prerm" "$STAGE/DEBIAN/postrm" "$STAGE/usr/local/bin/epsgen" "$STAGE/usr/lib/epsgen/epsgen-updater"

if command -v dpkg-deb >/dev/null 2>&1; then
  dpkg-deb --build --root-owner-group "$STAGE" "$DEB_PATH"
elif command -v docker >/dev/null 2>&1; then
  MSYS_NO_PATHCONV=1 docker run --rm -v "$ROOT:/work" -w /work debian:bookworm-slim sh -c \
    "cp -R build/.deb-stage/${PACKAGE_NAME}_${VERSION}_amd64 /tmp/package && \
     find /tmp/package -type d -exec chmod 0755 {} + && \
     find /tmp/package -type f -exec chmod 0644 {} + && \
     chmod 0755 /tmp/package/DEBIAN/preinst /tmp/package/DEBIAN/postinst \
       /tmp/package/DEBIAN/prerm /tmp/package/DEBIAN/postrm /tmp/package/usr/local/bin/epsgen \
       /tmp/package/usr/lib/epsgen/epsgen-updater && \
     dpkg-deb --build --root-owner-group /tmp/package build/deb/${PACKAGE_NAME}_${VERSION}_amd64.deb"
else
  echo "dpkg-deb or docker is required to build the package" >&2
  exit 1
fi

rm -rf "$STAGE_ROOT"

echo "Built $DEB_PATH"
