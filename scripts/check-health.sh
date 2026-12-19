#!/bin/sh
# Check a remote MuleZ instance. Export MULEZ_PASSWORD (and optionally
# MULEZ_USER, MULEZ_URL) to also verify /api/status and HighID.
set -eu
HOST=${1:-${HOST:-}}
if [ -z "$HOST" ]; then
  echo "usage: $0 user@host" >&2
  exit 2
fi
USER=${MULEZ_USER:-admin}
PASSWORD=${MULEZ_PASSWORD:-}
BASE=${MULEZ_URL:-https://127.0.0.1:8080}

if [ -z "$PASSWORD" ]; then
  echo "MULEZ_PASSWORD not set; only checking the public health endpoint" >&2
  ssh "$HOST" "curl -sk '$BASE/api/health'"
  echo
  exit 0
fi

REMOTE_JAR=$(ssh "$HOST" 'mktemp')
trap 'ssh "$HOST" "rm -f $REMOTE_JAR" >/dev/null 2>&1 || true' EXIT
printf '{"username":"%s","password":"%s"}' "$USER" "$PASSWORD" |
  ssh "$HOST" "curl -sk -c '$REMOTE_JAR' -H 'Content-Type: application/json' --data-binary @- '$BASE/api/login' >/dev/null"
STATUS=$(ssh "$HOST" "curl -sk -b '$REMOTE_JAR' '$BASE/api/status'")
echo "$STATUS"
echo "$STATUS" | grep -q '"connected":true' || { echo "daemon not connected"; exit 1; }
echo "$STATUS" | grep -q '"low_id":false' || { echo "not HighID"; exit 1; }
echo "HighID OK"
