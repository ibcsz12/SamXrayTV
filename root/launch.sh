#!/bin/sh
# Executed as root by sdbd-tarlauncher via the archive-root package at boot.
# Mounts the ad-block hosts in the init mount namespace and starts the app
# supervisor under systemd (Restart=always), so a killed or standby-stopped
# watchdog is brought back without another PC/SDB trigger.
H=/opt/usr/home/owner/share/samxraytv
L=$H/rootboot.log
UNIT=/run/systemd/system/samxraytv-watchdog.service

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

# Stop the previous supervisor (systemd-managed and legacy setsid alike).
systemctl stop samxraytv-watchdog.service 2>/dev/null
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

# Rootfs / is read-only; /run is tmpfs and survives standby, so the unit is
# re-created from launch.sh on every boot (boot hook runs sdb_launch.sh).
cat > "$UNIT" <<EOF
[Unit]
Description=SamXrayTV watchdog
After=local-fs.target

[Service]
Type=simple
ExecStart=/bin/sh -c ". '$H/watchdog.sh'"
Restart=always
RestartSec=5
KillMode=process

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload 2>/dev/null
systemctl reset-failed samxraytv-watchdog.service 2>/dev/null
if systemctl start samxraytv-watchdog.service >>"$L" 2>&1 && systemctl is-active --quiet samxraytv-watchdog.service; then
  log "watchdog systemd unit active"
else
  # Tizen UEP refuses unsigned script files, so the watchdog is sourced through
  # `sh -c` (same mechanism the SDB shell injection uses) instead of executed.
  log "systemd unit failed, falling back to setsid"
  chmod +x "$H/watchdog.sh" 2>/dev/null
  setsid /bin/sh -c ". '$H/watchdog.sh'" </dev/null >>"$H/watchdog.log" 2>&1 &
fi
sleep 3
log "watchdog pid=$(cat "$H/watchdog.pid" 2>/dev/null)"

sleep 4
tail -5 "$H/app.log" >> "$L" 2>&1
