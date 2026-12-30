#!/usr/bin/env bash
# Builds the SamXrayTV Tizen TV application WGT into build/app.
# Requires Tizen Studio CLI with the signing profile used for Tizen 4.0 WGTs.
# Usage: scripts/build-app.sh [--tizen /path/to/tizen] [--profile NAME]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${OUT_DIR:-$ROOT/build}"
case "$OUT" in /*) ;; *) OUT="$ROOT/$OUT" ;; esac
TIZEN="${TIZEN_BIN:-$HOME/tizen-studio/tools/ide/bin/tizen}"
PROFILE="${TIZEN_PROFILE:-samxraytv}"
APP_SRC="$ROOT/tizen4/app"
APP_OUT="$OUT/app"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --tizen) TIZEN="${2:-}"; shift 2 ;;
    --profile) PROFILE="${2:-}"; shift 2 ;;
    -h|--help) echo "usage: $0 [--tizen PATH] [--profile NAME]"; exit 0 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

[ -x "$TIZEN" ] || { echo "error: tizen CLI not executable: $TIZEN" >&2; exit 1; }
[ -f "$APP_SRC/config.xml" ] || { echo "error: app source missing: $APP_SRC" >&2; exit 1; }

rm -rf "$APP_OUT"
mkdir -p "$APP_OUT"
cp -R "$APP_SRC/." "$APP_OUT/"
rm -f "$APP_OUT"/*.wgt "$APP_OUT/signature1.xml" "$APP_OUT/author-signature.xml" "$APP_OUT/.manifest.tmp"

if ! (cd "$APP_OUT" && "$TIZEN" package -t wgt -s "$PROFILE" -- "$APP_OUT"); then
  echo "error: tizen package failed" >&2
  exit 1
fi
WGT="$APP_OUT/SamXrayTV.wgt"
[ -f "$WGT" ] || { echo "error: $WGT not produced" >&2; exit 1; }
echo "==> built: $WGT"
