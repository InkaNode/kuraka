#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source <(sed -n '/^ensure_desk_settings() {$/,/^}$/p' deploy/apply-updates.sh)
tmp=$(mktemp -d)
trap 'rm -f -- "$tmp/compose" "$tmp/expected"; rmdir -- "$tmp"' EXIT

cat >"$tmp/compose" <<'YAML'
services:
  app:
    environment:
      LIBREDESK_SYSTEM_USER_PASSWORD: ${LIBREDESK_SYSTEM_USER_PASSWORD}
    labels:
      LIBREDESK_META__API_URL: leave-this-alone
  db:
    environment:
      LIBREDESK_WHATSAPP__API_URL: leave-this-alone
YAML
cat >"$tmp/expected" <<'YAML'
services:
  app:
    environment:
      LIBREDESK_SYSTEM_USER_PASSWORD: ${LIBREDESK_SYSTEM_USER_PASSWORD}
      LIBREDESK_WHATSAPP__API_URL: http://kuraka:8080/wa
      LIBREDESK_META__API_URL: http://kuraka:8080/meta
      LIBREDESK_SOCIAL__RELAY_URL: http://kuraka:8080/social-relay
    labels:
      LIBREDESK_META__API_URL: leave-this-alone
  db:
    environment:
      LIBREDESK_WHATSAPP__API_URL: leave-this-alone
YAML
ensure_desk_settings "$tmp/compose"
cmp "$tmp/compose" "$tmp/expected"
ensure_desk_settings "$tmp/compose"
cmp "$tmp/compose" "$tmp/expected"

sed -i '/http:\/\/kuraka:8080\/wa/d; /http:\/\/kuraka:8080\/meta/a\      LIBREDESK_META__API_URL: obsolete' "$tmp/compose"
ensure_desk_settings "$tmp/compose"
cmp "$tmp/compose" "$tmp/expected"

sed -i 's#http://kuraka:8080/meta#obsolete#' "$tmp/compose"
ensure_desk_settings "$tmp/compose"
cmp "$tmp/compose" "$tmp/expected"

sed -i '/LIBREDESK_SYSTEM_USER_PASSWORD:/d' "$tmp/expected"
cp "$tmp/expected" "$tmp/compose"
if ensure_desk_settings "$tmp/compose"; then exit 1; fi
cmp "$tmp/compose" "$tmp/expected"
