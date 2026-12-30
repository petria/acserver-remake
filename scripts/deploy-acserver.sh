#!/usr/bin/env bash
set -euo pipefail

: "${DEPLOY_SHA:?DEPLOY_SHA is required}"
: "${IMAGE:?IMAGE is required}"
: "${GHCR_USERNAME:?GHCR_USERNAME is required}"
: "${GHCR_PASSWORD:?GHCR_PASSWORD is required}"

DEPLOY_WORKDIR="${DEPLOY_WORKDIR:-/home/hokan/acserver-deploy}"
RUNTIME_DIR="${RUNTIME_DIR:-/home/hokan/acserver}"
COMPOSE_FILE="$DEPLOY_WORKDIR/docker-compose.yml"
UNIT_FILE="$DEPLOY_WORKDIR/acserver-remake.service"

if [[ "$(id -un)" != "hokan" ]]; then
  echo "Deployment must run as hokan" >&2
  exit 1
fi

for file in \
  "$RUNTIME_DIR/cfg/server_cfg.ini" \
  "$RUNTIME_DIR/cfg/entry_list.ini" \
  "$COMPOSE_FILE" \
  "$UNIT_FILE"; do
  if [[ ! -f "$file" ]]; then
    echo "Required deployment file is missing: $file" >&2
    exit 1
  fi
done

for directory in content system; do
  if [[ ! -d "$RUNTIME_DIR/$directory" ]]; then
    echo "Required Assetto Corsa directory is missing: $RUNTIME_DIR/$directory" >&2
    exit 1
  fi
done

require_ini_value() {
  local key="$1"
  local value="$2"
  if ! grep -Eq "^[[:space:]]*${key}[[:space:]]*=[[:space:]]*${value}[[:space:]]*$" \
    "$RUNTIME_DIR/cfg/server_cfg.ini"; then
    echo "Expected $key=$value in $RUNTIME_DIR/cfg/server_cfg.ini" >&2
    exit 1
  fi
}

require_ini_value TCP_PORT 9600
require_ini_value UDP_PORT 9600
require_ini_value HTTP_PORT 8081

expected_image="${IMAGE}:${DEPLOY_SHA}"
printf '%s' "$GHCR_PASSWORD" | docker login ghcr.io \
  --username "$GHCR_USERNAME" --password-stdin
docker pull "$expected_image"

mkdir -p "$RUNTIME_DIR/results"
cd "$DEPLOY_WORKDIR"
umask 077
cat > .env <<EOF
ACSERVER_IMAGE_TAG=${DEPLOY_SHA}
EOF

sudo -n ufw allow 9600/tcp
sudo -n ufw allow 9600/udp
sudo -n ufw allow 8081/tcp
sudo -n install -m 0644 "$UNIT_FILE" /etc/systemd/system/acserver-remake.service
sudo -n systemctl daemon-reload

sudo -n systemctl enable acserver-remake.service
sudo -n systemctl restart acserver-remake.service

deadline=$((SECONDS + 60))
while (( SECONDS < deadline )); do
  if sudo -n systemctl is-active --quiet acserver-remake.service \
    && curl -fsS http://127.0.0.1:8081/INFO >/dev/null; then
    break
  fi
  sleep 2
done

sudo -n systemctl is-active --quiet acserver-remake.service
curl -fsS http://127.0.0.1:8081/INFO >/dev/null

actual_image="$(docker inspect --format '{{.Config.Image}}' acserver-remake)"
if [[ "$actual_image" != "$expected_image" ]]; then
  echo "Deployed image mismatch: expected $expected_image, got $actual_image" >&2
  exit 1
fi

network_mode="$(docker inspect --format '{{.HostConfig.NetworkMode}}' acserver-remake)"
if [[ "$network_mode" != "host" ]]; then
  published_ports="$(docker port acserver-remake)"
  for protocol_port in 9600/tcp 9600/udp 8081/tcp; do
    if ! grep -q "$protocol_port" <<<"$published_ports"; then
      echo "Missing published port: $protocol_port" >&2
      exit 1
    fi
  done
fi

ss -lnt | grep -Eq '[:.]9600[[:space:]]'
ss -lnu | grep -Eq '[:.]9600[[:space:]]'
ss -lnt | grep -Eq '[:.]8081[[:space:]]'

echo "Deployed $expected_image"
