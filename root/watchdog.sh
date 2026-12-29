#!/bin/sh
# Root supervisor for samxraytv (sourced by launch.sh through `sh -c`).
# Restarts the Go app (hosted by goloader) whenever the process disappears
# or the web panel stops answering.
H=/opt/usr/home/owner/share/samxraytv
LOG=$H/watchdog.log
WATCHDOG_PID=$H/watchdog.pid
APP_PID=$H/app.pid

export GOMEMLIMIT=450MiB
export GODEBUG=asyncpreemptoff=1

mkdir -p "$H"
cd "$H" || exit 1

log() {
  echo "$(date '+%Y-%m-%d %H:%M:%S') $*" >> "$LOG" 2>/dev/null
}

trim_log() {
  f=$1
  [ -f "$f" ] || return 0
  size=$(stat -c %s "$f" 2>/dev/null || echo 0)
  if [ "$size" -gt 5242880 ]; then
    : > "$f"
  fi
}

# After the goloader trampoline starts the Go image, the process comm is
# goloader.dll, so identify app instances by their cmdline instead.
find_app() {
  for p in /proc/[0-9]*; do
    [ -d "$p" ] || continue
    pid=${p#/proc/}
    case "$pid" in *[!0-9]*) continue ;; esac
    c=$(tr '\0' ' ' < "$p/cmdline" 2>/dev/null) || continue
    case "$c" in
      *"$H/goloader.dll"*) echo "$pid"; return 0 ;;
    esac
  done
  return 1
}

kill_stray() {
  for p in /proc/[0-9]*; do
    [ -d "$p" ] || continue
    pid=${p#/proc/}
    case "$pid" in *[!0-9]*) continue ;; esac
    c=$(tr '\0' ' ' < "$p/cmdline" 2>/dev/null) || continue
    case "$c" in
      *"$H/goloader.dll"*)
        log "killing stray goloader pid=$pid"
        kill -9 "$pid" 2>/dev/null
        ;;
    esac
  done
}

start_app() {
  trim_log "$H/daemon.out"
  trim_log "$H/xray.log"
  kill_stray
  sleep 1
  log "starting samxraytv"
  /usr/bin/dotnet "$H/goloader.dll" "$H/samxraytv" -dir "$H" -listen :18080 \
    </dev/null >>"$H/daemon.out" 2>&1 &
  echo $! > "$APP_PID"
}

health_ok() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsS --max-time 4 http://127.0.0.1:18080/api/status >/dev/null 2>&1
    return $?
  fi
  return 0
}

# Single instance: replace any previous watchdog recorded in the pidfile.
if [ -f "$WATCHDOG_PID" ]; then
  old=$(cat "$WATCHDOG_PID" 2>/dev/null)
  case "$old" in
    ''|*[!0-9]*) ;;
    *)
      if [ "$old" != "$$" ]; then
        kill -9 "$old" 2>/dev/null
      fi
      ;;
  esac
fi
echo $$ > "$WATCHDOG_PID"

log "watchdog started pid=$$"
while true; do
  pid=$(find_app 2>/dev/null || true)
  alive=0
  if [ -n "$pid" ] && health_ok; then
    alive=1
  fi
  if [ "$alive" -ne 1 ]; then
    if [ -n "$pid" ]; then
      log "app unhealthy (pid=$pid), restarting"
    else
      log "app not running, starting"
    fi
    start_app
    sleep 10
  fi
  sleep 6
done
