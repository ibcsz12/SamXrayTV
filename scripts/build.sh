#!/usr/bin/env bash
# Builds all SamXrayTV artifacts into ./build:
#   build/tv/    runtime files pushed to the TV
#   build/aroot/ archive-root payload + signed boot package
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${OUT_DIR:-$ROOT/build}"
case "$OUT" in /*) ;; *) OUT="$ROOT/$OUT" ;; esac
GO_BIN="${GO:-go}"
DOTNET_BIN="${DOTNET:-dotnet}"

need() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing required tool: $1" >&2; exit 1; }
}
need "$GO_BIN"
need "$DOTNET_BIN"
need openssl
need tar

rm -rf "$OUT/tv" "$OUT/aroot" "$OUT/cs"
mkdir -p "$OUT/tv" "$OUT/aroot" "$OUT/cs" "$OUT/keys"

echo "==> Go client (GOOS=linux GOARCH=arm GOARM=7)"
(
  cd "$ROOT/client"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 \
    "$GO_BIN" build -trimpath -ldflags="-s -w -T 0xb7001000" -o "$OUT/tv/samxraytv" .
)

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
chmod 755 "$OUT/tv/samxraytv" "$OUT/tv/watchdog.sh"

echo "==> archive-root package"
if [ ! -f "$OUT/keys/private.pem" ]; then
  openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 \
    -out "$OUT/keys/private.pem" >/dev/null 2>&1
fi
openssl pkey -in "$OUT/keys/private.pem" -pubout -out "$OUT/keys/public.pem"

cp "$ROOT/root/launch.sh" "$OUT/aroot/launch.sh"
chmod 600 "$OUT/aroot/launch.sh"
tar --format=ustar --owner=0 --group=0 --mtime=@0 --mode=0600 \
  -czf "$OUT/aroot/pkg.tar.gz" -C "$OUT/aroot" launch.sh
rm -f "$OUT/aroot/launch.sh"
openssl dgst -sha256 -sign "$OUT/keys/private.pem" \
  -out "$OUT/aroot/pkg.tar.gz.signature" "$OUT/aroot/pkg.tar.gz"
openssl dgst -sha256 -verify "$OUT/keys/public.pem" \
  -signature "$OUT/aroot/pkg.tar.gz.signature" "$OUT/aroot/pkg.tar.gz"

cp "$OUT/keys/public.pem" "$OUT/aroot/public.pem"
printf 'owner:x:0:0:owner:/home/owner:/bin/sh\n' > "$OUT/aroot/passwd"
cp "$OUT/cs/payload/SamsungTvArchiveRoot.dll" \
  "$OUT/cs/payload/SamsungTvArchiveRoot.runtimeconfig.json" "$OUT/aroot/"
cp "$ROOT/root/sdb_launch.sh" "$OUT/aroot/sdb_launch.sh"
chmod 755 "$OUT/aroot/sdb_launch.sh"

echo "==> done: $OUT/tv and $OUT/aroot"
