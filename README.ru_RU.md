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
  <img alt="Веб-панель SamXrayTV" src="./media/screens/01-home.png" width="640">
  <br>
  <sub>Веб-панель SamXrayTV — Home</sub>
</div>

# SamXrayTV

**SamXrayTV** — лёгкий автономный VLESS VPN-клиент для Samsung Tizen Smart TV. Он запускает [xray-core](https://github.com/XTLS/Xray-core) прямо на телевизоре, перехватывает исходящий трафик через `iptables`, поднимает компактную веб-панель на порту `18080`, блокирует рекламу через hosts-файл и автоматически возвращается к работе после перезагрузки.

Root-доступ получается одним из двух маршрутов, которые выбираются автоматически по версии Tizen:

- **Tizen 4.x** — подписанный WGT-сервис `rootprobe4` эскалируется до uid 0 в памяти, загружает Go-бинарник через JavaScript ELF-загрузчик (`elfloader.js`), а `systemd --user` юнит стартует его при холодной загрузке.
- **Tizen 6.0+** — пользовательский юнит инжектит команду в локальный SDB-демон, публичный маршрут `archive-root` выполняет подписанный `pkg.tar.gz` от root, а watchdog запускает Go-бинарник через `goloader.dll`.
- **Tizen 5.x** — универсального публичного root нет; установщик печатает известные исследовательские маршруты (`--try-tizen5` запускает 4.x-пробу только для диагностики).

Компьютер в сети при работе не нужен: всё ставится на ТВ один раз и стартует из пользовательской сессии Tizen при загрузке.

## ✅ Проверенные прошивки

| Модель | Год | Tizen | Статус | Примечания |
|--------|-----|-------|--------|------------|
| `UE43NU7400` | 2018 | 4.0 | ✅ Работает | WGT-сервис `rootprobe4` (uid 0), JS ELF-загрузчик, холодный автозапуск через `systemd --user`, панель и VPN проверены |
| `UE43AU7170UXRU` | 2021 | 6.0 | ✅ Работает | установка по SDB, подъём watchdog после `kill -9` (~14 с), панель и VPN проверены |

Маршрут Tizen 6.0 зависит от того, разрешает ли прошивка `archive-root` через `sdbd-tarlauncher`; на новых прошивках Samsung его закрывает. Если вашей модели/прошивки нет в списке, запустите установщик — он сначала читает `platform_version` из `sdb capability` и сообщает, какой маршрут применим.

## ✨ Возможности

- **Нативный VLESS-клиент** — на базе `xray-core` (`v26.12.22`), без внешних приложений и зависимостей, кроме уже встроенных в Tizen рантаймов.
- **Поддержка подписок** — загрузка VLESS-подписок (обычный текст или Base64, поддержка gzip), разбор метаданных, счётчиков трафика, срока действия, объявлений и ссылок поддержки. Каждая загруженная подписка запоминается в `state.json` (`subs`) и показывается в панели с кнопками **Подключить/Обновить** и **Удалить**; удаление активной подписки останавливает VPN и очищает кэш `meta.json`/`config.json`.
- **Транспорты и безопасность** — TCP (raw), WebSocket, gRPC, HTTP/2 и TLS/Reality, включая `xtls-rprx-vision` и автобалансировку `leastPing`. Неподдерживаемые узлы в смешанной подписке пропускаются, не ломая весь список.
- **Автовыбор лучшего сервера** — режим «Авто» оставляет выбор за observatory-балансировщиком xray, который каждые 30 секунд проверяет задержку узлов.
- **Автоматический выбор root-маршрута по версии Tizen** — установщик проверяет `platform_version` до сборки, подписи и пуша:
  - `4.x` → WGT `rootprobe4` + JS ELF-загрузчик;
  - `5.x` → исследовательский гайд (без ложных обещаний);
  - `6.0+` → SDB-инъекция + dotnet `goloader`.
- **Прозрачный перехват трафика** — NAT-цепочки `SAMXRAYTV` / `SAMXRAYTV_F` перенаправляют трафик ТВ на локальные порты xray; приватные сети, IP серверов подписки, `1.1.1.1` и bypass-CIDR split tunnel исключены, рекламные хосты блокируются. RU-direct правила не используются: `direct` для перехваченного трафика зацикливает `direct → iptables REDIRECT → redirect-in` и исчерпывает файловые дескрипторы.
- **Блокировка рекламы** — файл `ads_hosts` bind-монтируется поверх `/etc/hosts` в mount-namespace init-процесса.
- **Веб-панель управления** — адаптивный интерфейс на `:18080` на **русском / English / Español** (выбор языка хранится в `localStorage`): стильная страница входа `/auth` (без браузерного Basic-попапа), HttpOnly-кука сессии, список серверов, переключатель VPN, проверка IP, тест задержки, живой лог и кнопка выхода.
- **Нативное приложение для Tizen TV** — из `tizen4/app/` собирается WGT `samxrayapp.app`: кнопка включения, обновление подписки, пинг, удаление, список серверов по центру, навигация пультом и выход по кнопке «Назад». Приложение ходит в локальный API панели на `http://127.0.0.1:18080` (CORS включён) и автоматически устанавливается установщиком из свежего релизного ассета `samxraytv-app.wgt`; флаг `--no-app` пропускает скачивание приложения и оставляет только веб-панель.
- **Живой счётчик скорости** — на главной карточки «Отправлено/Получено» показывают скорость в байт/с из `stats` встроенного xray (опрос раз в секунду), а также суммарный трафик и аптайм (`GET /api/speed`).
- **Пинг через прокси как в Happ (по умолчанию)** — тест задержки делает `GET https://www.gstatic.com/generate_204` через временный SOCKS-инбаунд xray для каждого сервера (две попытки, берётся лучшая), а не голый TCP-dial. Результаты прилетают в список по мере готовности потоком (NDJSON), группы подписок плавно сворачиваются. Обычный TCP-пинг остался в **Настройки → Режим пинга**.
- **Split tunnel (список обхода)** — в **Настройки → Split tunnel** задаются домены и IPv4/CIDR. Домены резолвятся в IPv4 в приложении и пишутся `RETURN`-правилами в начало NAT-цепочки `SAMXRAYTV` перед `REDIRECT`: совпавшие направления идут напрямую, остальное — через VPN. Пока VPN запущен, список обновляется каждые 5 минут (домены могут менять IP); конфиг лежит в `state.json`.
- **QR-коды подписок** — кнопка **QR** у каждой сохранённой подписки и в модалке добавления рисует сканируемый QR (`GET /api/qr?text=…`, PNG 320 px) для переноса ссылки на телефон.
- **WGT-пакет Tizen 4.0** — `scripts/build.sh --tizen4` собирает готовый `build/tizen4/rootprobe4.wgt` (неподписанный zip; подписывается установщиком через Tizen CLI или переподписывается [Apps2Samsung](https://github.com/Apps2Samsung/Apps2Samsung) сертификатом пользователя). К тегу релиза прикрепляется `samxraytv-vX.Y.Z-tizen4-rootprobe4.wgt` + `.sha256`; манифест для каталога Apps2Samsung лежит в `packaging/apps2samsung/ibcsz12__SamXrayTV.json` (`flags: ["root"]`).
- **Переживает перезагрузки** — пользовательские systemd-юниты поднимают root-сервис на обоих маршрутах (WGT-сервис на Tizen 4.x, boot-хук на Tizen 6.0+).
- **Самовосстановление** — root-watchdog каждые 6 секунд проверяет панель, перезапускает упавшее/зависшее приложение, ограничивает логи 5 МиБ и настраивает Go под низкую память ТВ (`GOMEMLIMIT=450MiB`, `GODEBUG=asyncpreemptoff=1`).
- **Никаких захардкоженных секретов** — все IP, ссылки подписок, ключи и пути настраиваются или генерируются локально при сборке.

## 🖼 Скриншоты

| Главная (скорость) | Серверы |
|--------------------|---------|
| ![Главная](./media/screens/01-home.png) | ![Серверы](./media/screens/02-servers.png) |
| **Тест задержки (результаты потоком)** | **Добавление подписки (QR)** |
| ![Тест задержки](./media/screens/03-ping-stream.png) | ![Добавление подписки](./media/screens/04-add-subscription.png) |
| **Ручные ссылки** | **Живой лог** |
| ![Ручные ссылки](./media/screens/05-add-manual.png) | ![Живой лог](./media/screens/06-log.png) |

## 🧭 Как это работает

| Tizen | Root-маршрут | Автозапуск |
|-------|--------------|------------|
| 4.x | WGT-сервис `rootprobe4` → патч `getuid` в `libc` в памяти → скан `/dev/sdp_mem` → `elfloader.js` маппит Go-ELF по `0xb7001000` | `samxraytv.service` (user unit) |
| 5.x | Универсального публичного root нет; только исследовательские маршруты | — |
| 6.0+ | SDB-инъекция имени пакета → `SamsungTvArchiveRoot.dll` → подписанный `pkg.tar.gz` → `goloader.dll` | `samxraytv-boot.service` (опционально `samxraytv-proxy.service` для LAN SDB `:26102`) |

### Маршрут Tizen 4.x

```
Загрузка ТВ
  └─ systemd --user (owner, uid 5001)
       └─ samxraytv.service
            └─ /usr/bin/node -e "eval(fs.readFileSync('.../samxray-service.js'))"
                 ├─ node -e sandbox probe → скан /dev/sdp_mem → uid 0 (патч getuid в libc)
                 ├─ HTTP :18734  /diag /read /write /exec (токен-защита, только debug)
                 ├─ запускает samxraytv через elfloader.js (uid 0, маппинг 0xb7001000)
                 └─ HTTP :18080  веб-панель + API
                      └─ xray-core + iptables NAT/FILTER SAMXRAYTV / SAMXRAYTV_F
```

1. **WGT-пакет** — `tizen4/wgt/` содержит `rootprobe4.Main` (минимальная UI-страница) и `rootprobe4.Service` (Node-сервис). Установщик подписывает и ставит его через Tizen CLI.
2. **Эскалация** — `service.js` пишет маленький дочерний скрипт в `/dev/sdp_mem`, находит `libc-2.24.so` / `getuid` и патчит его syscall-стаб в памяти, после чего процесс становится uid 0. Затем сервис загружает Go-бинарник через `elfloader.js` — чистый JS ELF-загрузчик, который маппит статический ARM-бинарь по `0xb7001000`.
3. **Холодная загрузка** — атрибут Tizen `on-boot="true"` на 4.0 ненадёжен, поэтому установщик пишет `/opt/usr/home/owner/.config/systemd/user/samxraytv.service`. Юнит запускает сервис через `node -e "eval(require('fs').readFileSync(...))"` (UEP режет `node <неподписанный-файл>`, но пропускает inline eval), а `Restart=always` держит его живым. `systemd --user` уже работает с `HOME=/opt/usr/home/owner` и `XDG_RUNTIME_DIR=/run/user/5001`.
4. **Geo-данные** — `geoip.dat.gz` / `geosite.dat.gz` распаковываются в `/tmp/samxray-geo` и симлинкуются в каталог приложения (`ensureGeo()`).
5. **Рантайм** — сервис также держит `:18080`, ждёт `/healthz` панели, перезапускает приложение при падении и отдаёт защищённые токеном `/diag`, `/read?path=`, `/write?path=` и `/exec?cmd=` на `:18734` только пока включён `probe.debug` / `ROOTPROBE_DEBUG_SHELL=1` (после обычной установки консоль закрыта).

### Маршрут Tizen 6.0+

```
Загрузка ТВ
  └─ systemd user unit samxraytv-boot.service (owner, uid 5001)
       └─ SDB-инъекция → локальный SDB-демон :26101
            └─ samxraytv/aroot/sdb_launch.sh
                 └─ SamsungTvArchiveRoot.dll (archive-root, uid 0)
                      └─ подписанный pkg.tar.gz → launch.sh (root)
                           ├─ bind-mount ads_hosts → /etc/hosts (init netns)
                           └─ watchdog.sh (root, через sh -c)
                                └─ goloader.dll → samxraytv (Go, ARMv7)
                                     ├─ xray-core (локальные SOCKS/redirect inbounds)
                                     ├─ iptables NAT/FILTER SAMXRAYTV / SAMXRAYTV_F
                                     └─ веб-панель http://<TV_IP>:18080
```

1. **Boot-хук** — `samxraytv-boot.dll` прописывает developer IP через `vconftool` и отправляет `appinstall`-команду в локальный SDB-порт `26101`.
2. **Root-бутстрап** — команда сорсит `aroot/sdb_launch.sh`, который раскладывает `SamsungTvArchiveRoot.dll` (публичный payload из открытого проекта `samsung-tv-root`) и запускает его. Payload просит `sdbd-tarlauncher` выполнить подписанный `pkg.tar.gz` от root. Подпись проверяется локальным `public.pem`, сгенерированным при сборке.
3. **Root-запуск** — `launch.sh` монтирует `ads_hosts`, убивает старые экземпляры и запускает watchdog. Watchdog запускает `samxraytv` через `goloader.dll` — маленький ARMv7 ELF-трамплин, который маппит Go-бинарник по `0xb7000000` и прыгает на его entry point.
4. **VPN** — `samxraytv` читает `state.json` / `meta.json`, собирает конфиг xray из выбранного сервера подписки, запускает встроенный xray и ставит правила `iptables`. При отключении VPN цепочки аккуратно снимаются.
5. **SDB-прокси (опционально)** — только с `--enable-sdb-proxy` / `-EnableSdbProxy` установщик добавляет `samxraytv-proxy.service`, который публикует локальный SDB-порт ТВ `26101` в LAN на `:26102`. Без флага юнит прокси не ставится, а устаревший удаляется.

## 📋 Требования

**Телевизор**
- Samsung Tizen TV с включённым Developer Mode и доступом к SDB по сети на Tizen **4.x или 6.0+** (на Tizen 5.x универсального публичного root нет).
  - Tizen 6.0+: прошивка должна допускать маршрут `archive-root` и неподписанные `.NET Core 3.1` сборки; нужны `/usr/bin/dotnet`, `vconftool`, `iptables` и `curl`.
  - Tizen 4.x: `/usr/bin/node` (Node 4.4+), `iptables` и `curl`; root-сервис — это подписанный WGT плюс `systemd --user` юнит.

**Установка готового релиза (Linux)**
- `openssl`, `curl`, `tar`, `gzip`; Samsung `sdb` и Tizen CLI (`tizen`, используется для WGT Tizen 4.x и установки TV-приложения). Если чего-то нет, установщик сам скачает это в `build/tools/` (`sdb` 4.2.36; Tizen Studio web-cli 6.1, около 270 МБ).
- Явные пути всё равно приоритетны: `--sdb /path/to/sdb`, `--tizen /path/to/tizen`, `--tizen-profile NAME` или переменные `SDB`/`TIZEN`. Сертификат автора и профиль Tizen установщик создаёт в `build/keys/` при первом запуске.
- Go и .NET не нужны.

**Установка из Windows**
- PowerShell 5.1+ (встроен в Windows 10/11) или PowerShell 7+; нативные `curl.exe` и `tar.exe` (Windows 10 сборки 17063+ / Windows 11). OpenSSL, Go и .NET SDK не нужны.
- Если нет `sdb.exe` или Tizen Studio CLI, `install.ps1` сам скачает их в `build\tools\` (`sdb` 4.2.36; web-cli 6.1, около 295 МБ); Tizen CLI используется для WGT Tizen 4.x и TV-приложения. Явные `-Sdb` / `-Tizen` или `$env:SDB` / `$env:TIZEN` всё равно приоритетны. Gzip делается в .NET, внешний инструмент не нужен.

**Машина для сборки (Linux)**
- Go **1.27+** (модуль использует `go 1.27` и псевдоверсию `xray-core` через Go module proxy).
- .NET SDK **8.0** с targeting pack `netcoreapp3.1` (NuGet `microsoft.netcore.app.ref` подтянется автоматически; сборка с `CheckEolTargetFramework=false` уже выставлена в `.csproj`).
- `openssl`, `tar`, `base64`, `zip`, `curl`.
- Samsung `sdb` (отдельно или из Tizen Studio).
- `tizen` CLI (Tizen Studio) — для WGT-маршрута Tizen 4.x и сборки TV-приложения (`scripts/build-app.sh`).

## 🚀 Быстрый старт

Установщик сначала читает `platform_version` из `sdb capability` и выбирает ветку до сборки/подписи/пуша:

- `4.x` → WGT `rootprobe4` + JS ELF-загрузчик + `samxraytv.service` + TV-приложение
- `5.x` → печатает исследовательский гайд и выходит с кодом `3` (`--try-tizen5` / `-TryTizen5` запускает 4.x-пробу для диагностики)
- `6.0+` → archive-root + `goloader` + TV-приложение

После подъёма панели установщик скачивает подписанный WGT TV-приложения из свежего релиза и ставит его на ТВ. Флаг `--no-app` (`-NoApp` в PowerShell) пропускает скачивание приложения и оставляет только веб-панель/рантайм.

### Вариант A — готовый релиз (Go / .NET не нужны)

Скачайте `samxraytv-v*.tar.gz` из [Releases](https://github.com/ibcsz12/SamXrayTV/releases), распакуйте и запустите установщик.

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

В архиве уже лежат собранный ARM-бинарь `samxraytv`, все `.dll`-сборки, исходники Tizen 4.0 WGT и готовый `build/tizen4/rootprobe4.wgt`, подписанное TV-приложение `build/app/SamXrayTV.wgt` с исходниками `tizen4/app`, root-скрипты и оба установщика (`install.sh`, `install.ps1`). При первом запуске установщик генерирует личный сертификат/ключ в `build/keys/`, подписывает payload'ы и заливает всё по SDB.

**WGT-ассет Tizen 4.0 / [Apps2Samsung](https://github.com/Apps2Samsung/Apps2Samsung) ([apps2samsung.com](https://apps2samsung.com)).** К каждому релизу дополнительно прикрепляется `samxraytv-vX.Y.Z-tizen4-rootprobe4.wgt` и его `.sha256`. `.wgt` — это неподписанный Tizen-zip: установщик подписывает его локально вашим сертификатом Tizen, а Apps2Samsung переподписывает пакеты каталога сертификатом пользователя при установке. Чтобы добавить приложение в Apps2Samsung, укажите ссылку на репозиторий в **Settings → Installing → Your sources** или отправьте манифест `packaging/apps2samsung/ibcsz12__SamXrayTV.json` в каталог [Apps2Samsung community packages](https://github.com/Apps2Samsung/tizen-community-packages) (`flags: ["root"]` — после установки выставьте Developer Mode Host PC IP в `127.0.0.1` и перезагрузите ТВ). WGT ставит root-сервис `rootprobe4`; рантайм (`samxraytv`, загрузчики, geo-данные) на ТВ раскладывает `scripts/install.sh --skip-build`.

**Ассет TV-приложения.** К каждому релизу также прикрепляются `samxraytv-app.wgt` (подписанный WGT `samxrayapp.app`, он же хранится в репозитории в `release/samxraytv-app.wgt`) и `samxraytv-app.wgt.sha256`. `scripts/install.sh` скачивает его с `releases/latest/download/samxraytv-app.wgt`, при наличии проверяет контрольную сумму и ставит на ТВ через Tizen CLI. Флаг `--no-app` / `-NoApp` пропускает скачивание и установку приложения; `SAMXRAY_APP_WGT` задаёт локальный путь к WGT для кастомной сборки, `SAMXRAY_APP_URL` переопределяет URL скачивания.

При каждой установке установщик задаёт пароль веб-панели: спрашивает скрытым вводом (пустой ввод = сгенерировать) или берёт `PANEL_PASS` из окружения. Пароль хранится локально в `build/panel.pass` (chmod 600) и на ТВ в `APP_DIR/panel.pass`. Для Tizen 4.x генерируется 32-hex токен root-зонда в `build/probe.token` (или задайте `ROOTPROBE_TOKEN`). Опциональные флаги: `--no-app` / `-NoApp` пропускает скачивание и установку TV-приложения, оставляя только веб-панель; `--enable-sdb-proxy` / `-EnableSdbProxy` ставит LAN SDB-прокси на `:26102` (по умолчанию выключен); `--enable-debug-shell` / `-EnableDebugShell` (или `ROOTPROBE_DEBUG_SHELL=1`) оставляет root-консоль Tizen 4.x `:18734` слушающей после установки (по умолчанию закрыта; токен всё равно требуется).

Особенности `install.ps1`:
- Генерация ключа RSA-2048 и подпись SHA-256 PKCS#1 — через встроенный `[System.Security.Cryptography.RSA]` (`.NET`): `private.pem` в PKCS#1, `public.pem` в SubjectPublicKeyInfo PEM — побайтово совместимо с `scripts/sign.sh` / OpenSSL.
- Поиск `sdb.exe`: `-Sdb <path>` → `$env:SDB` → `.\sdb.exe` → стандартный путь Tizen Studio `C:\tizen-studio\tools\sdb.exe` → автоскачивание в `build\tools\sdb.exe`.
- Поиск `tizen.bat`: `-Tizen <path>` → `$env:TIZEN` → `.\tizen.bat` → `C:\tizen-studio\tools\ide\bin\tizen.bat` → автоскачивание Tizen Studio web-cli в `build\tools\tizen-studio`.
- Всегда вызывает нативный `curl.exe` (а не алиас PowerShell `curl`) и пишет сгенерированные `.sh`/`.service` с переводами строк LF и UTF-8 без BOM.

### Вариант B — сборка из исходников

Для сборки из исходников нужен Linux (или WSL); пользователям Windows — Вариант A. Клонируйте репозиторий и запустите установщик с машины в той же сети, что и ТВ:

```bash
git clone https://github.com/ibcsz12/SamXrayTV.git
cd SamXrayTV

# sdb должен видеть ТВ (sdb connect <TV_IP>:26101 или :26102)
export SDB=/path/to/sdb
./scripts/install.sh <TV_IP>
```

Если `sdb` уже в `PATH`:

```bash
./scripts/install.sh <TV_IP>
```

Полезные варианты:

```bash
./scripts/install.sh <TV_IP> --skip-build          # использовать ./build (собранный или из релиза)
./scripts/install.sh <TV_IP> --no-app             # только веб-панель/рантайм, без скачивания/установки TV-приложения
./scripts/install.sh <TV_IP> --sdb ./sdb           # указать путь к sdb
./scripts/install.sh <TV_IP> --tizen ./tizen       # указать Tizen CLI (маршрут Tizen 4.x)
./scripts/install.sh <TV_IP> --tizen-profile NAME  # security-профиль Tizen (по умолчанию samxraytv)
./scripts/install.sh <TV_IP> --try-tizen5          # Tizen 5.x: запустить 4.x-пробу для диагностики
./scripts/install.sh <TV_IP> --enable-sdb-proxy    # Tizen 6.0+: поставить LAN SDB-прокси :26102 (по умолчанию выкл.)
./scripts/install.sh <TV_IP> --enable-debug-shell  # Tizen 4.x: оставить root-консоль :18734 (нужен токен)
PANEL_PASS='choose-a-strong-pass' ./scripts/install.sh <TV_IP>
OUT_DIR=/tmp/samxray ./scripts/install.sh 192.168.1.50
```

Что делает установщик по шагам:

1. Подключается к ТВ по `sdb` через порт `26101` или `26102` и читает `platform_version` из `sdb capability`.
2. Выбирает ветку по мажорной версии Tizen (4 / 5 / 6+).
3. Для **Tizen 4.x**:
   - собирает или переиспользует `build/tv` + `build/tizen4/wgt` (`--skip-build` берёт готовые артефакты);
   - скачивает `geoip.dat` / `geosite.dat`, если их нет, и жмёт gzip;
   - создаёт локальный сертификат автора Tizen и security-профиль, если их нет, пакует `rootprobe4.wgt`;
   - ставит WGT (или запускает уже установленный `rootprobe4.Service` при конфликте подписи `118012`);
   - кладёт bootstrap `panel.pass`, `.probe.token` и `.probe.debug` в `sdk_tools`, ждёт uid 0 на `:18734` (авторизация через `X-Rootprobe-Token`), заливает `samxraytv`, `elfloader.js`, `samxray-service.js`, `samxraytv.service` и geo `.gz`;
   - переносит `panel.pass` и `probe.token` в `APP_DIR` (chmod 600), удаляет staging-файлы и, если не задан `--enable-debug-shell`/`ROOTPROBE_DEBUG_SHELL=1`, закрывает root-консоль, удаляя `probe.debug`;
   - пишет `/opt/usr/home/owner/.config/systemd/user/samxraytv.service`, линкует в `default.target.wants`, делает `chown 5001:100`, запускает `systemctl --user daemon-reload`;
   - ждёт `http://<TV_IP>:18080/healthz`;
   - скачивает подписанный WGT TV-приложения из свежего релиза и ставит его на ТВ (пропускается с `--no-app`).
4. Для **Tizen 6.0+**:
   - запускает `scripts/build.sh`, если не указан `--skip-build` (Go ARM + четыре C#-проекта + `pkg.tar.gz`);
   - запускает `scripts/sign.sh` (генерирует `build/keys/private.pem`, если его нет, подписывает `pkg.tar.gz`);
   - заливает рантайм-файлы, `panel.pass`, `aroot/*`, geo-данные и systemd-юнит `samxraytv-boot.service`; юнит SDB-прокси `samxraytv-proxy.service` ставится только с `--enable-sdb-proxy` (иначе устаревший юнит/процесс прокси удаляется);
   - дёргает `sdb_launch.sh` через SDB-инъекцию: `archive-root` выполняет `launch.sh` от root;
   - ждёт `http://<TV_IP>:18080/healthz`;
   - скачивает подписанный WGT TV-приложения из свежего релиза и ставит его на ТВ (пропускается с `--no-app`).

Затем откройте панель в браузере:

```
http://<TV_IP>:18080
```

Браузер перенаправит на стильную страницу входа `/auth`. Введите пароль панели из `build/panel.pass` (или сгенерированный при установке). Успешный вход ставит HttpOnly-куку `samxray_auth` с SameSite=Lax на 1 год и возвращает на запрошенную страницу. Браузерный Basic-попап не показывается; `curl` по-прежнему может слать HTTP Basic Auth (логин любой, например `admin`) или использовать куку, а кнопка **«Выйти»** в шапке панели вызывает `POST /auth/logout`.

Вставьте ссылку VLESS-подписки, нажмите **«Загрузить подписку»**, выберите сервер (или оставьте «Авто») и включите VPN. Кнопка проверки IP покажет текущий адрес выхода. Сохранённые подписки остаются в карточке **«Сохранённые подписки»**: **Подключить/Обновить** переключает или обновляет подписку, **Удалить** удаляет её (с подтверждением).

> Берегите `build/keys/`: `private.pem` подписывает root-`pkg.tar.gz` для Tizen 6.0+, а `tizen4-author.p12` подписывает WGT для Tizen 4.x. Оба лежат только в локальной папке `build/` и не попадают в git.

## 🔧 Сборка из исходников

```bash
./scripts/build.sh            # полная сборка: Go ARM + C# + archive-root + дерево Tizen 4.0 WGT
./scripts/build.sh --tizen4   # только Tizen 4.0: Go ARM + копия WGT + JS payload (без .NET)
./scripts/build-app.sh        # подписанный WGT TV-приложения -> build/app/SamXrayTV.wgt (копировать в release/samxraytv-app.wgt)
```

Переменные окружения:

| Переменная  | По умолчанию | Назначение                                   |
|-------------|--------------|----------------------------------------------|
| `OUT_DIR`   | `./build`    | Каталог сборки                               |
| `GO`        | `go`         | Бинарь Go 1.27+                              |
| `DOTNET`    | `dotnet`     | .NET 8 SDK (только полный режим)             |

Результат:

```
build/
├── tv/                  # заливается в /opt/usr/home/owner/share/samxraytv
│   ├── samxraytv        # Go ARM-бинарь (ELF 32-bit ARM EABI5)
│   ├── elfloader.js     # Tizen 4.x JS ELF-загрузчик
│   ├── samxray-service.js # копия сервиса Tizen 4.x (для samxraytv.service)
│   ├── samxraytv.service  # Tizen 4.x systemd --user юнит
│   ├── goloader.dll     # ELF-трамплин (Tizen 6.0+)
│   ├── samxraytv-boot.dll / .runtimeconfig.json
│   ├── samxraytv-proxy.dll / .runtimeconfig.json
│   ├── watchdog.sh
│   └── ads_hosts
├── app/
│   └── SamXrayTV.wgt    # подписанное TV-приложение Tizen (собирается scripts/build-app.sh)
├── tizen4/
│   ├── rootprobe4.wgt   # готовый неподписанный WGT (config.xml, icon, index.html, service.js)
│   └── wgt/             # исходники WGT rootprobe4 (config.xml, icon, service.js)
├── aroot/               # заливается в .../samxraytv/aroot
│   ├── pkg.tar.gz       # root-пакет (внутри launch.sh)
│   ├── pkg.tar.gz.signature
│   ├── public.pem
│   ├── passwd
│   ├── sdb_launch.sh
│   └── SamsungTvArchiveRoot.dll / .runtimeconfig.json
├── cs/                  # промежуточный вывод .NET
└── keys/                # сгенерированные сертификаты/ключи (НЕ КОММИТИТЬ)
```

Тесты:

```bash
cd client && go test ./...
```

Пуш тега версии (`git tag v1.1.2 && git push origin v1.1.2`) запускает ту же сборку в GitHub Actions и прикрепляет к GitHub Release архив `samxraytv-v1.1.2.tar.gz` с `.sha256`, `samxraytv-v1.1.2-tizen4-rootprobe4.wgt` с `.sha256` и `samxraytv-app.wgt` с `.sha256`. В архиве `build/tv`, `build/aroot` (неподписанный `pkg.tar.gz`), `build/tizen4` (с `rootprobe4.wgt`), `build/app/SamXrayTV.wgt`, `tizen4` (включая исходники `app`), `scripts/install.sh`, `scripts/install.ps1`, `scripts/sign.sh` и `scripts/build-app.sh`; ключи и сертификаты генерируются локально на машине пользователя и никуда не уходят.

## 🔒 Безопасность

SamXrayTV может открывать на ТВ три TCP-порта. Держите все в LAN — не пробрасывайте наружу и не выставляйте через reverse proxy без собственного TLS/auth.

| Порт | Интерфейс | Что это | Защита |
|------|-----------|---------|--------|
| `18080` | `0.0.0.0` | Веб-панель + JSON API | Форма входа `/auth` + HttpOnly-кука `samxray_auth` (1 год, SameSite=Lax); неавторизованные запросы страниц получают `303` на `/auth?next=...` (без Basic-попапа), `/api/*` возвращает `401` JSON; HTTP Basic Auth принимается как тихий fallback для скриптов; `/healthz` открыт и не несёт состояния |
| `18734` | `0.0.0.0` (только Tizen 4.x и только пока задан `probe.debug` или `ROOTPROBE_DEBUG_SHELL=1`) | Root-консоль `/diag`, `/read`, `/write`, `/exec` | Заголовок `X-Rootprobe-Token` (32-hex `probe.token`, chmod 600), сравнение через SHA-256 constant-time; неверный/отсутствующий токен → `403`; `/write` и `/exec` только POST |
| `26102` | `0.0.0.0` (только Tizen 6.0+, по умолчанию выключен) | LAN SDB-прокси → `127.0.0.1:26101` | SDB сам по себе; ставится только с `--enable-sdb-proxy` / `-EnableSdbProxy` |

- **Пароль панели** — задаётся при установке (`PANEL_PASS` или скрытый интерактивный ввод; пустой ввод генерирует случайный и печатает его один раз). Хранится в `build/panel.pass` локально и в `APP_DIR/panel.pass` на ТВ (chmod 600). Приложение читает его на каждый запрос, поэтому смена файла ротирует пароль и инвалидирует все выданные куки. Если `panel.pass` отсутствует или пуст — панель закрыта (`401` на API, `503` при отправке формы входа).
- **Поток входа** — `GET /auth` показывает самодостаточную тёмную страницу входа (адаптивная, под телефон). `POST /auth` сравнивает пароль в постоянном времени, ставит `samxray_auth` (HttpOnly, `SameSite=Lax`, `Max-Age=1 год`, path `/`) и отдаёт `303` на проверенный same-origin `next`; неверный пароль возвращает `401` с формой и сообщением об ошибке. Значение куки — HMAC-SHA256 по текущему паролю с ключом из случайного 32-байтного секрета `panel.session` (создаётся при первом использовании, chmod 600), поэтому смена пароля или удаление `panel.session` разлогинивает все браузеры. `POST /auth/logout` очищает куку и возвращает на `/auth`.
- **Root-консоль Tizen 4.x** — слушатель `:18734` после установки закрыт. Установщик открывает его только временно на время деплоя (пишет `probe.debug`) и в конце удаляет `probe.debug`; `--enable-debug-shell` (или `ROOTPROBE_DEBUG_SHELL=1`) оставляет порт открытым. Токен один раз генерируется в `build/probe.token` (или `ROOTPROBE_TOKEN`) и ставится как `APP_DIR/probe.token` (chmod 600); `/diag` сообщает `api=2` и `auth=token`.
- **SDB-прокси Tizen 6.0+** — `:26102` даёт любому в LAN неавторизованный SDB-доступ (root-шелл), поэтому юнит прокси не ставится без `--enable-sdb-proxy`. Повторный запуск установщика без флага удаляет юнит и останавливает прокси.
- **Health-эндпоинт** — `/healthz` (`{"ok":true}`) — единственный маршрут без авторизации; используйте его для watchdog-проверок, а не `/api/status`.

## 🖥 Использование

### Веб-панель

Откройте `http://<TV_IP>:18080`. Панель перенаправит на `/auth`; введите пароль из `build/panel.pass` и вернётесь на панель. В шапке три вкладки (**Home**, **Servers**, **Settings**), выбор языка (Русский / English / Español), **Log**, **+ Add** и статус VPN с кнопкой **«Выйти»**. **Home** — переключатель питания, выбранный сервер, живые карточки скорости отправки/получения (байт/с) и время работы; **Servers** — подписки с поиском, групповой тест задержки с потоковой выдачей результатов и кнопка **QR** у каждой сохранённой подписки; **Settings** — режим пинга (`proxy` по умолчанию, `tcp` опционально) и списки обхода split tunnel.

### HTTP API

Панель общается с JSON API на том же порту. Все ответы API — JSON; POST-эндпоинты API ждут `Content-Type: application/json` (форма `/auth` использует `application/x-www-form-urlencoded`).

Все маршруты, кроме `/auth`, `/auth/logout` и `/healthz`, требуют авторизации: кука `samxray_auth` или HTTP Basic Auth (`-u admin:<пароль>`, логин игнорируется). Неавторизованные запросы страниц получают `303` на `/auth?next=...`; неавторизованные запросы `/api/*` получают `401` JSON без заголовка `WWW-Authenticate`.

| Метод | Эндпоинт      | Тело                              | Описание                                             |
|-------|---------------|-----------------------------------|------------------------------------------------------|
| GET   | `/`           | —                                 | HTML веб-панели (`303` на `/auth` без сессии)        |
| GET   | `/auth`       | —                                 | Стильная страница входа (`303` на `next`, если уже вошли) |
| POST  | `/auth`       | `password=...&next=/`             | Ставит куку `samxray_auth` и редиректит на безопасный same-origin `next`; неверный пароль → `401`, нет `panel.pass` → `503` |
| POST  | `/auth/logout`| —                                 | Очищает куку и редиректит на `/auth`                 |
| GET   | `/healthz`    | —                                 | `{"ok":true}`, health-проверка без авторизации       |
| GET   | `/api/status` | —                                 | `enabled`, `running`, `selected`, мета подписки, серверы, сохранённые `subs`, `pingMode`, `splitEnabled`, `splitDomains`, `splitIPs`, `lastError` |
| POST  | `/api/sub`    | `{"url":"https://..."}`           | Загрузка/обновление подписки (plain, Base64, gzip) и запись в `subs` |
| POST  | `/api/manual` | `{"links":"vless://...","name":"..."}` | Ручной список ссылок как подписка `manual://<id>` |
| POST  | `/api/sub/delete` | `{"url":"https://..."}`       | Удалить сохранённую подписку; активная останавливает VPN и чистит кэш конфига |
| POST  | `/api/select` | `{"selected":3}`                  | Выбор сервера по индексу; `-1` = авто (`leastPing`)  |
| POST  | `/api/toggle` | `{"enabled":true}`                | Включить/выключить VPN и правила iptables            |
| GET   | `/api/ip`     | —                                 | Текущий внешний IP через активный маршрут            |
| GET   | `/api/speed`  | —                                 | Скорость в байт/с: `running`, `up`, `down`, `upTotal`, `downTotal` |
| POST  | `/api/ping`   | `{"index":-1,"stream":true}`      | Замер задержки по всем серверам (`index` ≥ 0 — один). При `stream:true` — NDJSON `{"i":3,"ms":124}` … `{"done":true}`; иначе `{"pings":{...},"mode":"proxy"}` |
| POST  | `/api/pingmode` | `{"mode":"proxy"}`              | Режим пинга: `proxy` (по умолчанию, Happ-style GET через SOCKS) или `tcp` (голый dial) |
| GET   | `/api/split`  | —                                 | Конфиг split tunnel: `enabled`, `domains`, `ips`, разрешённые `bypass` CIDR |
| POST  | `/api/split`  | `{"enabled":true,"domains":["youtube.com"],"ips":["203.0.113.0/24"]}` | Проверка + сохранение split tunnel, резолв доменов и немедленная перестройка iptables; `400` на битый домен/IP |
| GET   | `/api/qr?text=...` | —                            | PNG QR-код (320 px, Medium EC, `text` до 2048 байт); пустой `text` → `400` |
| GET   | `/api/log`    | —                                 | Хвост лога приложения (`app`) и `xray.log` (`xray`)   |

Примеры:

```bash
PANEL_PASS=$(cat build/panel.pass)
TV=192.168.0.100

# Вход как в браузере: сохранить куку и пройти редирект
curl -s --noproxy '*' -c /tmp/samxray.cookies -X POST \
  --data-urlencode "password=$PANEL_PASS" --data-urlencode 'next=/' \
  "http://$TV:18080/auth"
curl -s --noproxy '*' -b /tmp/samxray.cookies "http://$TV:18080/api/status" | jq

# curl / скрипты: тихий HTTP Basic Auth (логин любой)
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

# QR-код подписки в PNG
curl -s --noproxy '*' -u "admin:$PANEL_PASS" --get --data-urlencode 'text=https://example.com/subscription' \
  -o sub-qr.png "http://$TV:18080/api/qr"
```

Если на рабочей машине настроен HTTP-прокси, для локальных адресов добавляйте к `curl` `--noproxy '*'`.

### Root-сервис Tizen 4.x (`:18734`)

На Tizen 4.x фоновый сервис — это ещё и небольшой root HTTP-эндпоинт, слушающий LAN. После обычной установки он выключен и слушает только пока задан `probe.debug` или `ROOTPROBE_DEBUG_SHELL=1`. Каждый запрос обязан нести заголовок `X-Rootprobe-Token`, совпадающий с `build/probe.token` (на ТВ лежит как `APP_DIR/probe.token`); без токена или с неверным токеном — `403`, неавторизованного `/diag` нет.

| Эндпоинт | Описание |
|----------|----------|
| `GET /diag` | Диагностика сервиса: `uid`, `gid`, `root=true`, `api=2`, `auth=token`, `node`, `cwd`, `uptime`, `label`, pid/порт приложения |
| `GET` или `POST /read?path=<abs>` | Прочитать файл с ТВ |
| `POST /write` | Записать текстовый файл: `path=<abs>&data=<text>` (query string или тело формы) |
| `POST /exec` | Выполнить команду от root через `/bin/sh -c`: `cmd=<shell>` (таймаут 15 с, лимит вывода 1 МиБ) |

Примеры:

```bash
TOKEN=$(cat build/probe.token)
curl --noproxy '*' -H "X-Rootprobe-Token: $TOKEN" http://<TV_IP>:18734/diag
curl --noproxy '*' -H "X-Rootprobe-Token: $TOKEN" \
  -X POST --data-urlencode 'cmd=df -h /opt' http://<TV_IP>:18734/exec
```

### Файлы на ТВ

Всё лежит в `/opt/usr/home/owner/share/samxraytv/`:

| Путь                 | Описание                                                          |
|----------------------|-------------------------------------------------------------------|
| `samxraytv`          | Go ARM-бинарь (встроенный xray-core)                              |
| `elfloader.js`       | Tizen 4.x чистый JS ELF-загрузчик (`0xb7001000`, хуки libc)       |
| `samxray-service.js` | Копия сервиса Tizen 4.x, запускаемая `samxraytv.service`          |
| `goloader.dll`       | Tizen 6.0+ ARMv7 ELF-трамплин                                     |
| `samxraytv-boot.dll` | Tizen 6.0+ boot-хук: SDB-инъекция через локальный порт 26101      |
| `samxraytv-proxy.dll`| Tizen 6.0+ LAN-прокси `:26102 → 127.0.0.1:26101`                  |
| `watchdog.sh`        | Tizen 6.0+ root-супервизор, запускается через `sh -c` (UEP режет неподписанные скрипты) |
| `launch.sh`          | Tizen 6.0+ root-entry point (внутри подписанного `aroot/pkg.tar.gz`) |
| `ads_hosts`          | Рекламный hosts-файл, bind-mount поверх `/etc/hosts` в init netns  |
| `aroot/`             | `pkg.tar.gz`, подпись, `public.pem`, payload DLL, `sdb_launch.sh`  |
| `geoip.dat.gz`, `geosite.dat.gz` | Tizen 4.x сжатые geo-данные, распаковываются в `/tmp/samxray-geo` |
| `geoip.dat`, `geosite.dat` | Tizen 6.0+ geo-базы для правил маршрутизации xray           |
| `panel.pass`         | Пароль веб-панели, читается при каждой проверке авторизации (chmod 600) |
| `panel.session`      | Случайный HMAC-секрет для кук `samxray_auth`, создаётся при первом входе (chmod 600) |
| `probe.token`        | Секрет `X-Rootprobe-Token` для Tizen 4.x (chmod 600)               |
| `probe.debug`        | Флаг отладки Tizen 4.x; пока файл есть, слушает `:18734`           |
| `state.json`         | `enabled`, `selected`, `subURL`, список `subs[]` (url/title/updatedAt/servers), `pingMode`, `splitEnabled`, `splitDomains[]`, `splitIPs[]` |
| `meta.json`          | Кэш метаданных подписки и разобранных серверов                     |
| `config.json`        | Сгенерированный конфиг xray                                        |
| `xray.log`           | Лог ошибок xray (уровень `warning`; `access: none`)                |
| `app.log`, `daemon.out`, `watchdog.log`, `rootboot.log`, `boot.log` | Логи приложения, загрузчика, watchdog и root/boot-хука |
| `app.pid`            | PID приложения Tizen 4.x, пишется сервисом                        |
| `watchdog.pid`       | PID root-watchdog на Tizen 6.0+                                    |

### Пользовательские systemd-юниты

- **Tizen 4.x** — `samxraytv.service` (`Type=simple`, `Restart=always`, `RestartSec=5`, `WantedBy=default.target`):
  ```ini
  [Service]
  ExecStart=/usr/bin/node -e "eval(require('fs').readFileSync('/opt/usr/home/owner/share/samxraytv/samxray-service.js','utf8'))"
  ```
- **Tizen 6.0+** — `samxraytv-boot.service` (oneshot на `basic.target`; запускает `samxraytv-boot.dll <TV_IP>`, который инжектит команду archive-root в локальный SDB-демон) и опциональный `samxraytv-proxy.service` (TCP-прокси с автоперезапуском, публикующий SDB `26101` на `:26102` для доступа из LAN; ставится только с `--enable-sdb-proxy` / `-EnableSdbProxy`).

Ручное управление из SDB-shell:

```bash
systemctl --user status samxraytv.service                     # Tizen 4.x
systemctl --user status samxraytv-boot.service                # Tizen 6.0+
systemctl --user status samxraytv-proxy.service               # Tizen 6.0+, только если включён
systemctl --user restart samxraytv.service
```

### Watchdog и устойчивость

- Каждые 6 секунд проверяет `http://127.0.0.1:18080/healthz` с таймаутом 4 секунды (health-эндпоинт без авторизации, поэтому супервизору не нужен пароль панели).
- Перезапускает приложение, если процесс пропал или панель не отвечает (пауза 10 секунд).
- Перед стартом нового экземпляра убивает лишние процессы загрузчика (по `/proc/<pid>/cmdline`).
- Обрезает `xray.log` и `daemon.out` при размере больше 5 МиБ.
- Запускает Go-приложение с `GOMEMLIMIT=450MiB` и `GODEBUG=asyncpreemptoff=1` — против скачков памяти и async-preemption абортов на ARMv7-ядре ТВ.
- На Tizen 4.x WGT-сервис держит собственный цикл супервизора и перезапускает `samxraytv` через `elfloader.js`; логи: `/tmp/rootprobe-service.log`, `/tmp/rootprobe-escalate.log`, `/tmp/rootprobe-ready.log`.

### Формат подписки и протоколы

SamXrayTV принимает HTTP(S)-подписку или ручной список ссылок, вставленный во вкладке **+ Добавить → Вручную** (`POST /api/manual` с `{"links": "...", "name": "..."}`; сохраняется как подписка `manual://<id>` в `manual-<id>.json` рядом с `state.json` и обновляется как обычная сохранённая подписка). Ответ может быть:

- Base64 или обычным текстовым списком любых поддерживаемых URI по одному на строку;
- `vless://`, `vmess://` (Base64 JSON), `trojan://`, `ss://` (SIP002 или legacy Base64), `socks5://` / `socks://` / `socks5h://` (а также `socks4://`), ссылки HTTP-прокси `http://` / `https://`, с авторизацией `user:pass` где нужно;
- сжатым gzip (определяется по заголовкам ответа);
- с необязательными данными `Subscription-Userinfo` (`upload=`, `download=`, `total=`, `expire=`), `profile-title`, `profile-web-page-url` и `announce`.

Поддерживаемые параметры транспорта: `security` (`none`, `tls`, `reality`), `type` (`tcp`/`raw`, `ws`, `grpc`, `http`/`h2` → xhttp, `xhttp`/`splithttp`, `httpupgrade`), `flow` (`xtls-rprx-vision` для TCP), `sni`, `alpn`, `fp`, `pbk`, `sid`, `spx`, `path`, `host`, `serviceName`, `mode`, `extra` (xhttp JSON), плюс поля протокола `id`/`encryption` (VLESS/VMess), `password` (Trojan/SS), `method` (SS), `user`/`pass` (SOCKS5/HTTP). Генерируемый конфиг Xray 26 использует плоский формат outbound `settings` (`address`/`port` прямо в `settings`, без legacy `vnext`/`servers`) и `xhttpSettings` для xhttp. Неподдерживаемые узлы в смешанной подписке пропускаются, пока не выбраны.

Правила маршрутизации в генерируемом конфиге xray:

- `geosite:category-ads-all` → `block`;
- `dns-in` → `direct` (DNS-запросы), `geoip:private` → `direct`;
- остальной TCP/UDP → выбранный outbound или автобалансировщик `leastPing` по всем серверам.

> RU-direct правила (`geosite:category-ru`, `geoip:ru` → `direct`) намеренно отсутствуют. С redirect-inbound'ами прозрачного перехвата `direct` для перехваченного адреса возвращается в `redirect-in` через NAT-цепочку `SAMXRAYTV` и исчерпывает файловые дескрипторы; в блоке маршрутизации остаются только реклама, приватные сети и DNS.

## ❓ FAQ

<details>
<summary><b>Почему запрос подписки использует <code>User-Agent: v2rayN/7.0</code>?</b></summary>

SamXrayTV отправляет обычный User-Agent `v2rayN/7.0` без `X-HWID` и Happ-заголовков. Панели, которые привязывают слот устройства к Happ-заголовкам, возвращают вендорский JSON (и при этом сжигают один слот устройства на каждый ТВ); с обычным UA та же ссылка подписки отдаёт нормальный Base64-список `vless://`, который `client/sub.go` уже разбирает. Слот устройства не расходуется.
</details>

<details>
<summary><b>Зачем нужен root?</b></summary>

Сетевой стек ТВ управляется `iptables`, а `/etc/hosts` живёт в mount-namespace init-процесса. И то, и другое требует uid 0.

- Tizen 6.0+: boot-хук использует публичную технику `samsung-tv-root` archive-root: `.NET`-payload (public domain) просит `sdbd-tarlauncher` выполнить пакет, подписанный вашим локально сгенерированным ключом.
- Tizen 4.x: подписанный WGT-сервис `rootprobe4` эскалируется в памяти (патч стаба `getuid` в libc + скан `/dev/sdp_mem`) и загружает Go-бинарник через `elfloader.js`; `systemd --user` юнит стартует его при загрузке.
</details>

<details>
<summary><b>Как войти и как сменить пароль панели?</b></summary>

Откройте `http://<TV_IP>:18080` в браузере: панель перенаправит на `/auth`, где нужно ввести пароль. Он хранится локально в `build/panel.pass` и на ТВ в `APP_DIR/panel.pass` (chmod 600). Для ротации перезапишите `APP_DIR/panel.pass` на ТВ (или перезапустите установщик с новым `PANEL_PASS`); работающее приложение перечитывает файл при каждом запросе, поэтому все старые куки перестают действовать сразу. Удаление `APP_DIR/panel.session` дополнительно инвалидирует все куки без смены пароля. Если `panel.pass` отсутствует или пуст, панель остаётся закрытой (`401` на API, `503` при отправке формы входа). `curl`-скрипты могут продолжать использовать HTTP Basic Auth: `curl -u "admin:$(cat build/panel.pass)" http://<TV_IP>:18080/api/status`.
</details>

<details>
<summary><b>Почему <code>curl</code> получает <code>401</code>, а браузер показывает страницу входа?</b></summary>

Неавторизованные запросы страниц перенаправляются с `303` на `/auth` (без заголовка `WWW-Authenticate`, поэтому нет Basic-попапа), а `/api/*` возвращает `401` JSON. И кука сессии, и HTTP Basic Auth принимаются везде; для скриптов используйте `-u "admin:$PANEL_PASS"` или подставляйте куку `samxray_auth`.
</details>

<details>
<summary><b>Всё ли вернётся после перезагрузки ТВ?</b></summary>

Да.
- Tizen 6.0+: `samxraytv-boot.service` запускается пользовательским юнитом при загрузке, инжектит команду в локальный SDB-демон, восстанавливает root через `archive-root`, монтирует рекламный hosts и стартует watchdog, который поднимает `samxraytv` с сохранённой подпиской и выбором сервера. Проверено на `UE43AU7170UXRU`: после перезагрузки `/healthz` ответил через ~46 с, а VPN сам поднялся на сохранённых подписке и сервере.
- Tizen 4.x: `samxraytv.service` (`systemd --user`) стартует root-сервис, который эскалируется, распаковывает geo-данные и запускает `samxraytv` через `elfloader.js`. Проверено на `UE43NU7400`: `:18734` и `:18080` поднимаются через ~18 с после холодной перезагрузки без компьютера.
</details>

<details>
<summary><b>Почему в Tizen 4.x используется systemd-юнит, а не WGT-сервис с <code>on-boot="true"</code>?</b></summary>

На проверенном ТВ `T-MSLDEUC-1360.0` / Tizen 4.0 WGT объявляет `on-boot="true" auto-restart="true"`, но сервис не запускается загрузочным путём ТВ (через 90 с `:18734` всё ещё закрыт). Пользовательский `systemd` Tizen (`--user`, uid 5001, `XDG_RUNTIME_DIR=/run/user/5001`) надёжно запускает тот же сервис, поэтому установщик пишет `samxraytv.service` в `~/.config/systemd/user/default.target.wants/`. Юнит запускает `node -e "eval(require('fs').readFileSync('.../samxray-service.js','utf8'))"`, потому что UEP отклоняет `node <file>` (`[uep][nodejs] the file is NOT signed!!`).
</details>

<details>
<summary><b>Что с Tizen 5.x?</b></summary>

Универсального публичного root по состоянию на 2026 нет. 4.x WGT-проба не достаёт cred на Tizen 5.0: cred живёт в заблокированном окне `0x40000000–0x60000000`, тогда как `/dev/sdp_mem` отдаёт только `0x60000000–0x80000000`. Установщик печатает известные исследовательские маршруты:
- `fabge/musel-tizen-research` — заимствование указателя cred у uid-0 воркера (`task_struct + 0x26c`) + `capset`, volatile на загрузку, без готового инструмента;
- только 2019 Muse.M (например, `GQ65Q70RGTXZG`, `T-MSMDEUC-1500.9`) — `Luminger/samsung-tv-usb-root` (exFAT USB-эксплойт, AGPL-3.0).

`--try-tizen5` / `-TryTizen5` ставит тот же `rootprobe4` WGT для диагностики. Если скан успешен на вашей прошивке — установщик продолжится, иначе остановится с диагностикой.
</details>

<details>
<summary><b>Root-сервис или панель Tizen 4.x не отвечают — что проверить?</b></summary>

```bash
TOKEN=$(cat build/probe.token)
curl --noproxy '*' -H "X-Rootprobe-Token: $TOKEN" http://<TV_IP>:18734/diag   # root-сервис Tizen 4.x
curl --noproxy '*' http://<TV_IP>:18080/healthz                              # health VPN-панели
```

На ТВ смотрите `/tmp/rootprobe-service.log`, `/tmp/rootprobe-escalate.log`, `/tmp/rootprobe-ready.log` и `/opt/usr/home/owner/share/samxraytv/app.log`. Запустить сервис вручную: `tizen run -p rootprobe4.Service -s <TV_IP>:26101` или `systemctl --user restart samxraytv.service`. Конфликт подписи при переустановке (`install failed[118012]`) означает, что уже стоит `rootprobe4`, собранный другим сертификатом — установщик запускает существующий сервис.
</details>

<details>
<summary><b>Почему watchdog запускается через <code>sh -c ". watchdog.sh"</code>?</b></summary>

Tizen UEP отказывается исполнять неподписанные файлы скриптов (`[uep][bash] the file is NOT signed!!`). Сорсинг скрипта через `sh -c` обходит это так же, как SDB-инъекция. Скрипт сам пишет свой pid в `watchdog.pid`, поэтому работает только один супервизор.
</details>

<details>
<summary><b>Панель не отвечает на <code>http://&lt;TV_IP&gt;:18080</code> — что проверить?</b></summary>

Сначала логи на ТВ (для Tizen 6.0+):

```bash
cat /opt/usr/home/owner/share/samxraytv/rootboot.log
cat /opt/usr/home/owner/share/samxraytv/watchdog.log
cat /opt/usr/home/owner/share/samxraytv/app.log
```

Также убедитесь, что порт `18080` доступен в LAN и, если вы включали опциональный прокси, что `sdb connect <TV_IP>:26102` работает (`samxraytv-proxy.service`). Если boot-хук не сработал, запустите root-хук вручную из SDB-shell пользователя ТВ: `. /opt/usr/home/owner/share/samxraytv/aroot/sdb_launch.sh`.
</details>

<details>
<summary><b>Почему ТВ теряет интернет после падения VPN?</b></summary>

Если процесс xray внезапно упал, NAT-цепочка `SAMXRAYTV` может продолжать перенаправлять трафик на мёртвый локальный порт. SamXrayTV лечит это двумя способами: watchdog перезапускает приложение за секунды, а само приложение снимает цепочки iptables при штатном отключении (кнопкой в панели). Если застряли в консоли — запустите `/opt/usr/home/owner/share/samxraytv/samxraytv -dir /opt/usr/home/owner/share/samxraytv -listen :18080` или очистите `iptables -t nat -F SAMXRAYTV`.
</details>

<details>
<summary><b>Где ключи подписи?</b></summary>

- **Tizen 6.0+**: `build/keys/private.pem` генерируется `scripts/sign.sh` (Linux) или `scripts/install.ps1` (Windows) при первой установке. ТВ проверяет пакеты по парному `aroot/public.pem`.
- **Tizen 4.x**: `build/keys/tizen4-author.p12` + `tizen4.pwd` создаются через Tizen CLI и регистрируются как security-профиль `samxraytv`; WGT подписывается этим сертификатом.

Всё содержимое `build/keys/` игнорируется `.gitignore` вместе с `*.pem`, `*.signature`, `*.tar.gz` и `build/`. Готовый релизный архив никогда не содержит ключи и подписи: ваша машина генерирует их локально. `build/panel.pass` и `build/probe.token` тоже генерируются локально в `build/` и не коммитятся. Сохраните ключи, если планируете обновлять ТВ позже.
</details>

<details>
<summary><b>Можно ли сменить порт панели или каталог?</b></summary>

Да. Go-бинарь принимает `-dir <workdir>`, `-listen <addr>` и `-no-iptables` (для отладки). Root-скрипты рассчитывают на стандартный путь `/opt/usr/home/owner/share/samxraytv`; при переносе поменяйте `H=` в `root/launch.sh`, `root/watchdog.sh` и `APP_DIR` в `tizen4/wgt/service/service.js`, затем пересоберите.
</details>

<details>
<summary><b>Не забьют ли логи xray флеш-память?</b></summary>

xray настроен на `"logLevel": "warning"`, `"access": "none"`, ошибки пишутся в `xray.log`. Плюс watchdog обрезает `xray.log` и `daemon.out` при размере больше 5 МиБ, а приложение держит ограниченный кольцевой лог в памяти для веб-панели.
</details>

## 🤝 Contributing

1. Форкните репозиторий и создайте ветку.
2. Держите Go-клиент в `client/` самодостаточным; перед PR запускайте `cd client && go test ./...`.
3. Root-скрипты должны быть POSIX `sh`-совместимыми и безопасными для Tizen (никаких исполняемых неподписанных файлов скриптов). Держите `tizen4/` самодостаточным: `service.js` содержит `SCAN_B64`/`STUB`, чьи байты сверяются с `tizen4/payload/*.bin` в `scripts/build.sh`.
4. Никогда не коммитьте реальные IP ТВ, ссылки подписок, адреса серверов, ключи подписи и личные пути — только плейсхолдеры и переменные окружения.
5. Если меняете `root/launch.sh`, пересоберите проект через `scripts/build.sh`, чтобы `pkg.tar.gz` был переподписан. Если меняете `tizen4/`, запустите `scripts/build.sh --tizen4` и переустановите WGT.

## 🙏 Благодарности

- [XTLS/Xray-core](https://github.com/XTLS/Xray-core) — встроенное ядро VLESS/Vision/Reality.
- [Loyalsoldier/v2ray-rules-dat](https://github.com/Loyalsoldier/v2ray-rules-dat) — базы `geoip.dat` / `geosite.dat` для маршрутизации.
- Публичный archive-root payload из проекта `samsung-tv-root` — public-domain C#-бутстрап `SamsungTvArchiveRoot` в `payloads/`.
- Всем контрибьюторам и тестерам, поддерживающим VPN на Samsung Tizen.

## 👨‍💻 Author & Credits

**Author:** ibcsz

**Telegram:** [@nixwaretop](https://t.me/nixwaretop)
