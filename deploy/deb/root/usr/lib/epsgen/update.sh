#!/usr/bin/env sh

SNAPSHOT_ROOT="${EPSGEN_SNAPSHOT_DIR:-/var/backups/epsgen/snapshots}"
UPDATER_BIN="${EPSGEN_UPDATER_BIN:-/usr/lib/epsgen/epsgen-updater}"
UPDATER_SOCKET="${EPSGEN_UPDATER_SOCKET:-/run/epsgen/updater.sock}"

require_root() {
  if [ "$(id -u)" -ne 0 ]; then
    echo "This command must be run as root (try sudo)." >&2
    exit 1
  fi
}

snapshot_create() {
  require_root
  require_docker
  reason="manual"
  id_file=""
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --reason)
        [ "$#" -ge 2 ] || { echo "snapshot: --reason requires a value" >&2; return 2; }
        reason="$2"
        shift 2
        ;;
      --id-file)
        [ "$#" -ge 2 ] || { echo "snapshot: --id-file requires a value" >&2; return 2; }
        id_file="$2"
        shift 2
        ;;
      *) echo "snapshot: unknown option $1" >&2; return 2 ;;
    esac
  done
  case "$reason" in *[!A-Za-z0-9._-]*) echo "snapshot: invalid reason" >&2; return 2 ;; esac
  version="$(cat "$APP_HOME/VERSION")"
  id="$(date +%Y%m%d-%H%M%S)-$version-$$"
  partial="$SNAPSHOT_ROOT/.$id.partial"
  destination="$SNAPSHOT_ROOT/$id"
  rm -rf "$partial"
  mkdir -p "$partial"
  chmod 0700 "$SNAPSHOT_ROOT" "$partial"
  cd "$APP_HOME"

  echo "Creating snapshot $id..."
  if ! /usr/local/bin/epsgen backup_db -o "$partial/database.dump"; then
    rm -rf "$partial"
    return 1
  fi
  if ! compose exec -T postgres pg_restore -U "${POSTGRES_USER:-postgres}" --list < "$partial/database.dump" >/dev/null; then
    echo "snapshot: database dump verification failed" >&2
    rm -rf "$partial"
    return 1
  fi
  tar -C /opt -cpf "$partial/opt-epsgen.tar" epsgen
  tar -C /etc -cpf "$partial/etc-epsgen.tar" epsgen
  package_files="usr/local/bin/epsgen usr/lib/epsgen/update.sh"
  [ ! -d /usr/share/epsgen ] || package_files="$package_files usr/share/epsgen"
  # shellcheck disable=SC2086
  tar -C / -cpf "$partial/package-files.tar" $package_files
  cached_package="/var/cache/epsgen/releases/$version/epsgen_${version}_amd64.deb"
  if [ -f "$cached_package" ]; then
    cp "$cached_package" "$partial/"
  fi

  : > "$partial/images.env"
  for svc in epsgen epsgen-generator epsgen-script-runner frontend; do
    key="$(printf '%s' "$svc" | tr '-' '_')"
    cid="$(compose ps -q "$svc" 2>/dev/null || true)"
    image_id=""
    if [ -n "$cid" ]; then
      image_id="$(docker inspect -f '{{.Image}}' "$cid" 2>/dev/null || true)"
    fi
    if [ -z "$image_id" ]; then
      image_id="$(docker image inspect -f '{{.Id}}' "$svc:$EPSGEN_RELEASE" 2>/dev/null || true)"
    fi
    if [ -z "$image_id" ]; then
      image_id="$(docker image inspect -f '{{.Id}}' "$svc:local" 2>/dev/null || true)"
    fi
    if [ -z "$image_id" ]; then
      echo "snapshot: image for $svc was not found" >&2
      rm -rf "$partial"
      return 1
    fi
    snapshot_tag="$svc:snapshot-$id"
    docker image tag "$image_id" "$snapshot_tag"
    printf '%s=%s\n' "image_$key" "$snapshot_tag" >> "$partial/images.env"
  done

  state_volume="$(docker volume ls --quiet --filter name=epsgen-state | head -n 1)"
  mkdir -p "$partial/state"
  if [ -n "$state_volume" ]; then
    docker run --rm --user 0:0 --entrypoint tar \
      -v "$state_volume:/state:ro" \
      "epsgen:snapshot-$id" -C /state -cpf - . | tar -C "$partial/state" -xpf -
  fi
  previous_state="$(find "$SNAPSHOT_ROOT" -mindepth 2 -maxdepth 2 -type d -name state ! -path '*/.*.partial/state' 2>/dev/null | sort -r | head -n 1)"
  if [ -n "$previous_state" ]; then
    snapshot_link_unchanged "$partial/state" "$previous_state"
  fi

  created_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  cat > "$partial/manifest.env" <<EOF
id=$id
version=$version
reason=$reason
created_at=$created_at
previous_db=
EOF
  cat > "$partial/manifest.json" <<EOF
{"id":"$id","version":"$version","reason":"$reason","created_at":"$created_at"}
EOF
  (
    cd "$partial"
    find . -type f ! -name checksums.sha256 -exec sha256sum {} + | sort > checksums.sha256
  )
  mv "$partial" "$destination"
  chmod 0600 "$destination"/* 2>/dev/null || true
  chmod 0644 "$destination/manifest.json" "$destination/checksums.sha256"
  if [ -n "$id_file" ]; then
    printf '%s\n' "$id" > "$id_file"
    chmod 0600 "$id_file"
  fi
  snapshot_prune
  echo "Created snapshot $destination"
}

snapshot_link_unchanged() {
  target="$1"
  previous="$2"
  find "$target" -type f | while IFS= read -r file; do
    rel="${file#"$target"/}"
    old="$previous/$rel"
    [ -f "$old" ] || continue
    current_sum="$(sha256sum "$file" | cut -d' ' -f1)"
    old_sum="$(sha256sum "$old" | cut -d' ' -f1)"
    if [ "$current_sum" = "$old_sum" ]; then
      rm -f "$file"
      ln "$old" "$file"
    fi
  done
}

snapshot_delete() {
  dir="$1"
  [ -n "$dir" ] && [ "$dir" != "$SNAPSHOT_ROOT" ] || return 0
  image_epsgen=""
  image_epsgen_generator=""
  image_epsgen_script_runner=""
  image_frontend=""
  if [ -f "$dir/images.env" ]; then
    # shellcheck disable=SC1090
    . "$dir/images.env"
    for image_key in image_epsgen image_epsgen_generator image_epsgen_script_runner image_frontend; do
      eval "old_image=\${$image_key:-}"
      [ -z "$old_image" ] || docker image rm "$old_image" >/dev/null 2>&1 || true
    done
  fi
  rm -rf "$dir"
}

snapshot_prune() {
  [ "$reason" = "pre-update" ] || return 0
  kept=0
  for manifest in $(find "$SNAPSHOT_ROOT" -mindepth 2 -maxdepth 2 -name manifest.env -type f 2>/dev/null | sort -r); do
    [ "$(sed -n 's/^reason=//p' "$manifest")" = "pre-update" ] || continue
    kept=$((kept + 1))
    [ "$kept" -gt 3 ] || continue
    dir="$(dirname "$manifest")"
    echo "Removing old update snapshot $dir"
    snapshot_delete "$dir"
  done
}

snapshot_prune_daily() {
  require_root
  require_docker
  days="${1:-7}"
  case "$days" in *[!0-9]*|'') echo "Retention days must be a positive integer" >&2; return 2 ;; esac
  [ "$days" -gt 0 ] || { echo "Retention days must be positive" >&2; return 2; }
  for manifest in $(find "$SNAPSHOT_ROOT" -mindepth 2 -maxdepth 2 -name manifest.env -type f -mtime "+$days" 2>/dev/null); do
    [ "$(sed -n 's/^reason=//p' "$manifest")" = "daily" ] || continue
    dir="$(dirname "$manifest")"
    echo "Removing daily snapshot $dir"
    snapshot_delete "$dir"
  done
}

snapshot_list() {
  require_root
  [ -d "$SNAPSHOT_ROOT" ] || return 0
  for manifest in "$SNAPSHOT_ROOT"/*/manifest.json; do
    [ -f "$manifest" ] || continue
    dir="$(dirname "$manifest")"
    size="$(du -sb "$dir" 2>/dev/null | cut -f1)"
    printf '%s\t%s bytes\t%s\n' "$(basename "$dir")" "${size:-0}" "$(tr -d '\n' < "$manifest")"
  done
}

snapshot_verify() {
  require_root
  require_docker
  id="${1:-}"
  snapshot_valid_id "$id" || return 2
  dir="$SNAPSHOT_ROOT/$id"
  [ -f "$dir/manifest.json" ] || { echo "snapshot $id not found" >&2; return 1; }
  echo "Verifying snapshot $id..."
  (cd "$dir" && sha256sum -c checksums.sha256)
  cd "$APP_HOME"
  compose up -d postgres >/dev/null
  wait_postgres
  compose exec -T postgres pg_restore -U "${POSTGRES_USER:-postgres}" --list < "$dir/database.dump" >/dev/null
  echo "Snapshot $id is valid"
}

snapshot_restore_internal() {
  require_root
  require_docker
  requested_id="$1"
  shift || true
  safety=true
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --no-safety) safety=false ;;
      *) echo "restore: unknown option $1" >&2; return 2 ;;
    esac
    shift
  done
  snapshot_valid_id "$requested_id" || return 2
  snapshot_verify "$requested_id" || return 1
  safety_id=""
  if [ "$safety" = "true" ]; then
    safety_file="$(mktemp)"
    if snapshot_create --reason pre-restore --id-file "$safety_file"; then
      safety_id="$(cat "$safety_file")"
    fi
    rm -f "$safety_file"
    [ -n "$safety_id" ] || { echo "restore: could not create a safety snapshot" >&2; return 1; }
  fi
  if (set -e; snapshot_apply "$requested_id"); then
    return 0
  fi
  echo "Restore of $requested_id failed." >&2
  if [ -n "$safety_id" ]; then
    echo "Restoring safety snapshot $safety_id..." >&2
    if (set -e; snapshot_apply "$safety_id"); then
      current_version="$(cat "$APP_HOME/VERSION")"
      update_health "$current_version" || true
      update_finish || true
    fi
  fi
  return 1
}

snapshot_apply() {
  id="$1"
  dir="$SNAPSHOT_ROOT/$id"
  snapshot_valid_id "$id"
  [ -f "$dir/manifest.env" ]
  cd "$APP_HOME"
  compose up -d postgres >/dev/null
  wait_postgres
  compose stop epsgen frontend epsgen-generator epsgen-script-runner >/dev/null 2>&1 || true
  compose rm -f epsgen frontend epsgen-generator epsgen-script-runner >/dev/null

  staging_opt="/opt/.epsgen-restore-$id"
  staging_etc="/etc/.epsgen-restore-$id"
  rm -rf "$staging_opt" "$staging_etc"
  mkdir -p "$staging_opt" "$staging_etc"
  tar -C "$staging_opt" -xpf "$dir/opt-epsgen.tar"
  tar -C "$staging_etc" -xpf "$dir/etc-epsgen.tar"
  rm -rf /opt/epsgen.replaced /etc/epsgen.replaced
  cd /
  mv /opt/epsgen /opt/epsgen.replaced
  mv "$staging_opt/epsgen" /opt/epsgen
  rm -rf "$staging_opt"
  mv /etc/epsgen /etc/epsgen.replaced
  mv "$staging_etc/epsgen" /etc/epsgen
  rm -rf "$staging_etc"
  staging_package="$(mktemp -d /tmp/epsgen-package-restore.XXXXXX)"
  tar -C "$staging_package" -xpf "$dir/package-files.tar"
  cp "$staging_package/usr/local/bin/epsgen" /usr/local/bin/epsgen.restore
  chmod 0755 /usr/local/bin/epsgen.restore
  mv /usr/local/bin/epsgen.restore /usr/local/bin/epsgen
  cp "$staging_package/usr/lib/epsgen/update.sh" /usr/lib/epsgen/update.sh.restore
  mv /usr/lib/epsgen/update.sh.restore /usr/lib/epsgen/update.sh
  if [ -d "$staging_package/usr/share/epsgen" ]; then
    rm -rf /usr/share/epsgen.replaced
    mv /usr/share/epsgen /usr/share/epsgen.replaced 2>/dev/null || true
    mv "$staging_package/usr/share/epsgen" /usr/share/epsgen
  fi
  rm -rf "$staging_package" /usr/share/epsgen.replaced /opt/epsgen.replaced /etc/epsgen.replaced

  if [ -f /etc/epsgen/epsgen.env ]; then
    # shellcheck disable=SC1091
    . /etc/epsgen/epsgen.env
  fi
  APP_HOME="${EPSGEN_HOME:-/opt/epsgen}"
  ENV_FILE="${EPSGEN_ENV:-/etc/epsgen/epsgen.env}"
  COMPOSE_FILE="${EPSGEN_COMPOSE_FILE:-docker-compose.installer.yml}"
  COMPOSE="docker compose --env-file $ENV_FILE -f $APP_HOME/$COMPOSE_FILE"
  BUILD_STATE_FILE="${EPSGEN_BUILD_STATE:-/etc/epsgen/build.state}"
  # shellcheck disable=SC1090
  . "$dir/images.env"
  version="$(sed -n 's/^version=//p' "$dir/manifest.env")"
  EPSGEN_RELEASE="$version"
  export EPSGEN_RELEASE
  for svc in epsgen epsgen-generator epsgen-script-runner frontend; do
    key="$(printf '%s' "$svc" | tr '-' '_')"
    eval "snapshot_image=\${image_$key}"
    docker image tag "$snapshot_image" "$svc:$version"
  done
  if [ -d "$dir/state" ] || [ -f "$dir/state.tar" ]; then
    state_volume="$(docker volume ls --quiet --filter name=epsgen-state | head -n 1)"
    if [ -n "$state_volume" ]; then
      if [ -d "$dir/state" ]; then
        docker run --rm --user 0:0 --entrypoint sh \
          -v "$state_volume:/state" -v "$dir:/snapshot:ro" \
          "epsgen:snapshot-$id" -c 'rm -rf /state/* /state/.[!.]* /state/..?* 2>/dev/null || true; tar -C /snapshot/state -cpf - . | tar -C /state -xpf -'
      else
        docker run --rm --user 0:0 --entrypoint sh \
          -v "$state_volume:/state" -v "$dir:/snapshot:ro" \
          "epsgen:snapshot-$id" -c 'rm -rf /state/* /state/.[!.]* /state/..?* 2>/dev/null || true; tar -C /state -xpf /snapshot/state.tar'
      fi
    fi
  fi

  db="${POSTGRES_DB:-epsgen}"
  operation_suffix="$(date +%s%N)-$$"
  restored_db="epsgen_restore_$operation_suffix"
  previous_db="epsgen_before_$operation_suffix"
  compose exec -T postgres dropdb -U "${POSTGRES_USER:-postgres}" --if-exists "$restored_db"
  compose exec -T postgres createdb -U "${POSTGRES_USER:-postgres}" -T template0 "$restored_db"
  compose exec -T postgres pg_restore \
    -U "${POSTGRES_USER:-postgres}" -d "$restored_db" \
    --no-owner --no-acl --exit-on-error < "$dir/database.dump"
  compose exec -T postgres psql -U "${POSTGRES_USER:-postgres}" -d "$restored_db" \
    -v ON_ERROR_STOP=1 -c 'SELECT 1 FROM schema_migrations LIMIT 1;' >/dev/null
  compose exec -T postgres psql -U "${POSTGRES_USER:-postgres}" -d postgres \
    -v ON_ERROR_STOP=1 -v current="$db" -v restored="$restored_db" -v previous="$previous_db" <<'SQL'
SELECT pg_terminate_backend(pid) FROM pg_stat_activity
WHERE datname IN (:'current', :'restored', :'previous') AND pid <> pg_backend_pid();
SQL
  if ! compose exec -T postgres psql -U "${POSTGRES_USER:-postgres}" -d postgres \
    -v ON_ERROR_STOP=1 -v current="$db" -v previous="$previous_db" <<'SQL'
ALTER DATABASE :"current" RENAME TO :"previous";
SQL
  then
    return 1
  fi
  if ! compose exec -T postgres psql -U "${POSTGRES_USER:-postgres}" -d postgres \
    -v ON_ERROR_STOP=1 -v current="$db" -v restored="$restored_db" <<'SQL'
ALTER DATABASE :"restored" RENAME TO :"current";
SQL
  then
    compose exec -T postgres psql -U "${POSTGRES_USER:-postgres}" -d postgres \
      -v ON_ERROR_STOP=1 -v current="$db" -v previous="$previous_db" <<'SQL' || true
ALTER DATABASE :"previous" RENAME TO :"current";
SQL
    return 1
  fi
  mkdir -p /var/lib/epsgen/update
  printf '%s\n' "$previous_db" > /var/lib/epsgen/update/previous.db
  chmod 0600 /var/lib/epsgen/update/previous.db
  cd "$APP_HOME"
  /usr/local/bin/epsgen install --maintenance
}

update_health() {
  require_root
  require_docker
  expected="${1:-}"
  cd "$APP_HOME"
  actual="$(cat "$APP_HOME/VERSION")"
  if [ -n "$expected" ] && [ "$actual" != "$(printf '%s' "$expected" | sed 's/^v//')" ]; then
    echo "health: installed version $actual does not match $expected" >&2
    return 1
  fi
  i=0
  while [ "$i" -lt 90 ]; do
    healthy=true
    for svc in postgres epsgen epsgen-generator epsgen-script-runner; do
      svc_running "$svc" || healthy=false
    done
    if [ "$healthy" = "true" ] && docker exec epsgen wget --no-check-certificate -q -O /dev/null https://127.0.0.1:8080/healthz 2>/dev/null; then
      echo "Eventra $actual is healthy"
      return 0
    fi
    i=$((i + 1))
    sleep 2
  done
  echo "health: Eventra $actual did not become healthy" >&2
  return 1
}

update_finish() {
  require_root
  require_docker
  cd "$APP_HOME"
  compose up -d frontend
  if [ -f /var/lib/epsgen/update/previous.db ]; then
    previous="$(cat /var/lib/epsgen/update/previous.db)"
    case "$previous" in
      epsgen_before_*)
        compose exec -T postgres dropdb -U "${POSTGRES_USER:-postgres}" --if-exists "$previous" || true
        rm -f /var/lib/epsgen/update/previous.db
        ;;
    esac
  fi
  compose ps
  print_access_url
}

snapshot_valid_id() {
  case "$1" in
    ""|*[!A-Za-z0-9._-]*|*..*) echo "Invalid snapshot id" >&2; return 1 ;;
    *) return 0 ;;
  esac
}
