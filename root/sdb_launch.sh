#!/bin/sh
# Runs as the TV user (uid 5001) at boot via samxraytv-boot.
# Stages the archive-root payload with our signed package and lets it execute
# launch.sh as root.
PKG=archive-root-0123456789abcdef
A=/opt/usr/home/owner/share/samxraytv/aroot
S=/home/owner/share/tmp/sdk_tools/$PKG
O=/home/owner/share/tmp/sdk_tools/on-demand
mkdir -p "$S" "$O"
cp "$A/SamsungTvArchiveRoot.dll" "$A/SamsungTvArchiveRoot.runtimeconfig.json" "$A/public.pem" "$A/passwd" "$S/"
cp "$A/pkg.tar.gz" "$O/$PKG.tar.gz"
cp "$A/pkg.tar.gz.signature" "$O/$PKG.tar.gz.signature"
exec /usr/bin/dotnet "$S/SamsungTvArchiveRoot.dll" "$PKG"
