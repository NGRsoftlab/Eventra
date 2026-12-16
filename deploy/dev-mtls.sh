#!/usr/bin/env sh
set -eu

dir=/etc/epsgen/mtls
mkdir -p "$dir"

if [ ! -s "$dir/ca.crt" ] && [ ! -s "$dir/ca.key" ]; then
  for identity_file in "$dir/platform.crt" "$dir/platform.key" "$dir/generator.crt" \
    "$dir/generator.key" "$dir/script-runner.crt" "$dir/script-runner.key"; do
    if [ -s "$identity_file" ]; then
      echo "mTLS identity exists but the CA is missing: $identity_file" >&2
      exit 1
    fi
  done
fi
if [ -s "$dir/ca.crt" ] && [ ! -s "$dir/ca.key" ]; then
  echo "mTLS CA certificate exists but its private key is missing" >&2
  exit 1
fi
if [ ! -s "$dir/ca.key" ]; then
  openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -out "$dir/ca.key"
fi
if [ ! -s "$dir/ca.crt" ]; then
  openssl req -x509 -new -sha256 -days 3650 -key "$dir/ca.key" -out "$dir/ca.crt" \
    -subj '/CN=epsgen development service CA' \
    -addext 'basicConstraints=critical,CA:TRUE' \
    -addext 'keyUsage=critical,keyCertSign,cRLSign'
fi

identity() {
  name="$1"
  common_name="$2"
  usage="$3"
  cert="$dir/$name.crt"
  key="$dir/$name.key"
  if [ -s "$cert" ] && [ -s "$key" ]; then
    return
  fi
  if [ -s "$cert" ] && [ ! -s "$key" ]; then
    echo "mTLS certificate exists but its private key is missing: $cert" >&2
    exit 1
  fi
  if [ ! -s "$key" ]; then
    openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$key"
  fi
  openssl req -new -key "$key" -out "$dir/$name.csr" -subj "/CN=$common_name"
  printf '%s\n' \
    'basicConstraints=critical,CA:FALSE' \
    'keyUsage=critical,digitalSignature,keyEncipherment' \
    "extendedKeyUsage=$usage" \
    "subjectAltName=DNS:$common_name" > "$dir/$name.ext"
  openssl x509 -req -sha256 -days 825 -in "$dir/$name.csr" \
    -CA "$dir/ca.crt" -CAkey "$dir/ca.key" -CAserial "$dir/ca.srl" -CAcreateserial \
    -out "$cert" -extfile "$dir/$name.ext"
  rm -f "$dir/$name.csr" "$dir/$name.ext"
}

identity platform epsgen-platform clientAuth
identity generator epsgen-generator serverAuth
identity script-runner epsgen-script-runner serverAuth
chmod 0600 "$dir/ca.key"
chmod 0600 "$dir/platform.key" "$dir/script-runner.key"
chown 0:10001 "$dir/generator.key" 2>/dev/null || true
chmod 0640 "$dir/generator.key"
chmod 0644 "$dir"/*.crt
