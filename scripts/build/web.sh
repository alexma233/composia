#!/usr/bin/env sh
set -eu

case "${COMPOSIA_CANARY_TARGET:-}" in
  "" | controller) ;;
  *) exit 0 ;;
esac

cd "$(dirname "$0")/../.."
if command -v deno >/dev/null 2>&1; then
  deno install --frozen
  deno task web:build
else
  rm -rf web/build
  docker buildx build --target web-artifacts --output type=local,dest=web/build .
fi
