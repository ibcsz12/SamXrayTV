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

**SamXrayTV** — лёгкий автономный VLESS VPN-клиент для Samsung Tizen Smart TV. Он запускает [xray-core](https://github.com/XTLS/Xray-core) прямо на телевизоре, перехватывает исходящий трафик через `iptables`, поднимает компактную веб-панель на порту `18080`, блокирует рекламу через hosts-файл и автоматически возвращается к работе после перезагрузки — включая root-хук в пользовательском юните systemd, подписанный archive-root пакет и watchdog с проверкой здоровья.

Компьютер в сети при работе не нужен: всё ставится на ТВ один раз и стартует из пользовательской сессии Tizen при загрузке.

## ✅ Проверенные прошивки

Root-бутстрап зависит от того, разрешает ли прошивка маршрут `archive-root` через `sdbd-tarlauncher`; на новых прошивках Samsung его закрывает. Ниже конфигурация, проверенная end-to-end:

| Модель | Год | Tizen | Статус | Примечания |
|--------|-----|-------|--------|------------|
| `UE43AU7170UXRU` | 2021 | 6.0 | ✅ Работает | установка по SDB, подъём watchdog после `kill -9` (~14 с), панель и VPN проверены |

Если вашей модели/прошивки нет в списке, запустите установщик и посмотрите `rootboot.log` на ТВ — ошибка `archive-root` / `sdbd-tarlauncher` означает, что прошивка не даёт сделать root.

## ✨ Возможности

- **Нативный VLESS-клиент** — на базе `xray-core` (`v26.12.22`), без внешних приложений и зависимостей, кроме уже встроенного в Tizen рантайма .NET.
- **Поддержка подписок** — загрузка VLESS-подписок (обычный текст или Base64, поддержка gzip), разбор метаданных, счётчиков трафика, срока действия, объявлений и ссылок поддержки.
- **Транспорты и безопасность** — TCP (raw), WebSocket, gRPC, HTTP/2 и TLS/Reality, включая `xtls-rprx-vision` и автобалансировку `leastPing`.
- **Автовыбор лучшего сервера** — режим «Авто» оставляет выбор за observatory-балансировщиком xray, который каждые 30 секунд проверяет задержку узлов.
- **Прозрачный перехват трафика** — NAT-цепочки `SAMXRAYTV` / `SAMXRAYTV_F` перенаправляют трафик ТВ на локальные порты xray; приватные сети и российские домены/geo-IP идут напрямую.
- **Блокировка рекламы** — файл `ads_hosts` bind-монтируется поверх `/etc/hosts` в mount-namespace init-процесса.
- **Веб-панель управления** — адаптивный интерфейс на `:18080`: список серверов, переключатель VPN, проверка IP, тест задержки и живой лог.
- **Переживает перезагрузки** — пользовательские unit'ы Tizen стартуют boot-хук, который инжектит команду в локальный SDB-демон, восстанавливает root через публичный маршрут `archive-root` и поднимает приложение.
- **Самовосстановление** — root-watchdog каждые 6 секунд проверяет панель, перезапускает упавшее/зависшее приложение, ограничивает логи 5 МиБ и настраивает Go под низкую память ТВ (`GOMEMLIMIT=450MiB`, `GODEBUG=asyncpreemptoff=1`).
- **Никаких захардкоженных секретов** — все IP, ссылки подписок, ключи и пути настраиваются или генерируются локально при сборке.

## 🧭 Как это работает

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
5. **SDB-прокси** — `samxraytv-proxy.dll` (user unit) публикует локальный SDB-порт ТВ в LAN на `:26102`, чтобы можно было подключиться `sdb` в любой момент.


## 📋 Требования

**Телевизор**
- Samsung Tizen TV с включённым Developer Mode и доступом к SDB по сети (проверено на `UE43AU7170` 2021 года; прошивка должна допускать маршрут archive-root и неподписанные `.NET Core 3.1` сборки).
- Встроенный в Tizen `/usr/bin/dotnet`, `vconftool`, `iptables` и `curl` (стандартно на Tizen 6.0+ / поддерживаемых прошивках).
- Для `aroot`-маршрута нужен `sdbd-tarlauncher` с возможностью `archive-root`, которую даёт `SamsungTvArchiveRoot.dll`.

**Установка готового релиза (Linux)**
- `openssl`, `curl`, `tar` и Samsung `sdb` (отдельно или из Tizen Studio). Go и .NET не нужны.

**Установка из Windows**
- PowerShell 5.1+ (встроен в Windows 10/11) или PowerShell 7+; нативные `curl.exe` и `tar.exe` (Windows 10 сборки 17063+ / Windows 11); `sdb.exe` из Tizen Studio. OpenSSL, Go и .NET SDK не нужны.

**Машина для сборки (Linux)**
- Go **1.27+** (модуль использует `go 1.27` и псевдоверсию `xray-core` через Go module proxy).
- .NET SDK **8.0** с targeting pack `netcoreapp3.1` (NuGet `microsoft.netcore.app.ref` подтянется автоматически; сборка с `CheckEolTargetFramework=false` уже выставлена в `.csproj`).
- `openssl`, `tar`, `base64`, `curl`.
- Samsung `sdb` (отдельно или из Tizen Studio).

## 🚀 Быстрый старт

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

В архиве уже лежат собранный ARM-бинарь `samxraytv`, все `.dll`-сборки, root-скрипты и оба установщика (`install.sh`, `install.ps1`). При первом запуске установщик генерирует ваш личный `build/keys/private.pem`, подписывает `pkg.tar.gz` и заливает всё по SDB. На Linux нужны только `openssl`, `curl`, `tar` и `sdb`; на Windows — только PowerShell со встроенной криптографией .NET, нативные `curl.exe`/`tar.exe` и `sdb.exe`, без OpenSSL, Go и .NET SDK.

Особенности `install.ps1`:
- Генерация ключа RSA-2048 и подпись SHA-256 PKCS#1 — через встроенный `[System.Security.Cryptography.RSA]` (`.NET`): `private.pem` в PKCS#1, `public.pem` в SubjectPublicKeyInfo PEM — побайтово совместимо с `scripts/sign.sh` / OpenSSL.
- Поиск `sdb.exe`: `-Sdb <path>` → `$env:SDB` → `.\sdb.exe` → стандартный путь Tizen Studio `C:\tizen-studio\tools\sdb.exe`.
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
./scripts/install.sh <TV_IP> --skip-build        # использовать ./build (собранный или из релиза)
./scripts/install.sh <TV_IP> --sdb ./sdb         # указать путь к sdb
OUT_DIR=/tmp/samxray ./scripts/install.sh 192.168.1.50
```

Что делает установщик по шагам:

1. Запускает `scripts/build.sh`, если не указан `--skip-build`:
   - собирает Go-клиент под `linux/arm` (`GOARM=7`, статически, entry `0xb7001000`, stripped);
   - собирает четыре C#-проекта (`samxraytv-boot`, `samxraytv-proxy`, `goloader`, `SamsungTvArchiveRoot`) под `netcoreapp3.1`;
   - упаковывает `root/launch.sh` в `pkg.tar.gz`.
2. Запускает `scripts/sign.sh`: генерирует `build/keys/private.pem` (RSA-2048), если его нет, получает `aroot/public.pem`, подписывает `pkg.tar.gz` по SHA-256 и проверяет подпись.
3. Подключается к ТВ по `sdb` через порт `26101` или `26102`.
4. Создаёт `/opt/usr/home/owner/share/samxraytv`, заливает рантайм-файлы, `watchdog.sh`, `ads_hosts`, `aroot/*` и C#-сборки.
5. Скачивает `geoip.dat` и `geosite.dat` (Loyalsoldier `v2ray-rules-dat`), если их нет локально, и заливает на ТВ.
6. Пишет пользовательские systemd-юниты `samxraytv-boot.service` и `samxraytv-proxy.service` в `/opt/usr/home/owner/.config/systemd/user/` и создаёт симлинки в `default.target.wants`.
7. Дёргает `sdb_launch.sh` через SDB-инъекцию: `archive-root` выполняет `launch.sh` от root — монтирует hosts, запускает watchdog и приложение.
8. Ждёт `http://<TV_IP>:18080/api/status` и печатает JSON статуса.

Затем откройте панель в браузере:

```
http://<TV_IP>:18080
```

Вставьте ссылку VLESS-подписки, нажмите **«Загрузить подписку»**, выберите сервер (или оставьте «Авто») и включите VPN. Кнопка проверки IP покажет текущий адрес выхода.

> Берегите приватный ключ подписи (`build/keys/private.pem`): любой, у кого он есть, может подписать root-`pkg.tar.gz` для вашего ТВ. Ключ лежит только в локальной папке `build/` и не попадает в git.

## 🔧 Сборка из исходников

```bash
./scripts/build.sh
```

Переменные окружения:

| Переменная  | По умолчанию | Назначение                                   |
|-------------|--------------|----------------------------------------------|
| `OUT_DIR`   | `./build`    | Каталог сборки                               |
| `GO`        | `go`         | Бинарь Go 1.27+                              |
| `DOTNET`    | `dotnet`     | .NET 8 SDK                                   |

Результат:

```
build/
├── tv/                  # заливается в /opt/usr/home/owner/share/samxraytv
│   ├── samxraytv        # Go ARM-бинарь (ELF 32-bit ARM EABI5)
│   ├── goloader.dll     # ELF-трамплин
│   ├── samxraytv-boot.dll / .runtimeconfig.json
│   ├── samxraytv-proxy.dll / .runtimeconfig.json
│   ├── watchdog.sh
│   └── ads_hosts
├── aroot/               # заливается в .../samxraytv/aroot
│   ├── pkg.tar.gz       # root-пакет (внутри launch.sh)
│   ├── pkg.tar.gz.signature
│   ├── public.pem
│   ├── passwd
│   ├── sdb_launch.sh
│   └── SamsungTvArchiveRoot.dll / .runtimeconfig.json
├── cs/                  # промежуточный вывод .NET
└── keys/                # RSA-ключи, сгенерированные scripts/sign.sh (НЕ КОММИТИТЬ)
```

Тесты:

```bash
cd client && go test ./...
```

Пуш тега версии (`git tag v1.0.0 && git push origin v1.0.0`) запускает ту же сборку в GitHub Actions и прикрепляет к GitHub Release архив `samxraytv-v1.0.0.tar.gz` и его `.sha256`. В архиве `build/tv`, `build/aroot` (неподписанный `pkg.tar.gz`), `scripts/install.sh`, `scripts/install.ps1` и `scripts/sign.sh`; ключ подписи генерируется локально на машине пользователя и никуда не уходит.

## 🖥 Использование

### Веб-панель

Откройте `http://<TV_IP>:18080`. На странице: название подписки, срок действия, счётчики трафика, объявление, список серверов с задержкой/типом, переключатель VPN, кнопка проверки IP и живой лог.

### HTTP API

Панель общается с JSON API на том же порту. Все ответы — JSON; POST-эндпоинты ждут `Content-Type: application/json`.

| Метод | Эндпоинт      | Тело                              | Описание                                             |
|-------|---------------|-----------------------------------|------------------------------------------------------|
| GET   | `/`           | —                                 | HTML веб-панели                                      |
| GET   | `/api/status` | —                                 | `enabled`, `running`, `selected`, мета подписки, серверы, `lastError` |
| POST  | `/api/sub`    | `{"url":"https://..."}`           | Загрузка/обновление подписки (plain, Base64, gzip)   |
| POST  | `/api/select` | `{"selected":3}`                  | Выбор сервера по индексу; `-1` = авто (`leastPing`)  |
| POST  | `/api/toggle` | `{"enabled":true}`                | Включить/выключить VPN и правила iptables            |
| GET   | `/api/ip`     | —                                 | Текущий внешний IP через активный маршрут            |
| GET   | `/api/log`    | —                                 | Хвост лога приложения                                |

Примеры:

```bash
curl -s http://<TV_IP>:18080/api/status | jq
curl -s -X POST http://<TV_IP>:18080/api/sub \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://example.com/subscription"}'
curl -s -X POST http://<TV_IP>:18080/api/select -d '{"selected":0}'
curl -s -X POST http://<TV_IP>:18080/api/toggle -d '{"enabled":true}'
```

Если на рабочей машине настроен HTTP-прокси, для локальных адресов добавляйте к `curl` `--noproxy '*'`.

### Файлы на ТВ

Всё лежит в `/opt/usr/home/owner/share/samxraytv/`:

| Путь                 | Описание                                                          |
|----------------------|-------------------------------------------------------------------|
| `samxraytv`          | Go ARM-бинарь (встроенный xray-core)                              |
| `goloader.dll`       | ARMv7 ELF-трамплин                                                |
| `samxraytv-boot.dll` | Boot-хук: SDB-инъекция через локальный порт 26101                  |
| `samxraytv-proxy.dll`| LAN-прокси `:26102 → 127.0.0.1:26101`                              |
| `watchdog.sh`        | Root-супервизор, запускается через `sh -c` (UEP режет неподписанные скрипты) |
| `launch.sh`          | Root-entry point (внутри подписанного `aroot/pkg.tar.gz`)          |
| `ads_hosts`          | Рекламный hosts-файл, bind-mount поверх `/etc/hosts` в init netns  |
| `aroot/`             | `pkg.tar.gz`, подпись, `public.pem`, payload DLL, `sdb_launch.sh`  |
| `state.json`         | `enabled`, `selected`, `subURL`                                    |
| `meta.json`          | Кэш метаданных подписки и разобранных серверов                     |
| `geoip.dat`, `geosite.dat` | Geo-базы для правил маршрутизации xray                       |
| `xray.log`           | Лог ошибок xray (уровень `warning`; `access: none`)                |
| `app.log`, `daemon.out`, `watchdog.log`, `rootboot.log` | Логи приложения, goloader, watchdog и root-запуска |

### Пользовательские systemd-юниты

- `samxraytv-boot.service` — oneshot на `basic.target`; запускает `samxraytv-boot.dll <TV_IP>`, который инжектит команду archive-root в локальный SDB-демон.
- `samxraytv-proxy.service` — TCP-прокси с автоперезапуском, публикующий SDB `26101` на `:26102` для доступа из LAN.

Ручное управление из SDB-shell:

```bash
systemctl --user status samxraytv-boot.service samxraytv-proxy.service
systemctl --user restart samxraytv-proxy.service
```

### Watchdog и устойчивость

- Каждые 6 секунд проверяет `http://127.0.0.1:18080/api/status` с таймаутом 4 секунды.
- Перезапускает `goloader.dll → samxraytv`, если процесс пропал или панель не отвечает (пауза 10 секунд).
- Перед стартом нового экземпляра убивает лишние goloader-процессы (по `/proc/<pid>/cmdline`).
- Обрезает `xray.log` и `daemon.out` при размере больше 5 МиБ.
- Запускает Go-приложение с `GOMEMLIMIT=450MiB` и `GODEBUG=asyncpreemptoff=1` — против скачков памяти и async-preemption абортов на ARMv7-ядре ТВ.

### Формат подписки и протоколы

SamXrayTV ожидает VLESS-подписку. Ответ может быть:

- Base64-списком `vless://` URI или обычным текстовым списком `vless://` URI;
- сжатым gzip (определяется по заголовкам ответа);
- с необязательными данными `Subscription-Userinfo` (`upload=`, `download=`, `total=`, `expire=`), `profile-title`, `profile-web-page-url` и `announce`.

Каждый `vless://` URI разбирается в запись сервера. Поддерживаемые параметры: `security` (`none`, `tls`, `reality`), `type` (`tcp`, `ws`, `grpc`, `http`), `flow` (`xtls-rprx-vision` для TCP), `sni`, `alpn`, `fp`, `pbk`, `sid`, `spx`, `path`, `host`, `serviceName`, `mode`, `encryption`.

Правила маршрутизации в генерируемом конфиге xray:

- `geosite:category-ads-all` → `block`;
- `geoip:private` → `direct`;
- `geosite:category-ru`, `geoip:ru` → `direct`;
- остальной TCP/UDP → выбранный outbound или автобалансировщик `leastPing` по всем серверам.

## ❓ FAQ

<details>
<summary><b>Почему запрос подписки использует User-Agent «Happ»?</b></summary>

Многие панели VLESS-подписок ожидают Happ-совместимый клиент (`User-Agent: Happ/4.8.17/Linux/...` и `X-Bundle-ID: su.happ.desktop.linux`) и иначе отвечают 403 или пустым списком. SamXrayTV сохраняет этот протокольный handshake для совместимости; к самому приложению Happ это отношения не имеет.
</details>

<details>
<summary><b>Зачем нужен root?</b></summary>

Сетевой стек ТВ управляется `iptables`, а `/etc/hosts` живёт в mount-namespace init-процесса. И то, и другое требует uid 0. Boot-хук использует публичную технику `samsung-tv-root` archive-root: `.NET`-payload (public domain) просит `sdbd-tarlauncher` выполнить пакет, подписанный вашим локально сгенерированным ключом. DLL лежит в `payloads/`, а `payloads/SamsungTvArchiveRoot.cs` не изменён, кроме шапки-комментария.
</details>

<details>
<summary><b>Всё ли вернётся после перезагрузки ТВ?</b></summary>

Да. `samxraytv-boot.service` запускается пользовательским юнитом при загрузке, инжектит команду в локальный SDB-демон, восстанавливает root через `archive-root`, монтирует рекламный hosts и стартует watchdog, который поднимает `samxraytv` с сохранённой подпиской и выбором сервера. Компьютер не нужен.
</details>

<details>
<summary><b>Почему watchdog запускается через `sh -c ". watchdog.sh"`?</b></summary>

Tizen UEP отказывается исполнять неподписанные файлы скриптов (`[uep][bash] the file is NOT signed!!`). Сорсинг скрипта через `sh -c` обходит это так же, как SDB-инъекция. Скрипт сам пишет свой pid в `watchdog.pid`, поэтому работает только один супервизор.
</details>

<details>
<summary><b>Панель не отвечает на `http://&lt;TV_IP&gt;:18080` — что проверить?</b></summary>

Сначала логи на ТВ:

```bash
cat /opt/usr/home/owner/share/samxraytv/rootboot.log
cat /opt/usr/home/owner/share/samxraytv/watchdog.log
cat /opt/usr/home/owner/share/samxraytv/app.log
```

Также убедитесь, что порт `18080` доступен в LAN и что `sdb connect <TV_IP>:26102` работает (юнит-прокси). Если boot-хук не сработал, запустите root-хук вручную из SDB-shell пользователя ТВ: `. /opt/usr/home/owner/share/samxraytv/aroot/sdb_launch.sh`.
</details>

<details>
<summary><b>Почему ТВ теряет интернет после падения VPN?</b></summary>

Если процесс xray внезапно упал, NAT-цепочка `SAMXRAYTV` может продолжать перенаправлять трафик на мёртвый локальный порт. SamXrayTV лечит это двумя способами: watchdog перезапускает приложение за секунды, а само приложение снимает цепочки iptables при штатном отключении (кнопкой в панели). Если застряли в консоли — запустите `/opt/usr/home/owner/share/samxraytv/samxraytv -dir /opt/usr/home/owner/share/samxraytv -listen :18080` или очистите `iptables -t nat -F SAMXRAYTV`.
</details>

<details>
<summary><b>Где ключ подписи сборки?</b></summary>

`build/keys/private.pem` генерируется `scripts/sign.sh` (Linux) или `scripts/install.ps1` (Windows) при первой установке (вызывается автоматически; после локального `scripts/build.sh` используется, если ключ уже есть). Он игнорируется `.gitignore` вместе с `*.pem`, `*.signature`, `*.tar.gz` и `build/`. Готовый релизный архив никогда не содержит ключ и подпись: ваша машина генерирует свой `private.pem` и подписывает `pkg.tar.gz` перед пушем. Сохраните ключ, если планируете обновлять ТВ позже: ТВ проверяет пакеты по парному `aroot/public.pem`.
</details>

<details>
<summary><b>Можно ли сменить порт панели или каталог?</b></summary>

Да. Go-бинарь принимает `-dir <workdir>`, `-listen <addr>` и `-no-iptables` (для отладки). Root-скрипты рассчитывают на стандартный путь `/opt/usr/home/owner/share/samxraytv`; при переносе поменяйте `H=` в `root/launch.sh` и `root/watchdog.sh` и пересоберите подписанный пакет.
</details>

<details>
<summary><b>Не забьют ли логи xray флеш-память?</b></summary>

xray настроен на `"logLevel": "warning"`, `"access": "none"`, ошибки пишутся в `xray.log`. Плюс watchdog обрезает `xray.log` и `daemon.out` при размере больше 5 МиБ, а приложение держит ограниченный кольцевой лог в памяти для веб-панели.
</details>

## 🤝 Contributing

1. Форкните репозиторий и создайте ветку.
2. Держите Go-клиент в `client/` самодостаточным; перед PR запускайте `cd client && go test ./...`.
3. Root-скрипты должны быть POSIX `sh`-совместимыми и безопасными для Tizen (никаких исполняемых неподписанных файлов скриптов).
4. Никогда не коммитьте реальные IP ТВ, ссылки подписок, адреса серверов, ключи подписи и личные пути — только плейсхолдеры и переменные окружения.
5. Если меняете `root/launch.sh`, пересоберите проект через `scripts/build.sh`, чтобы `pkg.tar.gz` был переподписан.

## 🙏 Благодарности

- [XTLS/Xray-core](https://github.com/XTLS/Xray-core) — встроенное ядро VLESS/Vision/Reality.
- [Loyalsoldier/v2ray-rules-dat](https://github.com/Loyalsoldier/v2ray-rules-dat) — базы `geoip.dat` / `geosite.dat` для маршрутизации.
- Публичный archive-root payload из проекта `samsung-tv-root` — public-domain C#-бутстрап `SamsungTvArchiveRoot` в `payloads/`.
- Всем контрибьюторам и тестерам, поддерживающим VPN на Samsung Tizen.

## 👨‍💻 Author & Credits

**Author:** ibcsz

**Telegram:** [@nixwaretop](https://t.me/nixwaretop)
