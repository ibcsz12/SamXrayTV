#!/bin/sh
# Executed as root by sdbd-tarlauncher via the archive-root package at boot.
# Mounts the ad-block hosts in the init mount namespace and starts the app
# supervisor, which in turn launches samxraytv through goloader.
H=/opt/usr/home/owner/share/samxraytv
L=$H/rootboot.log

log() {
  echo "$(date '+%Y-%m-%d %H:%M:%S') $*" >> "$L" 2>/dev/null
}

{
  echo "=== rootboot $(date) ==="
  id
  grep -E '^(Cap|Uid|Gid|NoNewPrivs)' /proc/self/status
  echo "label=$(cat /proc/self/attr/current 2>/dev/null)"
} >> "$L" 2>&1

if [ -f "$H/ads_hosts" ]; then
  nsenter -t 1 -m -- umount -l /etc/hosts 2>/dev/null
  if nsenter -t 1 -m -- mount --bind "$H/ads_hosts" /etc/hosts 2>>"$L"; then
    log "ads_hosts mounted (init ns)"
  else
    log "ads_hosts mount FAILED"
  fi
fi

# Stop the previous supervisor, if any.
if [ -f "$H/watchdog.pid" ]; then
  kill "$(cat "$H/watchdog.pid" 2>/dev/null)" 2>/dev/null
  rm -f "$H/watchdog.pid"
fi

# Kill every goloader-hosted app (match cmdline, not comm: after the
# trampoline boots, the process comm is goloader.dll, not dotnet).
for p in /proc/[0-9]*; do
  [ -d "$p" ] || continue
  pid=${p#/proc/}
  case "$pid" in *[!0-9]*) continue ;; esac
  c=$(tr '\0' ' ' < "$p/cmdline" 2>/dev/null) || continue
  case "$c" in
    *goloader.dll*)
      log "killing pid=$pid ($c)"
      kill -9 "$pid" 2>/dev/null
      ;;
  esac
done
rm -f "$H/app.pid" "$H/watchdog.pid"

# Tizen UEP refuses unsigned script files, so the watchdog is sourced through
# `sh -c` (same mechanism the SDB shell injection uses) instead of executed.
# It records its own pid in watchdog.pid after startup.
chmod +x "$H/watchdog.sh" 2>/dev/null
setsid /bin/sh -c ". '$H/watchdog.sh'" </dev/null >>"$H/watchdog.log" 2>&1 &
sleep 2
log "watchdog pid=$(cat "$H/watchdog.pid" 2>/dev/null)"

sleep 4
tail -5 "$H/app.log" >> "$L" 2>&1
