<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./media/samxraytv-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="./media/samxraytv-light.png">
    <img alt="SamXrayTV" src="./media/samxraytv-light.png" width="720">
  </picture>
</div>

<div align="center">

[![Go Version](https://img.shields.io/github/go-mod/go-version/ibcsz12/SamXrayTV/main?style=flat-square&label=Go)](https://go.dev)
[![License](https://img.shields.io/github/license/ibcsz12/SamXrayTV?style=flat-square&label=License&color=green)](LICENSE)
[![Go Reference](https://pkg.go.dev/badge/github.com/ibcsz12/SamXrayTV/client.svg)](https://pkg.go.dev/github.com/ibcsz12/SamXrayTV/client)

</div>

<div align="center">
  <img alt="SamXrayTV web panel" src="./media/screens/01-home.png" width="640">
  <br>
  <sub>SamXrayTV web panel — Home</sub>
</div>

# SamXrayTV

**SamXrayTV** is a lightweight, self-contained VLESS VPN client for Samsung Tizen Smart TVs. It runs [xray-core](https://github.com/XTLS/Xray-core) directly on the TV, intercepts the TV's outbound traffic with `iptables`, exposes a small responsive web panel on port `18080`, blocks ads with a hosts file, and comes back automatically after a reboot.

Root access is obtained by one of two routes, picked automatically from the TV's Tizen version:

- **Tizen 4.x** — a signed `rootprobe4` WGT service escalates to uid 0 in memory, loads the Go binary through a JavaScript ELF loader (`elfloader.js`), and a `systemd --user` unit starts it at cold boot.
- **Tizen 6.0+** — a user unit injects a command into the local SDB daemon, the public `archive-root` route runs a signed `pkg.tar.gz` payload as root, and a watchdog launches the Go binary through `goloader.dll`.
- **Tizen 5.x** — no universal public root exists; the installer prints the known research routes (`--try-tizen5` runs the 4.x probe for diagnostics only).

No PC on the network is required at runtime: everything is installed on the TV once and started from Tizen's own user session at boot.

## ✅ Tested Firmware

| Model | Year | Tizen | Status | Notes |
|-------|------|-------|--------|-------|
| `UE43NU7400` | 2018 | 4.0 | ✅ Works | `rootprobe4` WGT service (uid 0), JS ELF loader, `systemd --user` cold-boot unit, web panel and VPN verified |
| `UE43AU7170UXRU` | 2021 | 6.0 | ✅ Works | install over SDB, watchdog recovery after `kill -9` (~14 s), web panel and VPN verified |

The Tizen 6.0 route depends on the firmware still allowing `archive-root` through `sdbd-tarlauncher`; Samsung has closed it on newer firmware. If your model/firmware is not listed, run the installer — it reads `platform_version` from `sdb capability` first and reports which route applies.

## ✨ Features

- **Native VLESS client** — powered by `xray-core` (`v26.12.22`), no external app or runtime dependencies beyond the runtimes already present on Tizen.
- **Subscription support** — fetches VLESS subscription URLs (plain text or Base64 list, gzip supported), parses server metadata, traffic counters, expiry, announcements and support links. Every loaded subscription is remembered in `state.json` (`subs`) and shown in the panel with **Подключить/Обновить** and **Удалить** buttons; deleting the active subscription stops the VPN and clears its cached `meta.json`/`config.json`.
- **Multiple transports & security** — TCP (raw), WebSocket, gRPC, HTTP/2 and TLS/Reality, including `xtls-rprx-vision` flow and `leastPing` auto-selection balancer. Unsupported nodes in a mixed subscription are skipped instead of breaking the whole list.
- **Automatic best-server mode** — leave the server selection at `Auto` and xray's observatory balancer picks the lowest-latency node every 30 s.
- **Automatic root route by Tizen version** — the installer gates on `platform_version` before building, signing or pushing anything:
  - `4.x` → WGT `rootprobe4` + JS ELF loader;
  - `5.x` → research guide (no false promises);
  - `6.0+` → SDB injection + dotnet `goloader`.
- **Transparent traffic interception** — `iptables` NAT chains `SAMXRAYTV` / `SAMXRAYTV_F` redirect TV traffic to local xray inbound ports; private networks, subscription server IPs, `1.1.1.1` and split-tunnel bypass CIDRs are excluded, while ad hosts are blocked. RU-direct routing rules are not used: a direct rule on redirected traffic loops `direct → iptables REDIRECT → redirect-in` and exhausts file descriptors.
- **Ad blocking** — a curated `ads_hosts` file is bind-mounted over `/etc/hosts` in the init mount namespace.
- **Web control panel** — responsive UI on `:18080` in **Русский / English / Español** (language picker persisted in `localStorage`), styled password login page `/auth` (no browser Basic popup), HttpOnly session cookie, server list, one-tap VPN toggle, IP check, latency test, live log and a logout button.
- **Native Tizen TV app** — `tizen4/app/` builds the `samxrayapp.app` WGT: power button, subscription refresh, ping, delete, centered server list, D-pad focus navigation and Back-key exit. It talks to the local panel API on `http://127.0.0.1:18080` (CORS enabled) and is installed automatically by the installer from the latest `samxraytv-app.wgt` release asset; `--no-app` skips the app download and leaves only the web panel.
- **Live speed meter** — the Home tab shows real-time upload/download rates (bytes/s) read from the embedded xray inbound `stats` every second, plus total traffic and session uptime (`GET /api/speed`).
- **Happ-style proxy ping (default)** — the latency test sends `GET https://www.gstatic.com/generate_204` through each server's temporary xray SOCKS inbound (two attempts, best result) instead of a bare TCP dial, matching Happ's proxy latency. Results stream into the server list one by one as they finish (NDJSON), and subscription groups collapse smoothly. A plain TCP-dial mode is still available in **Settings → Ping mode**.
- **Split tunnel (bypass list)** — **Settings → Split tunnel** accepts domains and IPv4/CIDR entries. Domains are resolved to IPv4 in the app and written as `RETURN` rules at the top of the `SAMXRAYTV` NAT chain ahead of `REDIRECT`, so matched destinations leave directly while everything else stays in the VPN. The bypass list refreshes every 5 minutes while the VPN is running (domains can change IPs); config lives in `state.json`.
- **Subscription QR codes** — a **QR** button next to every saved subscription and in the add-subscription modal renders a scannable QR (`GET /api/qr?text=…`, PNG 320 px) for importing the link on a phone.
- **Tizen 4.0 WGT package** — `scripts/build.sh --tizen4` emits a ready `build/tizen4/rootprobe4.wgt` (unsigned zip; signed by the Tizen CLI installer, or re-signed by [Apps2Samsung](https://github.com/Apps2Samsung/Apps2Samsung) with the user's own Samsung/Tizen certificate). Release tags attach it as `samxraytv-vX.Y.Z-tizen4-rootprobe4.wgt` + `.sha256`; the Apps2Samsung community catalog manifest is in `packaging/apps2samsung/ibcsz12__SamXrayTV.json` (`flags: ["root"]`).
- **Survives reboots** — Tizen user systemd units start the root service on both routes (WGT service on Tizen 4.x, boot hook on Tizen 6.0+).
- **Self-healing** — root watchdog checks the web panel every 6 seconds, restarts the app on crash/hang, caps logs at 5 MiB, and tunes the Go runtime for low-memory TV environments (`GOMEMLIMIT=450MiB`, `GODEBUG=asyncpreemptoff=1`).
- **No hard-coded secrets** — all IPs, subscription URLs, keys and paths are configurable or generated locally at build time.

## 🖼 Screenshots

| Home (live speed) | Servers |
|-------------------|---------|
| ![Home](./media/screens/01-home.png) | ![Servers](./media/screens/02-servers.png) |
| **Latency test (results stream in)** | **Add subscription (with QR)** |
| ![Latency test](./media/screens/03-ping-stream.png) | ![Add subscription](./media/screens/04-add-subscription.png) |
| **Manual proxy links** | **Live log** |
| ![Manual links](./media/screens/05-add-manual.png) | ![Live log](./media/screens/06-log.png) |

## 🧭 How It Works

| Tizen | Root route | Boot persistence |
|-------|------------|------------------|
| 4.x | `rootprobe4` WGT service → in-memory `libc` `getuid` patch → `/dev/sdp_mem` scan → `elfloader.js` maps the Go ELF at `0xb7001000` | `samxraytv.service` (user unit) |
| 5.x | No universal public root; research routes only | — |
| 6.0+ | SDB package-name injection → `SamsungTvArchiveRoot.dll` → signed `pkg.tar.gz` → `goloader.dll` | `samxraytv-boot.service` (optional `samxraytv-proxy.service` for LAN SDB `:26102`) |

### Tizen 4.x route

```
TV boot
  └─ systemd --user (owner, uid 5001)
       └─ samxraytv.service
            └─ /usr/bin/node -e "eval(fs.readFileSync('.../samxray-service.js'))"
                 ├─ node -e sandbox probe → /dev/sdp_mem scan → uid 0 (in-memory libc getuid patch)
                 ├─ HTTP :18734  /diag /read /write /exec (token-protected, debug only)
                 ├─ spawns samxraytv through elfloader.js (uid 0, mapped at 0xb7001000)
                 └─ HTTP :18080  web panel + API
                      └─ xray-core + iptables NAT/FILTER SAMXRAYTV / SAMXRAYTV_F
```

1. **WGT package** — `tizen4/wgt/` holds `rootprobe4.Main` (a minimal UI page) and `rootprobe4.Service` (the Node service). The installer signs and installs it with the Tizen CLI.
2. **Escalation** — `service.js` writes a small child script into `/dev/sdp_mem`, locates `libc-2.24.so` / `getuid`, and patches its syscall stub in memory so the current process becomes uid 0. The service then loads the Go binary through `elfloader.js`, a pure-JS ELF loader that maps the static ARM binary at `0xb7001000`.
3. **Cold boot** — Tizen's TV `on-boot="true"` service attribute is unreliable on 4.0, so the installer also writes `/opt/usr/home/owner/.config/systemd/user/samxraytv.service`. The unit runs the service via `node -e "eval(require('fs').readFileSync(...))"` (Tizen's UEP blocks `node <unsigned-file>` but allows the inline eval), and `Restart=always` keeps it alive. `systemd --user` is already running with `HOME=/opt/usr/home/owner` and `XDG_RUNTIME_DIR=/run/user/5001`.
4. **Geo data** — `geoip.dat.gz` / `geosite.dat.gz` are unpacked into `/tmp/samxray-geo` and symlinked into the app directory by the service (`ensureGeo()`).
5. **Runtime** — the service also owns `:18080`, waits for the panel `/healthz`, restarts the app if it dies, and exposes token-protected `/diag`, `/read?path=`, `/write?path=` and `/exec?cmd=` on `:18734` only while `probe.debug` / `ROOTPROBE_DEBUG_SHELL=1` keeps the console enabled (closed after a normal install).

### Tizen 6.0+ route

```
TV boot
  └─ systemd user unit  samxraytv-boot.service  (owner, uid 5001)
       └─ SDB shell injection → local SDB daemon :26101
            └─ samxraytv/aroot/sdb_launch.sh
                 └─ SamsungTvArchiveRoot.dll (archive-root, uid 0)
                      └─ signed pkg.tar.gz → launch.sh (root)
                           ├─ bind-mount ads_hosts → /etc/hosts (init netns)
                           └─ watchdog.sh (root, sourced via sh -c)
                                └─ goloader.dll → samxraytv (Go, ARMv7)
                                     ├─ xray-core instance (local SOCKS/redirect inbounds)
                                     ├─ iptables NAT/FILTER chains SAMXRAYTV / SAMXRAYTV_F
                                     └─ web panel http://<TV_IP>:18080
```

1. **Boot hook** — `samxraytv-boot.dll` sets the developer IP key with `vconftool` and sends an `appinstall` command to the local SDB port `26101`.
2. **Root bootstrap** — the command sources `aroot/sdb_launch.sh`, which stages `SamsungTvArchiveRoot.dll` (public-domain payload from the open-source `samsung-tv-root` project) and runs it. The payload asks `sdbd-tarlauncher` to execute the signed `pkg.tar.gz` as root. The package signature is verified against the local `public.pem` key generated at build time.
3. **Root launch** — `launch.sh` mounts `ads_hosts`, kills stale app instances and starts the watchdog. The watchdog launches `samxraytv` through `goloader.dll`, a tiny ARMv7 ELF trampoline that maps the Go binary at `0xb7000000` and jumps to its entry point.
4. **VPN** — `samxraytv` loads `state.json` / `meta.json`, builds an xray config from the selected subscription server, starts an embedded xray instance and installs `iptables` redirect rules. When the VPN is disabled, the chains are removed cleanly.
5. **SDB proxy (optional)** — only with `--enable-sdb-proxy` / `-EnableSdbProxy` does the installer add `samxraytv-proxy.service`, which republishes the TV's local SDB port `26101` on LAN `:26102`. Without the flag no proxy unit is installed and any stale one is removed.

## 📋 Requirements

**TV**
- Samsung Tizen TV with Developer Mode enabled and SDB network access on Tizen **4.x or 6.0+** (Tizen 5.x has no universal public root).
  - Tizen 6.0+: firmware must allow the `archive-root` route and unsigned `.NET Core 3.1` assemblies; `/usr/bin/dotnet`, `vconftool`, `iptables` and `curl` are required.
  - Tizen 4.x: `/usr/bin/node` (Node 4.4+), `iptables` and `curl`; the root service is a signed WGT plus a `systemd --user` unit.

**Installing a prebuilt release (Linux)**
- `openssl`, `curl`, `tar`, `gzip`; Samsung `sdb` and the Tizen CLI (`tizen`, used for the Tizen 4.x WGT and for installing the TV app). If either is missing, the installer downloads it into `build/tools/` automatically (`sdb` 4.2.36; Tizen Studio web-cli 6.1, about 270 MB).
- Explicit paths still win: `--sdb /path/to/sdb`, `--tizen /path/to/tizen`, `--tizen-profile NAME`, or `SDB`/`TIZEN` env vars. The installer creates the local Tizen author certificate and profile in `build/keys/` on first run.
- No Go or .NET toolchain is required.

**Installing from Windows**
- PowerShell 5.1+ (built into Windows 10/11) or PowerShell 7+; native `curl.exe` and `tar.exe` (Windows 10 build 17063+ / Windows 11). OpenSSL, Go and .NET SDK are not required.
- If missing, `install.ps1` downloads `sdb.exe` and the Tizen Studio CLI into `build\tools\` automatically (`sdb` 4.2.36; web-cli 6.1, about 295 MB); the Tizen CLI is used for the Tizen 4.x WGT and the TV app. Explicit `-Sdb` / `-Tizen` paths or `$env:SDB` / `$env:TIZEN` still take priority. Gzip is done in .NET, no external tool needed.

**Build host (Linux)**
- Go **1.27+** (module uses `go 1.27` and a `xray-core` pseudo-version resolved through the Go module proxy).
- .NET SDK **8.0** with the `netcoreapp3.1` targeting pack (NuGet `microsoft.netcore.app.ref` restores automatically; build with `CheckEolTargetFramework=false`, already set in the `.csproj` files).
- `openssl`, `tar`, `base64`, `zip`, `curl`.
- Samsung `sdb` (standalone or from Tizen Studio).
- `tizen` CLI (Tizen Studio) for the Tizen 4.x WGT route and TV app packaging (`scripts/build-app.sh`).

## 🚀 Quick Start

The installer reads `platform_version` from `sdb capability` first and dispatches before any build/sign/push:

- `4.x` → `rootprobe4` WGT + JS ELF loader + `samxraytv.service` + TV app
- `5.x` → research guide printed and exit code `3` (use `--try-tizen5` / `-TryTizen5` to run the 4.x probe for diagnostics)
- `6.0+` → archive-root + `goloader` + TV app

After the panel is up, the installer downloads the signed TV app WGT from the latest release and installs it on the TV. Pass `--no-app` (`-NoApp` in PowerShell) to skip the app download and get only the web panel/runtime.

### Option A — prebuilt release (no Go / .NET needed)

Download `samxraytv-v*.tar.gz` from [Releases](https://github.com/ibcsz12/SamXrayTV/releases), unpack it and run the installer.

**Linux / macOS:**

```bash
tar -xzf samxraytv-v*.tar.gz
cd samxraytv-v*
./scripts/install.sh <TV_IP> --skip-build
```

**Windows (PowerShell):**

```powershell
tar -xzf samxraytv-v*.tar.gz
cd samxraytv-v*
powershell -ExecutionPolicy Bypass -File scripts\install.ps1 <TV_IP>
```

The archive contains the compiled `samxraytv` ARM binary, all `.dll` assemblies, the Tizen 4.0 WGT sources and prebuilt `build/tizen4/rootprobe4.wgt`, the signed TV app `build/app/SamXrayTV.wgt` with `tizen4/app` sources, root scripts and both installers (`install.sh`, `install.ps1`). On the first run the installer generates your personal certificate/key in `build/keys/`, signs the payloads and pushes everything over SDB.

**Tizen 4.0 WGT asset / [Apps2Samsung](https://github.com/Apps2Samsung/Apps2Samsung) ([apps2samsung.com](https://apps2samsung.com)).** Every release also attaches `samxraytv-vX.Y.Z-tizen4-rootprobe4.wgt` and its `.sha256` next to the tarball. The `.wgt` is an unsigned Tizen zip: the installer signs it locally with your Tizen certificate, and Apps2Samsung re-signs catalog packages with the user's own Samsung/Tizen certificate on install. To list the app in Apps2Samsung, add the repository link under **Settings → Installing → Your sources**, or submit the manifest in `packaging/apps2samsung/ibcsz12__SamXrayTV.json` to the [Apps2Samsung community packages](https://github.com/Apps2Samsung/tizen-community-packages) catalog (`flags: ["root"]` — after install set Developer Mode Host PC IP to `127.0.0.1` and restart the TV). The WGT installs the `rootprobe4` root service; the runtime (`samxraytv`, loaders, geo data) is staged on the TV by `scripts/install.sh --skip-build`.

**TV app asset.** Every release also attaches `samxraytv-app.wgt` (the signed `samxrayapp.app` WGT, also kept in the repository at `release/samxraytv-app.wgt`) and `samxraytv-app.wgt.sha256`. `scripts/install.sh` downloads it from `releases/latest/download/samxraytv-app.wgt`, verifies the checksum when available, and installs it on the TV through the Tizen CLI. Use `--no-app` / `-NoApp` to skip the app download and install; set `SAMXRAY_APP_WGT` to a local WGT path to install a custom build, or `SAMXRAY_APP_URL` to override the download URL.

On every install the installer provisions the web panel password: it prompts with hidden input (empty input = generate), or takes `PANEL_PASS` from the environment. The password is stored locally in `build/panel.pass` (chmod 600) and on the TV in `APP_DIR/panel.pass`. For Tizen 4.x a 32-hex root-probe token is generated in `build/probe.token` (or set `ROOTPROBE_TOKEN`). Optional switches: `--no-app` / `-NoApp` skips the TV app download/install and leaves only the web panel; `--enable-sdb-proxy` / `-EnableSdbProxy` installs the LAN SDB proxy on `:26102` (off by default); `--enable-debug-shell` / `-EnableDebugShell` (or `ROOTPROBE_DEBUG_SHELL=1`) keeps the Tizen 4.x root console `:18734` listening after install (closed by default; the token is still required).

`install.ps1` details:
- RSA-2048 key generation and SHA-256 PKCS#1 signing use built-in `[System.Security.Cryptography.RSA]` (`.NET`), writing `private.pem` as PKCS#1 and `public.pem` as SubjectPublicKeyInfo PEM — byte-compatible with `scripts/sign.sh` / OpenSSL.
- `sdb.exe` lookup order: `-Sdb <path>` → `$env:SDB` → `.\sdb.exe` → standard Tizen Studio path `C:\tizen-studio\tools\sdb.exe` → auto-download to `build\tools\sdb.exe`.
- `tizen.bat` lookup order: `-Tizen <path>` → `$env:TIZEN` → `.\tizen.bat` → `C:\tizen-studio\tools\ide\bin\tizen.bat` → auto-download Tizen Studio web-cli into `build\tools\tizen-studio`.
- Always calls native `curl.exe` (not the PowerShell `curl` alias) and writes generated `.sh`/`.service` files with LF line endings and UTF-8 without BOM.

### Option B — build from source

Building from source requires Linux (or WSL); Windows users should use Option A. Clone and run the installer from a machine on the same network as the TV:

```bash
git clone https://github.com/ibcsz12/SamXrayTV.git
cd SamXrayTV

# sdb must be able to see the TV (sdb connect <TV_IP>:26101 or :26102)
export SDB=/path/to/sdb
./scripts/install.sh <TV_IP>
```

If `./sdb` is already in your `PATH`, just run:

```bash
./scripts/install.sh <TV_IP>
```

Useful variants:

```bash
./scripts/install.sh <TV_IP> --skip-build          # reuse ./build (already built or unpacked from a release)
./scripts/install.sh <TV_IP> --no-app             # web panel/runtime only, skip TV app download/install
./scripts/install.sh <TV_IP> --sdb ./sdb           # explicit sdb binary
./scripts/install.sh <TV_IP> --tizen ./tizen       # explicit Tizen CLI (Tizen 4.x route)
./scripts/install.sh <TV_IP> --tizen-profile NAME  # Tizen security profile (default: samxraytv)
./scripts/install.sh <TV_IP> --try-tizen5          # Tizen 5.x: run the 4.x probe for diagnostics
./scripts/install.sh <TV_IP> --enable-sdb-proxy    # Tizen 6.0+: install LAN SDB proxy :26102 (off by default)
./scripts/install.sh <TV_IP> --enable-debug-shell  # Tizen 4.x: keep root console :18734 open (token required)
PANEL_PASS='choose-a-strong-pass' ./scripts/install.sh <TV_IP>
OUT_DIR=/tmp/samxray ./scripts/install.sh 192.168.1.50
```

What the installer does, in order:

1. Connects to the TV via `sdb` on port `26101` or `26102` and reads `platform_version` from `sdb capability`.
2. Dispatches by Tizen major version (4 / 5 / 6+).
3. For **Tizen 4.x**:
   - builds or reuses `build/tv` + `build/tizen4/wgt` (`--skip-build` reuses existing artifacts);
   - downloads `geoip.dat` / `geosite.dat` if missing and gzips them;
   - creates the local Tizen author certificate and security profile if missing, packages `rootprobe4.wgt`;
   - installs the WGT (or starts an already installed `rootprobe4.Service` on signature conflict `118012`);
   - stages bootstrap `panel.pass`, `.probe.token` and `.probe.debug` in `sdk_tools`, waits for uid 0 on `:18734` (authenticated with `X-Rootprobe-Token`), pushes `samxraytv`, `elfloader.js`, `samxray-service.js`, `samxraytv.service` and geo `.gz` files;
   - moves `panel.pass` and `probe.token` into `APP_DIR` (chmod 600), removes the staging files and, unless `--enable-debug-shell`/`ROOTPROBE_DEBUG_SHELL=1`, closes the root console by deleting `probe.debug`;
   - writes `/opt/usr/home/owner/.config/systemd/user/samxraytv.service`, links it into `default.target.wants`, `chown 5001:100`, runs `systemctl --user daemon-reload`;
   - waits for `http://<TV_IP>:18080/healthz`;
   - downloads the signed TV app WGT from the latest release and installs it on the TV (skipped with `--no-app`).
4. For **Tizen 6.0+**:
   - runs `scripts/build.sh` unless `--skip-build` is given (Go ARM + four C# projects + `pkg.tar.gz`);
   - runs `scripts/sign.sh` (generates `build/keys/private.pem` if missing, signs `pkg.tar.gz`);
   - pushes runtime files, `panel.pass`, `aroot/*`, geo data and systemd unit `samxraytv-boot.service`; the SDB proxy unit `samxraytv-proxy.service` is only installed with `--enable-sdb-proxy` (otherwise any stale unit/proxy process is removed);
   - triggers `sdb_launch.sh` through the SDB shell injection so `archive-root` runs `launch.sh` as root;
   - waits for `http://<TV_IP>:18080/healthz`;
   - downloads the signed TV app WGT from the latest release and installs it on the TV (skipped with `--no-app`).

Then open the panel in a browser:

```
http://<TV_IP>:18080
```

The browser is redirected to the styled login page `/auth`. Enter the panel password from `build/panel.pass` (or the one generated at install). A successful login sets an HttpOnly, SameSite=Lax `samxray_auth` cookie for 1 year and returns you to the page you asked for. No browser Basic prompt is shown; `curl` can still send HTTP Basic Auth (any username, e.g. `admin`) or use the cookie, and the **Выйти** button in the panel header calls `POST /auth/logout`.

Paste your VLESS subscription URL, press **Загрузить подписку** (Load subscription), pick a server (or leave **Авто**), and flip the VPN toggle. The IP check button shows the current exit address. Saved subscriptions stay in the **Сохранённые подписки** card: **Подключить/Обновить** switches or refreshes one, **Удалить** removes it (with confirmation).

> Keep `build/keys/` safe: `private.pem` signs the Tizen 6.0+ root `pkg.tar.gz`, and `tizen4-author.p12` signs the Tizen 4.x WGT. Both live only in your local `build/` directory and are never committed.

## 🔧 Building from Source

```bash
./scripts/build.sh            # full build: Go ARM + C# + archive-root + Tizen 4.0 WGT tree
./scripts/build.sh --tizen4   # Tizen 4.0 only: Go ARM + WGT copy + JS payload (no .NET needed)
./scripts/build-app.sh        # signed TV app WGT -> build/app/SamXrayTV.wgt (copy to release/samxraytv-app.wgt)
```

Environment variables:

| Variable    | Default    | Purpose                                      |
|-------------|------------|----------------------------------------------|
| `OUT_DIR`   | `./build`  | Output directory                             |
| `GO`        | `go`       | Go 1.27+ binary                              |
| `DOTNET`    | `dotnet`   | .NET 8 SDK binary (full mode only)           |

Outputs:

```
build/
├── tv/                  # push to /opt/usr/home/owner/share/samxraytv
│   ├── samxraytv        # Go ARM binary (ELF 32-bit ARM EABI5)
│   ├── elfloader.js     # Tizen 4.x JS ELF loader
│   ├── samxray-service.js # Tizen 4.x service copy (used by samxraytv.service)
│   ├── samxraytv.service  # Tizen 4.x systemd --user unit
│   ├── goloader.dll     # ELF trampoline (Tizen 6.0+)
│   ├── samxraytv-boot.dll / .runtimeconfig.json
│   ├── samxraytv-proxy.dll / .runtimeconfig.json
│   ├── watchdog.sh
│   └── ads_hosts
├── app/
│   └── SamXrayTV.wgt    # signed Tizen TV app (built by scripts/build-app.sh)
├── tizen4/
│   ├── rootprobe4.wgt   # prebuilt unsigned WGT (config.xml, icon, index.html, service.js)
│   └── wgt/             # rootprobe4 WGT source tree (config.xml, icon, service.js)
├── aroot/               # push to .../samxraytv/aroot
│   ├── pkg.tar.gz       # root boot package (contains launch.sh)
│   ├── pkg.tar.gz.signature
│   ├── public.pem
│   ├── passwd
│   ├── sdb_launch.sh
│   └── SamsungTvArchiveRoot.dll / .runtimeconfig.json
├── cs/                  # intermediate .NET build output
└── keys/                # generated certificates/keys (DO NOT COMMIT)
```

Run the Go tests:

```bash
cd client && go test ./...
```

Pushing a version tag (`git tag v1.1.2 && git push origin v1.1.2`) runs the same build in GitHub Actions and attaches `samxraytv-v1.1.2.tar.gz` plus its `.sha256`, `samxraytv-v1.1.2-tizen4-rootprobe4.wgt` plus its `.sha256`, and `samxraytv-app.wgt` plus its `.sha256`, to the GitHub Release. The archive contains `build/tv`, `build/aroot` (unsigned `pkg.tar.gz`), `build/tizen4` (with `rootprobe4.wgt`), `build/app/SamXrayTV.wgt`, `tizen4` (including `app` sources), `scripts/install.sh`, `scripts/install.ps1`, `scripts/sign.sh` and `scripts/build-app.sh`; signing keys and certificates are generated locally on the user's machine and never leave it.

## 🔒 Security

SamXrayTV can open three TCP ports on the TV. Keep all of them on the LAN — never port-forward them to the internet or expose them through a reverse proxy without your own TLS/auth layer.

| Port | Interface | What it is | Protection |
|------|-----------|------------|------------|
| `18080` | `0.0.0.0` | Web panel + JSON API | Form login at `/auth` + HttpOnly `samxray_auth` cookie (1 year, SameSite=Lax); unauthenticated page requests 303 to `/auth?next=...` (no Basic popup), `/api/*` returns `401` JSON; HTTP Basic Auth is accepted as a quiet fallback for scripts; `/healthz` is open and carries no state |
| `18734` | `0.0.0.0` (Tizen 4.x only, and only while `probe.debug` or `ROOTPROBE_DEBUG_SHELL=1` is set) | Root console `/diag`, `/read`, `/write`, `/exec` | `X-Rootprobe-Token` header (32-hex `probe.token`, chmod 600), SHA-256 constant-time compare; wrong/missing token → `403`; `/write` and `/exec` accept POST only |
| `26102` | `0.0.0.0` (Tizen 6.0+ only, off by default) | LAN SDB proxy → `127.0.0.1:26101` | SDB itself; installed only with `--enable-sdb-proxy` / `-EnableSdbProxy` |

- **Panel password** — set at install time (`PANEL_PASS` or interactive hidden prompt; empty generates a random one and prints it once). It lives in `build/panel.pass` locally and `APP_DIR/panel.pass` on the TV (chmod 600). The app reads it on every request, so changing the file rotates the password and invalidates every issued cookie. If `panel.pass` is missing or empty the panel fails closed (`401` on API, `503` on login submit).
- **Login flow** — `GET /auth` shows the self-contained dark login page (responsive, mobile-friendly). `POST /auth` compares the password in constant time, sets `samxray_auth` (HttpOnly, `SameSite=Lax`, `Max-Age=1 year`, path `/`) and redirects with `303` to the validated same-origin `next` path; a wrong password returns `401` with the form and an error message. The cookie value is an HMAC-SHA256 over the current password keyed by the random 32-byte `panel.session` secret (created on first use, chmod 600), so rotating the password or deleting `panel.session` signs out every browser. `POST /auth/logout` clears the cookie and returns to `/auth`.
- **Tizen 4.x root console** — the `:18734` listener is closed after installation. The installer only opens it temporarily while deploying (writing `probe.debug`) and removes `probe.debug` at the end; `--enable-debug-shell` (or `ROOTPROBE_DEBUG_SHELL=1`) leaves it enabled. The token is generated once into `build/probe.token` (or `ROOTPROBE_TOKEN`) and installed as `APP_DIR/probe.token` (chmod 600); `/diag` reports `api=2` and `auth=token`.
- **Tizen 6.0+ SDB proxy** — `:26102` gives anyone on the LAN unauthenticated SDB access (root shell surface), so the proxy unit is not installed unless `--enable-sdb-proxy` is passed. Re-running the installer without the flag removes the unit and stops the proxy.
- **Health endpoint** — `/healthz` (`{"ok":true}`) is the only unauthenticated route; use it for watchdog checks, never `/api/status`.

## 🖥 Usage

### Web panel

Open `http://<TV_IP>:18080`. The panel redirects to `/auth`; enter the password from `build/panel.pass` and you land back on the panel. The header has three tabs (**Home**, **Servers**, **Settings**), a language picker (Русский / English / Español), **Log**, **+ Add** and the VPN status pill with a **Выйти** (logout) button. **Home** shows the power toggle, selected server, live upload/download speed cards (bytes/s) and session uptime; **Servers** lists subscriptions with search, per-group latency test that streams results as they arrive, and a **QR** button on every saved subscription; **Settings** holds the ping mode (`proxy` by default, `tcp` optional) and the split-tunnel bypass lists.

### HTTP API

The panel talks to a small JSON API on the same port. All API responses are JSON; API POST endpoints expect `Content-Type: application/json` (the `/auth` form uses `application/x-www-form-urlencoded`).

Every route except `/auth`, `/auth/logout` and `/healthz` requires authentication: the `samxray_auth` cookie or HTTP Basic Auth (`-u admin:<password>`, username is ignored). Unauthenticated page requests get `303` to `/auth?next=...`; unauthenticated `/api/*` requests get `401` JSON without a `WWW-Authenticate` header.

| Method | Endpoint       | Body                              | Description                                         |
|--------|----------------|-----------------------------------|-----------------------------------------------------|
| GET    | `/`            | —                                 | Web panel HTML (303 to `/auth` without a session)   |
| GET    | `/auth`        | —                                 | Styled login page (`303` to `next` when already signed in) |
| POST   | `/auth`        | `password=...&next=/`             | Set `samxray_auth` cookie and redirect to a safe same-origin `next`; wrong password → `401`, missing `panel.pass` → `503` |
| POST   | `/auth/logout` | —                                 | Clear the cookie and redirect to `/auth`             |
| GET    | `/healthz`     | —                                 | `{"ok":true}`, unauthenticated health check         |
| GET    | `/api/status`  | —                                 | `enabled`, `running`, `selected`, subscription meta, server list, saved `subs`, `pingMode`, `splitEnabled`, `splitDomains`, `splitIPs`, `lastError` |
| POST   | `/api/sub`     | `{"url":"https://..."}`           | Fetch/refresh subscription (plain, Base64, gzip) and remember it in `subs` |
| POST   | `/api/manual`  | `{"links":"vless://...","name":"..."}` | Save a manual proxy-link list as a `manual://<id>` subscription |
| POST   | `/api/sub/delete` | `{"url":"https://..."}`        | Remove a saved subscription; active one stops the VPN and clears cached config |
| POST   | `/api/select`  | `{"selected":3}`                  | Select server by index; `-1` = auto (leastPing)     |
| POST   | `/api/toggle`  | `{"enabled":true}`                | Enable/disable VPN and iptables routing             |
| GET    | `/api/ip`      | —                                 | Current public IP through the active route          |
| GET    | `/api/speed`   | —                                 | Live rates in bytes/s: `running`, `up`, `down`, `upTotal`, `downTotal` |
| POST   | `/api/ping`    | `{"index":-1,"stream":true}`      | Latency probe over all servers (`index` ≥ 0 for a single one). `stream:true` returns NDJSON lines `{"i":3,"ms":124}` … `{"done":true}`; otherwise `{"pings":{...},"mode":"proxy"}` |
| POST   | `/api/pingmode`| `{"mode":"proxy"}`                | Set ping mode: `proxy` (default, Happ-style GET via SOCKS) or `tcp` (plain dial) |
| GET    | `/api/split`   | —                                 | Split tunnel config: `enabled`, `domains`, `ips`, resolved `bypass` CIDRs |
| POST   | `/api/split`   | `{"enabled":true,"domains":["youtube.com"],"ips":["203.0.113.0/24"]}` | Validate + save split tunnel, resolve domains and rebuild iptables bypass rules immediately; `400` on bad domain/IP |
| GET    | `/api/qr?text=...` | —                             | PNG QR code (320 px, Medium EC, `text` up to 2048 bytes); empty `text` → `400` |
| GET    | `/api/log`     | —                                 | Tail of the in-memory app log (`app`) and `xray.log` (`xray`) |

Examples:

```bash
PANEL_PASS=$(cat build/panel.pass)
TV=192.168.0.100

# Browser-style login: store the cookie and follow the redirect
curl -s --noproxy '*' -c /tmp/samxray.cookies -X POST \
  --data-urlencode "password=$PANEL_PASS" --data-urlencode 'next=/' \
  "http://$TV:18080/auth"
curl -s --noproxy '*' -b /tmp/samxray.cookies "http://$TV:18080/api/status" | jq

# curl / scripts: quiet HTTP Basic Auth (any username works)
curl -s --noproxy '*' -u "admin:$PANEL_PASS" "http://$TV:18080/api/status" | jq
curl -s --noproxy '*' -u "admin:$PANEL_PASS" -X POST "http://$TV:18080/api/sub" \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/subscription"}'
curl -s --noproxy '*' -u "admin:$PANEL_PASS" -X POST "http://$TV:18080/api/sub/delete" \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/subscription"}'
curl -s --noproxy '*' -u "admin:$PANEL_PASS" -X POST "http://$TV:18080/api/select" \
  -H 'Content-Type: application/json' -d '{"selected":0}'
curl -s --noproxy '*' -u "admin:$PANEL_PASS" -X POST "http://$TV:18080/api/toggle" \
  -H 'Content-Type: application/json' -d '{"enabled":true}'
curl -s --noproxy '*' -u "admin:$PANEL_PASS" -X POST "http://$TV:18080/api/split" \
  -H 'Content-Type: application/json' \
  -d '{"enabled":true,"domains":["youtube.com"],"ips":["203.0.113.0/24"]}'

# Subscription QR as PNG
curl -s --noproxy '*' -u "admin:$PANEL_PASS" --get --data-urlencode 'text=https://example.com/subscription' \
  -o sub-qr.png "http://$TV:18080/api/qr"
```

If your workstation uses an HTTP proxy, add `--noproxy '*'` to `curl` for LAN addresses.

### Tizen 4.x root service (`:18734`)

On Tizen 4.x the background service is also a small root HTTP endpoint, bound to the LAN. It is disabled after a normal install and listens only while `probe.debug` or `ROOTPROBE_DEBUG_SHELL=1` is set. Every request must carry the `X-Rootprobe-Token` header matching `build/probe.token` (installed as `APP_DIR/probe.token`); a missing or wrong token gets `403`, and there is no unauthenticated `/diag`.

| Endpoint | Description |
|----------|-------------|
| `GET /diag` | Service diagnostics: `uid`, `gid`, `root=true`, `api=2`, `auth=token`, `node`, `cwd`, `uptime`, `label`, app pid/port |
| `GET` or `POST /read?path=<abs>` | Read a file from the TV |
| `POST /write` | Write a text file: `path=<abs>&data=<text>` (query string or form body) |
| `POST /exec` | Run a command as root through `/bin/sh -c`: `cmd=<shell>` (15 s timeout, 1 MiB output cap) |

Examples:

```bash
TOKEN=$(cat build/probe.token)
curl --noproxy '*' -H "X-Rootprobe-Token: $TOKEN" http://<TV_IP>:18734/diag
curl --noproxy '*' -H "X-Rootprobe-Token: $TOKEN" \
  -X POST --data-urlencode 'cmd=df -h /opt' http://<TV_IP>:18734/exec
```

### Runtime files on the TV

Everything lives under `/opt/usr/home/owner/share/samxraytv/`:

| Path                 | Description                                                        |
|----------------------|--------------------------------------------------------------------|
| `samxraytv`          | Go ARM binary (xray-core embedded)                                 |
| `elfloader.js`       | Tizen 4.x pure-JS ELF loader (`0xb7001000`, libc hooks)            |
| `samxray-service.js` | Tizen 4.x service copy run by `samxraytv.service`                  |
| `goloader.dll`       | Tizen 6.0+ ARMv7 ELF trampoline loader                             |
| `samxraytv-boot.dll` | Tizen 6.0+ boot hook: SDB injection via local port 26101           |
| `samxraytv-proxy.dll`| Tizen 6.0+ LAN proxy `:26102 → 127.0.0.1:26101`                    |
| `watchdog.sh`        | Tizen 6.0+ root supervisor, sourced through `sh -c` (UEP blocks unsigned script exec) |
| `launch.sh`          | Tizen 6.0+ root entry point (signed inside `aroot/pkg.tar.gz`)     |
| `ads_hosts`          | Ad-block hosts file, bind-mounted over `/etc/hosts` in init netns  |
| `aroot/`             | `pkg.tar.gz`, signature, `public.pem`, payload DLL, `sdb_launch.sh`|
| `geoip.dat.gz`, `geosite.dat.gz` | Tizen 4.x compressed geo data unpacked into `/tmp/samxray-geo` |
| `geoip.dat`, `geosite.dat` | Tizen 6.0+ geo databases used by xray routing rules         |
| `panel.pass`         | Web panel password, read on every auth check (chmod 600)           |
| `panel.session`      | Random HMAC secret for `samxray_auth` cookies, generated on first login (chmod 600) |
| `probe.token`        | Tizen 4.x `X-Rootprobe-Token` secret (chmod 600)                   |
| `probe.debug`        | Tizen 4.x debug flag; while present the `:18734` console listens   |
| `state.json`         | `enabled`, `selected`, `subURL`, saved `subs[]` (url/title/updatedAt/servers), `pingMode`, `splitEnabled`, `splitDomains[]`, `splitIPs[]` |
| `meta.json`          | Cached subscription metadata and parsed servers                    |
| `config.json`        | Generated xray config                                              |
| `xray.log`           | xray error log (level `warning`; file `access: none`)              |
| `app.log`, `daemon.out`, `watchdog.log`, `rootboot.log`, `boot.log` | App, loader stdout, watchdog and root/boot hook logs |
| `app.pid`            | Tizen 4.x app PID written by the service                           |
| `watchdog.pid`       | Tizen 6.0+ root watchdog PID                                       |

### systemd user units

- **Tizen 4.x** — `samxraytv.service` (`Type=simple`, `Restart=always`, `RestartSec=5`, `WantedBy=default.target`):
  ```ini
  [Service]
  ExecStart=/usr/bin/node -e "eval(require('fs').readFileSync('/opt/usr/home/owner/share/samxraytv/samxray-service.js','utf8'))"
  ```
- **Tizen 6.0+** — `samxraytv-boot.service` (oneshot at `basic.target`; runs `samxraytv-boot.dll <TV_IP>`, which injects the archive-root launch command into the local SDB daemon) and the optional `samxraytv-proxy.service` (always-restarting TCP proxy that republishes SDB `26101` on `:26102` for LAN access; installed only with `--enable-sdb-proxy` / `-EnableSdbProxy`).

Enable/disable manually from an SDB shell:

```bash
systemctl --user status samxraytv.service                     # Tizen 4.x
systemctl --user status samxraytv-boot.service                # Tizen 6.0+
systemctl --user status samxraytv-proxy.service               # Tizen 6.0+, only if enabled
systemctl --user restart samxraytv.service
```

### Watchdog & resilience

- Checks `http://127.0.0.1:18080/healthz` every 6 seconds, with a 4-second timeout (unauthenticated health endpoint, so the supervisor needs no panel password).
- Restarts the app if the process is gone or the panel stops responding (10-second backoff).
- Kills stray loader processes before starting a new one (matched by `/proc/<pid>/cmdline`).
- Truncates `xray.log` and `daemon.out` when they exceed 5 MiB.
- Runs the Go app with `GOMEMLIMIT=450MiB` and `GODEBUG=asyncpreemptoff=1` to avoid memory spikes and async-preemption aborts on the TV's ARMv7 core.
- On Tizen 4.x the WGT service runs its own supervisor loop and restarts `samxraytv` through `elfloader.js`; logs: `/tmp/rootprobe-service.log`, `/tmp/rootprobe-escalate.log`, `/tmp/rootprobe-ready.log`.

### Subscription format & protocols

SamXrayTV accepts an HTTP(S) subscription URL or a manual list of proxy/config links pasted in **+ Добавить → Вручную** (`POST /api/manual` with `{"links": "...", "name": "..."}`; stored as a `manual://<id>` subscription in `manual-<id>.json` next to `state.json` and refreshed like any other saved subscription). The response can be:

- a Base64-encoded or plain-text list of any supported URI, one per line;
- `vless://`, `vmess://` (Base64 JSON), `trojan://`, `ss://` (SIP002 or legacy Base64), `socks5://` / `socks://` / `socks5h://` (also `socks4://`), `http://` / `https://` proxy links, with `user:pass` auth where needed;
- optionally gzip-compressed (detected from the response headers);
- with optional `Subscription-Userinfo` data (`upload=`, `download=`, `total=`, `expire=`), `profile-title`, `profile-web-page-url` and `announce` headers.

Supported stream parameters: `security` (`none`, `tls`, `reality`), `type` (`tcp`/`raw`, `ws`, `grpc`, `http`/`h2` → xhttp, `xhttp`/`splithttp`, `httpupgrade`), `flow` (`xtls-rprx-vision` for TCP), `sni`, `alpn`, `fp`, `pbk`, `sid`, `spx`, `path`, `host`, `serviceName`, `mode`, `extra` (xhttp JSON), plus protocol fields `id`/`encryption` (VLESS/VMess), `password` (Trojan/SS), `method` (SS), `user`/`pass` (SOCKS5/HTTP). The generated Xray 26 config uses the flat outbound `settings` layout (`address`/`port` directly, no legacy `vnext`/`servers`) and `xhttpSettings` for xhttp. Unsupported nodes in a mixed subscription are skipped unless selected.

Routing rules in the generated xray config:

- `geosite:category-ads-all` → `block`;
- `dns-in` → `direct` (DNS lookups), `geoip:private` → `direct`;
- all remaining TCP/UDP → selected proxy outbound, or the auto `leastPing` balancer over all servers.

> RU-direct rules (`geosite:category-ru`, `geoip:ru` → `direct`) are intentionally absent. With transparent redirect inbounds, a `direct` outbound for an intercepted destination loops back into `redirect-in` through the `SAMXRAYTV` NAT chain and exhausts file descriptors; keep the routing block to ads, private nets and DNS.

## ❓ FAQ

<details>
<summary><b>Why does the subscription request use <code>User-Agent: v2rayN/7.0</code>?</b></summary>

SamXrayTV sends a plain `v2rayN/7.0` User-Agent and no `X-HWID` / Happ headers. Panels that gate device slots on Happ headers return vendor JSON (which also burns one device slot per TV); with the plain UA the same subscription URL returns the normal Base64 `vless://` list that `client/sub.go` already parses. No device slot is consumed.
</details>

<details>
<summary><b>Why is root access needed?</b></summary>

The TV's network stack is controlled by `iptables`, and `/etc/hosts` lives in the init mount namespace. Both require uid 0.

- Tizen 6.0+: the boot hook uses the public `samsung-tv-root` archive-root technique: a `.NET` payload (public domain) asks `sdbd-tarlauncher` to execute a package signed by your locally generated key.
- Tizen 4.x: the signed `rootprobe4` WGT service escalates in memory (libc `getuid` stub patch + `/dev/sdp_mem` scan) and loads the Go binary via `elfloader.js`; a `systemd --user` unit starts it at boot.
</details>

<details>
<summary><b>How do I sign in, and how do I change the panel password?</b></summary>

Open `http://<TV_IP>:18080` in a browser: the panel redirects to `/auth`, where you enter the password. It is stored locally in `build/panel.pass` and on the TV in `APP_DIR/panel.pass` (chmod 600). To rotate it, overwrite `APP_DIR/panel.pass` on the TV (or rerun the installer with a new `PANEL_PASS`); the running app re-reads the file on every request, so all existing cookies stop working immediately. Deleting `APP_DIR/panel.session` additionally invalidates every cookie without changing the password. If `panel.pass` is missing or empty the panel stays locked (`401` on API, `503` on login submit). `curl` scripts can keep using HTTP Basic Auth: `curl -u "admin:$(cat build/panel.pass)" http://<TV_IP>:18080/api/status`.
</details>

<details>
<summary><b>Why does <code>curl</code> get <code>401</code> while the browser shows a login page?</b></summary>

Unauthenticated browser page requests are redirected with `303` to `/auth` (no `WWW-Authenticate` header, so no Basic popup), while `/api/*` returns `401` JSON. Both the session cookie and HTTP Basic Auth are accepted everywhere; for scripts use `-u "admin:$PANEL_PASS"` or replay the `samxray_auth` cookie.
</details>

<details>
<summary><b>Does everything come back after the TV reboots?</b></summary>

Yes.
- Tizen 6.0+: `samxraytv-boot.service` runs at boot, injects the launch command into the local SDB daemon, restores root through `archive-root`, mounts the ad-block hosts and starts the watchdog, which starts `samxraytv` with the saved subscription and server selection. Verified on `UE43AU7170UXRU`: after a reboot `/healthz` answered in ~46 s and the VPN came back automatically on the saved subscription and server.
- Tizen 4.x: `samxraytv.service` (`systemd --user`) starts the root service, which escalates, unpacks geo data and starts `samxraytv` through `elfloader.js`. Verified on `UE43NU7400`: `:18734` and `:18080` are up ~18 s after a cold reboot with no PC. No PC is needed.
</details>

<details>
<summary><b>Why does Tizen 4.x use a systemd unit instead of the WGT <code>on-boot="true"</code> service?</b></summary>

On the tested TV `T-MSLDEUC-1360.0` / Tizen 4.0, the WGT declares `on-boot="true" auto-restart="true"` but the service is not started by the TV's boot path (after 90 s `:18734` is still closed). Tizen's user `systemd` (`--user`, uid 5001, `XDG_RUNTIME_DIR=/run/user/5001`) starts the same service reliably, so the installer writes `samxraytv.service` into `~/.config/systemd/user/default.target.wants/`. The unit runs `node -e "eval(require('fs').readFileSync('.../samxray-service.js','utf8'))"` because UEP rejects `node <file>` (`[uep][nodejs] the file is NOT signed!!`).
</details>

<details>
<summary><b>What is the Tizen 5.x status?</b></summary>

There is no universal public root as of 2026. The 4.x WGT probe does not reach cred on Tizen 5.0: cred lives in the blocked `0x40000000–0x60000000` window, while `/dev/sdp_mem` only exposes `0x60000000–0x80000000`. The installer prints the known research routes:
- `fabge/musel-tizen-research` — pointer-borrow of a uid-0 worker's cred (`task_struct + 0x26c`) + `capset`, volatile per boot, no ready-to-run tool;
- 2019 Muse.M only (e.g. `GQ65Q70RGTXZG`, `T-MSMDEUC-1500.9`) — `Luminger/samsung-tv-usb-root` (exFAT USB exploit, AGPL-3.0).

`--try-tizen5` / `-TryTizen5` installs the same `rootprobe4` WGT for diagnostics. If the scan succeeds on your firmware the installer continues; otherwise it stops with diagnostics.
</details>

<details>
<summary><b>The Tizen 4.x root service or panel does not answer — what should I check?</b></summary>

```bash
TOKEN=$(cat build/probe.token)
curl --noproxy '*' -H "X-Rootprobe-Token: $TOKEN" http://<TV_IP>:18734/diag   # Tizen 4.x root service
curl --noproxy '*' http://<TV_IP>:18080/healthz                              # VPN panel health
```

On the TV read `/tmp/rootprobe-service.log`, `/tmp/rootprobe-escalate.log`, `/tmp/rootprobe-ready.log` and `/opt/usr/home/owner/share/samxraytv/app.log`. Start the service manually with `tizen run -p rootprobe4.Service -s <TV_IP>:26101` or `systemctl --user restart samxraytv.service`. A signature conflict on reinstall (`install failed[118012]`) means a `rootprobe4` built with another certificate is already installed — the installer starts the existing service instead.
</details>

<details>
<summary><b>Why is the watchdog launched with <code>sh -c ". watchdog.sh"</code>?</b></summary>

Tizen's UEP refuses to execute unsigned shell script files (`[uep][bash] the file is NOT signed!!`). Sourcing the script through `sh -c` works around that, the same way the SDB shell injection does. The file also sets its own pid in `watchdog.pid` so only one supervisor runs.
</details>

<details>
<summary><b>The panel does not answer at <code>http://&lt;TV_IP&gt;:18080</code> — what should I check?</b></summary>

Check the logs on the TV first (Tizen 6.0+):

```bash
cat /opt/usr/home/owner/share/samxraytv/rootboot.log
cat /opt/usr/home/owner/share/samxraytv/watchdog.log
cat /opt/usr/home/owner/share/samxraytv/app.log
```

Also make sure port `18080` is reachable on the LAN and, if you enabled the optional proxy, that `sdb connect <TV_IP>:26102` still works (`samxraytv-proxy.service`). If the boot hook did not fire, trigger the root hook manually from an SDB shell as the TV user: `. /opt/usr/home/owner/share/samxraytv/aroot/sdb_launch.sh`.
</details>

<details>
<summary><b>Why does the TV lose internet after the VPN crashes?</b></summary>

If the xray process dies unexpectedly, the `SAMXRAYTV` NAT chain can still redirect traffic to a dead local port. SamXrayTV fixes this in two ways: the watchdog restarts the app within seconds, and the app removes its iptables chains on clean disable (panel toggle off). If you are stuck from a shell, run `/opt/usr/home/owner/share/samxraytv/samxraytv -dir /opt/usr/home/owner/share/samxraytv -listen :18080` once or clear `iptables -t nat -F SAMXRAYTV`.
</details>

<details>
<summary><b>Where do the signing keys live?</b></summary>

- **Tizen 6.0+**: `build/keys/private.pem` is generated by `scripts/sign.sh` (Linux) or `scripts/install.ps1` (Windows) on first install. The TV verifies packages against the matching `aroot/public.pem`.
- **Tizen 4.x**: `build/keys/tizen4-author.p12` + `tizen4.pwd` are created via the Tizen CLI and registered as the `samxraytv` security profile; the WGT is signed with that certificate.

Everything under `build/keys/` is ignored by `.gitignore` along with `*.pem`, `*.signature`, `*.tar.gz` and `build/`. A prebuilt release archive never ships keys or signatures: your machine generates its own locally. `build/panel.pass` and `build/probe.token` are also generated locally under `build/` and never committed. Back the keys up if you plan to update the TV later.
</details>

<details>
<summary><b>Can I run the panel on another port or directory?</b></summary>

Yes. The Go binary accepts `-dir <workdir>`, `-listen <addr>` and `-no-iptables` (for debugging). The root scripts expect the standard path `/opt/usr/home/owner/share/samxraytv`; if you move the app, update `H=` in `root/launch.sh`, `root/watchdog.sh` and `APP_DIR` in `tizen4/wgt/service/service.js`, then rebuild.
</details>

<details>
<summary><b>What about xray logs filling the flash?</b></summary>

xray is configured with `"logLevel": "warning"`, `"access": "none"` and error output to `xray.log`. The watchdog also truncates `xray.log` and `daemon.out` whenever either exceeds 5 MiB, and the app itself keeps a bounded in-memory log ring for the web panel.
</details>

## 🤝 Contributing

1. Fork the repository and create a branch.
2. Keep the Go client in `client/` self-contained; run `cd client && go test ./...` before opening a PR.
3. Root scripts must be POSIX `sh` compatible and remain Tizen-safe (no executed unsigned script files). Keep `tizen4/` self-contained: `service.js` embeds `SCAN_B64`/`STUB` whose bytes are checked against `tizen4/payload/*.bin` by `scripts/build.sh`.
4. Never commit real TV IPs, subscription URLs, server addresses, signing keys or personal paths — use placeholders and environment variables.
5. If you change `root/launch.sh`, rebuild with `scripts/build.sh` so `pkg.tar.gz` is re-signed. If you change `tizen4/`, run `scripts/build.sh --tizen4` and reinstall the WGT.

## 🙏 Acknowledgements

- [XTLS/Xray-core](https://github.com/XTLS/Xray-core) — the embedded VLESS/Vision/Reality proxy core.
- [Loyalsoldier/v2ray-rules-dat](https://github.com/Loyalsoldier/v2ray-rules-dat) — `geoip.dat` / `geosite.dat` routing databases.
- The public-domain archive-root payload from the open-source `samsung-tv-root` project — the `SamsungTvArchiveRoot` C# bootstrapper bundled in `payloads/`.
- All contributors and testers who keep the Samsung Tizen VPN experience alive.

## 👨‍💻 Author & Credits

**Author:** ibcsz

**Telegram:** [@nixwaretop](https://t.me/nixwaretop)
