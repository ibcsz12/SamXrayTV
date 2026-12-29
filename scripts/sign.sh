#!/usr/bin/env bash
# Creates the local signing key if missing and signs build/aroot/pkg.tar.gz.
# Works both after scripts/build.sh and inside a prebuilt release archive:
# only openssl is required.
# Usage: scripts/sign.sh [build_dir]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${1:-${OUT_DIR:-$ROOT/build}}"
case "$OUT" in /*) ;; *) OUT="$ROOT/$OUT" ;; esac
KEYS="$OUT/keys"

command -v openssl >/dev/null 2>&1 || { echo "missing required tool: openssl" >&2; exit 1; }
[ -f "$OUT/aroot/pkg.tar.gz" ] || { echo "missing $OUT/aroot/pkg.tar.gz (build or unpack a release archive first)" >&2; exit 1; }

mkdir -p "$KEYS" "$OUT/aroot"

if [ ! -f "$KEYS/private.pem" ]; then
  echo "==> generating signing key: $KEYS/private.pem (RSA-2048)"
  openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 \
    -out "$KEYS/private.pem" >/dev/null 2>&1
  chmod 600 "$KEYS/private.pem"
fi

openssl pkey -in "$KEYS/private.pem" -pubout -out "$KEYS/public.pem" >/dev/null 2>&1
cp "$KEYS/public.pem" "$OUT/aroot/public.pem"
openssl dgst -sha256 -sign "$KEYS/private.pem" \
  -out "$OUT/aroot/pkg.tar.gz.signature" "$OUT/aroot/pkg.tar.gz"
openssl dgst -sha256 -verify "$OUT/aroot/public.pem" \
  -signature "$OUT/aroot/pkg.tar.gz.signature" "$OUT/aroot/pkg.tar.gz"
echo "==> signed: $OUT/aroot/pkg.tar.gz"
