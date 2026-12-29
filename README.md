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

# SamXrayTV

**SamXrayTV** is a lightweight, self-contained VLESS VPN client for Samsung Tizen Smart TVs. It runs [xray-core](https://github.com/XTLS/Xray-core) directly on the TV, intercepts the TV's outbound traffic with `iptables`, exposes a small responsive web panel on port `18080`, blocks ads with a hosts file, and comes back automatically after a reboot — including a root boot hook, a signed archive-root payload and a health-checking watchdog.

No PC on the network is required at runtime: everything is installed on the TV once and started from Tizen's own user session at boot.

## ✅ Tested Firmware

Root bootstrap depends on the firmware still allowing the `archive-root` route through `sdbd-tarlauncher`; Samsung has closed it on newer firmware. The configuration below is verified end-to-end:

| Model | Year | Tizen | Status | Notes |
|-------|------|-------|--------|-------|
| `UE43AU7170UXRU` | 2021 | 6.0 | ✅ Works | install over SDB, watchdog recovery after `kill -9` (~14 s), web panel and VPN verified |

If your model/firmware is not listed, run the installer and check `rootboot.log` on the TV — an `archive-root` / `sdbd-tarlauncher` error means the firmware does not allow the root route.

## ✨ Features

- **Native VLESS client** — powered by `xray-core` (`v26.12.22`), no external app or runtime dependencies beyond the .NET runtime already present on Tizen.
- **Subscription support** — fetches VLESS subscription URLs (plain text or Base64 list, gzip supported), parses server metadata, traffic counters, expiry, announcements and support links.
- **Multiple transports & security** — TCP (raw), WebSocket, gRPC, HTTP/2 and TLS/Reality, including `xtls-rprx-vision` flow and `leastPing` auto-selection balancer.
- **Automatic best-server mode** — leave the server selection at `Auto` and xray's observatory balancer picks the lowest-latency node every 30 s.
- **Transparent traffic interception** — `iptables` NAT chains `SAMXRAYTV` / `SAMXRAYTV_F` redirect TV traffic to local xray inbound ports; private networks and Russian domains/geo-IPs go direct.
- **Ad blocking** — a curated `ads_hosts` file is bind-mounted over `/etc/hosts` in the init mount namespace.
- **Web control panel** — responsive Russian/English-friendly UI on `:18080` with server list, one-tap VPN toggle, IP check, latency test and live log.
- **Survives reboots** — Tizen user systemd units start a small boot hook that injects a command into the local SDB daemon, restores root via the public `archive-root` route, and starts the app automatically.
- **Self-healing** — root watchdog checks the web panel every 6 seconds, restarts the app on crash/hang, caps logs at 5 MiB, and tunes the Go runtime for low-memory TV environments (`GOMEMLIMIT=450MiB`, `GODEBUG=asyncpreemptoff=1`).
- **No hard-coded secrets** — all IPs, subscription URLs, keys and paths are configurable or generated locally at build time.

## 🧭 How It Works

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
5. **SDB proxy** — `samxraytv-proxy.dll` (user unit) keeps the TV's local SDB port reachable from the LAN on `:26102` so the owner can reconnect with `sdb` at any time.


## 📋 Requirements

**TV**
- Samsung Tizen TV with Developer Mode enabled and SDB network access (tested on a 2021 `UE43AU7170` Crystal UHD model; firmware must allow the archive-root route and unsigned `.NET Core 3.1` assemblies).
- Tizen's built-in `/usr/bin/dotnet` runtime, `vconftool`, `iptables` and `curl` (all standard on Tizen 6.0+ / supported firmware).
- The `aroot` route requires `sdbd-tarlauncher` with the `archive-root` capability provided by `SamsungTvArchiveRoot.dll`.

**Installing a prebuilt release (Linux)**
- `openssl`, `curl`, `tar` and Samsung `sdb` (standalone or from Tizen Studio). No Go or .NET toolchain is required.

**Installing from Windows**
- PowerShell 5.1+ (built into Windows 10/11) or PowerShell 7+; native `curl.exe` and `tar.exe` (Windows 10 build 17063+ / Windows 11); `sdb.exe` from Tizen Studio. OpenSSL, Go and .NET SDK are not required.

**Build host (Linux)**
- Go **1.27+** (module uses `go 1.27` and a `xray-core` pseudo-version resolved through the Go module proxy).
- .NET SDK **8.0** with the `netcoreapp3.1` targeting pack (NuGet `microsoft.netcore.app.ref` restores automatically; build with `CheckEolTargetFramework=false`, already set in the `.csproj` files).
- `openssl`, `tar`, `base64`, `curl`.
- Samsung `sdb` (standalone or from Tizen Studio).

## 🚀 Quick Start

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

The archive already contains the compiled `samxraytv` ARM binary, all `.dll` assemblies, root scripts and both installers (`install.sh`, `install.ps1`). On the first run the installer generates your personal `build/keys/private.pem`, signs `pkg.tar.gz` and pushes everything over SDB. On Linux only `openssl`, `curl`, `tar` and `sdb` are needed; on Windows only PowerShell with built-in .NET crypto, native `curl.exe`/`tar.exe` and `sdb.exe` — no OpenSSL, Go or .NET SDK.

`install.ps1` details:
- RSA-2048 key generation and SHA-256 PKCS#1 signing use built-in `[System.Security.Cryptography.RSA]` (`.NET`), writing `private.pem` as PKCS#1 and `public.pem` as SubjectPublicKeyInfo PEM — byte-compatible with `scripts/sign.sh` / OpenSSL.
- `sdb.exe` lookup order: `-Sdb <path>` → `$env:SDB` → `.\sdb.exe` → standard Tizen Studio path `C:\tizen-studio\tools\sdb.exe`.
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
./scripts/install.sh <TV_IP> --skip-build        # reuse ./build (already built or unpacked from a release)
./scripts/install.sh <TV_IP> --sdb ./sdb         # explicit sdb binary
OUT_DIR=/tmp/samxray ./scripts/install.sh 192.168.1.50
```

What the installer does, in order:

1. Runs `scripts/build.sh` unless `--skip-build` is given:
   - compiles the Go client for `linux/arm` (`GOARM=7`, static, entry at `0xb7001000`, stripped);
   - builds the four C# projects (`samxraytv-boot`, `samxraytv-proxy`, `goloader`, `SamsungTvArchiveRoot`) for `netcoreapp3.1`;
   - packs `root/launch.sh` into `pkg.tar.gz`.
2. Runs `scripts/sign.sh`: generates `build/keys/private.pem` (RSA-2048) if missing, derives `aroot/public.pem`, signs `pkg.tar.gz` with SHA-256 and verifies the signature.
3. Connects to the TV via `sdb` on port `26101` or `26102`.
4. Creates `/opt/usr/home/owner/share/samxraytv` and pushes the runtime files, `watchdog.sh`, `ads_hosts`, `aroot/*` and the C# assemblies.
5. Downloads `geoip.dat` and `geosite.dat` (Loyalsoldier `v2ray-rules-dat`) if they are not present locally and pushes them to the TV.
6. Writes systemd user units `samxraytv-boot.service` and `samxraytv-proxy.service` to `/opt/usr/home/owner/.config/systemd/user/` and links them into `default.target.wants`.
7. Triggers `sdb_launch.sh` through the SDB shell injection so `archive-root` runs `launch.sh` as root: mounts the ad-block hosts, starts the watchdog and the app.
8. Waits for `http://<TV_IP>:18080/api/status` and prints the current status JSON.

Then open the panel in a browser:

```
http://<TV_IP>:18080
```

Paste your VLESS subscription URL, press **Загрузить подписку** (Load subscription), pick a server (or leave **Авто**), and flip the VPN toggle. The IP check button shows the current exit address.

> Keep your private signing key (`build/keys/private.pem`) safe: anyone who has it can sign a root `pkg.tar.gz` for your TV. The key lives only in your local `build/` directory and is never committed.

## 🔧 Building from Source

```bash
./scripts/build.sh
```

Environment variables:

| Variable    | Default    | Purpose                                      |
|-------------|------------|----------------------------------------------|
| `OUT_DIR`   | `./build`  | Output directory                             |
| `GO`        | `go`       | Go 1.27+ binary                              |
| `DOTNET`    | `dotnet`   | .NET 8 SDK binary                            |

Outputs:

```
build/
├── tv/                  # push to /opt/usr/home/owner/share/samxraytv
│   ├── samxraytv        # Go ARM binary (ELF 32-bit ARM EABI5)
│   ├── goloader.dll     # ELF trampoline
│   ├── samxraytv-boot.dll / .runtimeconfig.json
│   ├── samxraytv-proxy.dll / .runtimeconfig.json
│   ├── watchdog.sh
│   └── ads_hosts
├── aroot/               # push to .../samxraytv/aroot
│   ├── pkg.tar.gz       # root boot package (contains launch.sh)
│   ├── pkg.tar.gz.signature
│   ├── public.pem
│   ├── passwd
│   ├── sdb_launch.sh
│   └── SamsungTvArchiveRoot.dll / .runtimeconfig.json
├── cs/                  # intermediate .NET build output
└── keys/                # RSA key pair generated by scripts/sign.sh (DO NOT COMMIT)
```

Run the Go tests:

```bash
cd client && go test ./...
```

Pushing a version tag (`git tag v1.0.0 && git push origin v1.0.0`) runs the same build in GitHub Actions and attaches `samxraytv-v1.0.0.tar.gz` plus its `.sha256` to the GitHub Release. The archive contains `build/tv`, `build/aroot` (unsigned `pkg.tar.gz`), `scripts/install.sh`, `scripts/install.ps1` and `scripts/sign.sh`; the signing key is generated locally on the user's machine and never leaves it.

## 🖥 Usage

### Web panel

Open `http://<TV_IP>:18080`. The page shows subscription title, expiry, traffic counters, announcement, server list with latency/type badges, a VPN toggle, an IP-check button and a live log tail.

### HTTP API

The panel talks to a small JSON API on the same port. All responses are JSON; POST endpoints expect `Content-Type: application/json`.

| Method | Endpoint       | Body                              | Description                                         |
|--------|----------------|-----------------------------------|-----------------------------------------------------|
| GET    | `/`            | —                                 | Web panel HTML                                      |
| GET    | `/api/status`  | —                                 | `enabled`, `running`, `selected`, subscription meta, server list, `lastError` |
| POST   | `/api/sub`     | `{"url":"https://..."}`           | Fetch/refresh subscription (plain, Base64, gzip)    |
| POST   | `/api/select`  | `{"selected":3}`                  | Select server by index; `-1` = auto (leastPing)     |
| POST   | `/api/toggle`  | `{"enabled":true}`                | Enable/disable VPN and iptables routing             |
| GET    | `/api/ip`      | —                                 | Current public IP through the active route          |
| GET    | `/api/log`     | —                                 | Tail of the in-memory app log                       |

Examples:

```bash
curl -s http://<TV_IP>:18080/api/status | jq
curl -s -X POST http://<TV_IP>:18080/api/sub \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/subscription"}'
curl -s -X POST http://<TV_IP>:18080/api/select -d '{"selected":0}'
curl -s -X POST http://<TV_IP>:18080/api/toggle -d '{"enabled":true}'
```

If your workstation uses an HTTP proxy, add `--noproxy '*'` to `curl` for LAN addresses.

### Runtime files on the TV

Everything lives under `/opt/usr/home/owner/share/samxraytv/`:

| Path                 | Description                                                        |
|----------------------|--------------------------------------------------------------------|
| `samxraytv`          | Go ARM binary (xray-core embedded)                                 |
| `goloader.dll`       | ARMv7 ELF trampoline loader                                        |
| `samxraytv-boot.dll` | Boot hook: SDB injection via local port 26101                      |
| `samxraytv-proxy.dll`| LAN proxy `:26102 → 127.0.0.1:26101`                               |
| `watchdog.sh`        | Root supervisor, sourced through `sh -c` (Tizen UEP blocks unsigned script exec) |
| `launch.sh`          | Root entry point (signed inside `aroot/pkg.tar.gz`)                |
| `ads_hosts`          | Ad-block hosts file, bind-mounted over `/etc/hosts` in init netns  |
| `aroot/`             | `pkg.tar.gz`, signature, `public.pem`, payload DLL, `sdb_launch.sh`|
| `state.json`         | `enabled`, `selected`, `subURL`                                    |
| `meta.json`          | Cached subscription metadata and parsed servers                    |
| `geoip.dat`, `geosite.dat` | Geo databases used by xray routing rules                     |
| `xray.log`           | xray error log (level `warning`; file `access: none`)              |
| `app.log`, `daemon.out`, `watchdog.log`, `rootboot.log` | App, goloader stdout, watchdog and root boot logs |

### systemd user units

- `samxraytv-boot.service` — oneshot at `basic.target`; runs `samxraytv-boot.dll <TV_IP>`, which injects the archive-root launch command into the local SDB daemon.
- `samxraytv-proxy.service` — always-restarting TCP proxy that republishes SDB `26101` on `:26102` for LAN access.

Enable/disable manually from an SDB shell:

```bash
systemctl --user status samxraytv-boot.service samxraytv-proxy.service
systemctl --user restart samxraytv-proxy.service
```

### Watchdog & resilience

- Checks `http://127.0.0.1:18080/api/status` every 6 seconds, with a 4-second timeout.
- Restarts `goloader.dll → samxraytv` if the process is gone or the panel stops responding (10-second backoff).
- Kills stray goloader instances before starting a new one (matched by `/proc/<pid>/cmdline`).
- Truncates `xray.log` and `daemon.out` when they exceed 5 MiB.
- Runs the Go app with `GOMEMLIMIT=450MiB` and `GODEBUG=asyncpreemptoff=1` to avoid memory spikes and async-preemption aborts on the TV's ARMv7 core.

### Subscription format & protocols

SamXrayTV expects a VLESS subscription URL. The response can be:

- a Base64-encoded list of `vless://` URIs, or a plain-text list of `vless://` URIs;
- optionally gzip-compressed (detected from the response headers);
- with optional `Subscription-Userinfo` data (`upload=`, `download=`, `total=`, `expire=`), `profile-title`, `profile-web-page-url` and `announce` headers.

Each `vless://` URI is parsed into a server entry. Supported parameters: `security` (`none`, `tls`, `reality`), `type` (`tcp`, `ws`, `grpc`, `http`), `flow` (`xtls-rprx-vision` for TCP), `sni`, `alpn`, `fp`, `pbk`, `sid`, `spx`, `path`, `host`, `serviceName`, `mode`, `encryption`.

Routing rules in the generated xray config:

- `geosite:category-ads-all` → `block`;
- `geoip:private` → `direct`;
- `geosite:category-ru`, `geoip:ru` → `direct`;
- all remaining TCP/UDP → selected proxy outbound, or the auto `leastPing` balancer over all servers.

## ❓ FAQ

<details>
<summary><b>Why does the subscription request use a "Happ" User-Agent?</b></summary>

Many VLESS subscription panels expect a Happ-compatible client (`User-Agent: Happ/4.8.17/Linux/...` and `X-Bundle-ID: su.happ.desktop.linux`) and return 403 or empty lists otherwise. SamXrayTV keeps that protocol-level handshake for compatibility; it is not tied to the Happ app in any other way.
</details>

<details>
<summary><b>Why is root access needed?</b></summary>

The TV's network stack is controlled by `iptables`, and `/etc/hosts` lives in the init mount namespace. Both require uid 0. The boot hook uses the public `samsung-tv-root` archive-root technique: a `.NET` payload (public domain) asks `sdbd-tarlauncher` to execute a package signed by your locally generated key. The payload DLL is bundled in `payloads/` and `payloads/SamsungTvArchiveRoot.cs` is unmodified apart from a header comment.
</details>

<details>
<summary><b>Does everything come back after the TV reboots?</b></summary>

Yes. `samxraytv-boot.service` runs as a Tizen user unit at boot, injects the launch command into the local SDB daemon, restores root through `archive-root`, mounts the ad-block hosts and starts the watchdog, which in turn starts `samxraytv` with the previously saved subscription and server selection. No PC is needed.
</details>

<details>
<summary><b>Why is the watchdog launched with `sh -c ". watchdog.sh"`?</b></summary>

Tizen's UEP refuses to execute unsigned shell script files (`[uep][bash] the file is NOT signed!!`). Sourcing the script through `sh -c` works around that, the same way the SDB shell injection does. The file also sets its own pid in `watchdog.pid` so only one supervisor runs.
</details>

<details>
<summary><b>The panel does not answer at `http://&lt;TV_IP&gt;:18080` — what should I check?</b></summary>

Check the logs on the TV first:

```bash
cat /opt/usr/home/owner/share/samxraytv/rootboot.log
cat /opt/usr/home/owner/share/samxraytv/watchdog.log
cat /opt/usr/home/owner/share/samxraytv/app.log
```

Also make sure port `18080` is reachable on the LAN and that `sdb connect <TV_IP>:26102` still works (the proxy unit). If the boot hook did not fire, trigger the root hook manually from an SDB shell as the TV user: `. /opt/usr/home/owner/share/samxraytv/aroot/sdb_launch.sh`.
</details>

<details>
<summary><b>Why does the TV lose internet after the VPN crashes?</b></summary>

If the xray process dies unexpectedly, the `SAMXRAYTV` NAT chain can still redirect traffic to a dead local port. SamXrayTV fixes this in two ways: the watchdog restarts the app within seconds, and the app removes its iptables chains on clean disable (panel toggle off). If you are stuck from a shell, run `/opt/usr/home/owner/share/samxraytv/samxraytv -dir /opt/usr/home/owner/share/samxraytv -listen :18080` once or clear `iptables -t nat -F SAMXRAYTV`.
</details>

<details>
<summary><b>Where does the build signing key live?</b></summary>

`build/keys/private.pem` is generated by `scripts/sign.sh` (Linux) or `scripts/install.ps1` (Windows) on first install (called automatically; after a local `scripts/build.sh` it is used when already present). It is ignored by `.gitignore` along with `*.pem`, `*.signature`, `*.tar.gz` and `build/`. A prebuilt release archive never ships a key or a signature: your machine generates its own `private.pem` and signs `pkg.tar.gz` before pushing. Back the key up if you plan to update the TV later; the TV verifies packages against the matching `aroot/public.pem`.
</details>

<details>
<summary><b>Can I run the panel on another port or directory?</b></summary>

Yes. The Go binary accepts `-dir <workdir>`, `-listen <addr>` and `-no-iptables` (for debugging). The root scripts expect the standard path `/opt/usr/home/owner/share/samxraytv`; if you move the app, update `H=` in `root/launch.sh` and `root/watchdog.sh` and rebuild the signed package.
</details>

<details>
<summary><b>What about xray logs filling the flash?</b></summary>

xray is configured with `"logLevel": "warning"`, `"access": "none"` and error output to `xray.log`. The watchdog also truncates `xray.log` and `daemon.out` whenever either exceeds 5 MiB, and the app itself keeps a bounded in-memory log ring for the web panel.
</details>

## 🤝 Contributing

1. Fork the repository and create a branch.
2. Keep the Go client in `client/` self-contained; run `cd client && go test ./...` before opening a PR.
3. Root scripts must be POSIX `sh` compatible and remain Tizen-safe (no executed unsigned script files).
4. Never commit real TV IPs, subscription URLs, server addresses, signing keys or personal paths — use placeholders and environment variables.
5. If you change `root/launch.sh`, rebuild with `scripts/build.sh` so `pkg.tar.gz` is re-signed.

## 🙏 Acknowledgements

- [XTLS/Xray-core](https://github.com/XTLS/Xray-core) — the embedded VLESS/Vision/Reality proxy core.
- [Loyalsoldier/v2ray-rules-dat](https://github.com/Loyalsoldier/v2ray-rules-dat) — `geoip.dat` / `geosite.dat` routing databases.
- The public-domain archive-root payload from the open-source `samsung-tv-root` project — the `SamsungTvArchiveRoot` C# bootstrapper bundled in `payloads/`.
- All contributors and testers who keep the Samsung Tizen VPN experience alive.

## 👨‍💻 Author & Credits

**Author:** ibcsz

**Telegram:** [@nixwaretop](https://t.me/nixwaretop)
