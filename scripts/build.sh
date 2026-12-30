#!/usr/bin/env bash
# Builds SamXrayTV artifacts into ./build:
#   build/tv/     runtime files pushed to the TV
#   build/aroot/  archive-root payload + boot package (Tizen 6.0+)
#   build/tizen4/ rootprobe4 WGT source tree (Tizen 4.0)
# Usage: scripts/build.sh [--tizen4]
#   --tizen4  build only the Go ARM binary and the Tizen 4.0 WGT/JS payload (no .NET needed)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${OUT_DIR:-$ROOT/build}"
case "$OUT" in /*) ;; *) OUT="$ROOT/$OUT" ;; esac
GO_BIN="${GO:-go}"
DOTNET_BIN="${DOTNET:-dotnet}"
TIZEN4_ONLY=0

case "${1:-}" in
  --tizen4) TIZEN4_ONLY=1 ;;
  "") ;;
  *) echo "usage: $0 [--tizen4]" >&2; exit 2 ;;
esac

need() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing required tool: $1" >&2; exit 1; }
}
need "$GO_BIN"
need base64
need sed
if [ "$TIZEN4_ONLY" -eq 0 ]; then
  need "$DOTNET_BIN"
  need tar
fi

if [ "$TIZEN4_ONLY" -eq 0 ]; then
  rm -rf "$OUT/tv" "$OUT/aroot" "$OUT/cs"
  mkdir -p "$OUT/aroot" "$OUT/cs" "$OUT/keys"
fi
rm -rf "$OUT/tv" "$OUT/tizen4"
mkdir -p "$OUT/tv" "$OUT/tizen4"

echo "==> Go client (GOOS=linux GOARCH=arm GOARM=7)"
(
  cd "$ROOT/client"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
    "$GO_BIN" build -trimpath -ldflags="-s -w -T 0xb7001000" -o "$OUT/tv/samxraytv" .
)

echo "==> Tizen 4.0 rootprobe WGT + JS ELF loader"
rm -rf "$OUT/tizen4/wgt"
cp -R "$ROOT/tizen4/wgt" "$OUT/tizen4/wgt"
# Keep the embedded base64 blobs honest against the checked-in machine code.
scan_js="$(sed -n "s/^var SCAN_B64 = '\([^']*\)';.*/\1/p" "$ROOT/tizen4/wgt/service/service.js" | head -n 1)"
scan_bin="$(base64 < "$ROOT/tizen4/payload/scan_dyn.bin" | tr -d '\n')"
[ "$scan_js" = "$scan_bin" ] || { echo "error: service.js SCAN_B64 does not match payload/scan_dyn.bin" >&2; exit 1; }
stub_js="$(sed -n "s/.*var STUB = new Buffer('\([^']*\)'.*/\1/p" "$ROOT/tizen4/payload/elfloader.js" | head -n 1)"
stub_bin="$(base64 < "$ROOT/tizen4/payload/stubs.bin" | tr -d '\n')"
[ "$stub_js" = "$stub_bin" ] || { echo "error: elfloader.js STUB does not match payload/stubs.bin" >&2; exit 1; }
cp "$ROOT/tizen4/payload/elfloader.js" "$OUT/tv/elfloader.js"
cp "$ROOT/tizen4/wgt/service/service.js" "$OUT/tv/samxray-service.js"
cp "$ROOT/tizen4/samxraytv.service" "$OUT/tv/samxraytv.service"
chmod 644 "$OUT/tv/elfloader.js" "$OUT/tv/samxray-service.js" "$OUT/tv/samxraytv.service"
chmod 755 "$OUT/tv/samxraytv"

echo "==> packaging rootprobe4.wgt"
need zip
rm -f "$OUT/tizen4/rootprobe4.wgt" \
  "$OUT/tizen4/wgt/author-signature.xml" "$OUT/tizen4/wgt/signature1.xml"
( cd "$OUT/tizen4/wgt" && find . -type f | sed 's|^\./||' | LC_ALL=C sort | zip -X -q -9 "$OUT/tizen4/rootprobe4.wgt" -@ )

if [ "$TIZEN4_ONLY" -eq 0 ]; then
  build_cs() {
    local project="$1" name="$2"
    echo "==> C# $name"
    "$DOTNET_BIN" build "$ROOT/$project" -c Release -o "$OUT/cs/$name" --nologo -v q
  }

  build_cs boot/samxraytv-boot.csproj boot
  build_cs proxy/samxraytv-proxy.csproj proxy
  build_cs loader/goloader.csproj loader
  build_cs payloads/SamsungTvArchiveRoot.csproj payload

  cp "$OUT/cs/boot/samxraytv-boot.dll" "$OUT/cs/boot/samxraytv-boot.runtimeconfig.json" "$OUT/tv/"
  cp "$OUT/cs/proxy/samxraytv-proxy.dll" "$OUT/cs/proxy/samxraytv-proxy.runtimeconfig.json" "$OUT/tv/"
  cp "$OUT/cs/loader/goloader.dll" "$OUT/cs/loader/goloader.runtimeconfig.json" "$OUT/tv/"
  cp "$ROOT/root/ads_hosts" "$ROOT/root/watchdog.sh" "$OUT/tv/"
  chmod 755 "$OUT/tv/watchdog.sh"

  echo "==> archive-root package"
  cp "$ROOT/root/launch.sh" "$OUT/aroot/launch.sh"
  chmod 600 "$OUT/aroot/launch.sh"
  tar --format=ustar --owner=0 --group=0 --mtime=@0 --mode=0600 \
    -czf "$OUT/aroot/pkg.tar.gz" -C "$OUT/aroot" launch.sh
  rm -f "$OUT/aroot/launch.sh"
  printf 'owner:x:0:0:owner:/home/owner:/bin/sh\n' > "$OUT/aroot/passwd"
  cp "$OUT/cs/payload/SamsungTvArchiveRoot.dll" \
    "$OUT/cs/payload/SamsungTvArchiveRoot.runtimeconfig.json" "$OUT/aroot/"
  cp "$ROOT/root/sdb_launch.sh" "$OUT/aroot/sdb_launch.sh"
  chmod 755 "$OUT/aroot/sdb_launch.sh"

  # Key stays on the machine that installs to the TV; CI builds leave pkg.tar.gz
  # unsigned and scripts/sign.sh (called by install.sh) signs it locally.
  if [ -f "$OUT/keys/private.pem" ]; then
    bash "$ROOT/scripts/sign.sh" "$OUT"
  else
    echo "==> no $OUT/keys/private.pem yet: pkg.tar.gz left unsigned (install.sh will generate the key and sign)"
  fi
  echo "==> done: $OUT/tv, $OUT/aroot and $OUT/tizen4"
else
  echo "==> done: $OUT/tv and $OUT/tizen4 (Tizen 4.0 only)"
fi
