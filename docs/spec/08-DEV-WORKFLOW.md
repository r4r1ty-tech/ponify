# 08. Разработка и тестирование (Dev Workflow)

> **Статус:** Accepted (правила процесса и скрипты); **T1/T1R2 ACCEPT** (bootstrap — `artifacts/bootstrap-report.md`); **T9/T9R3 ACCEPT**; **T10/T10R5 ACCEPT**; **T11/T11R2 ACCEPT** и **практический spike T11R — ACCEPT (технический Go по ADR-0004)**: `-Prustify.loginHelper=false`, niri/XWayland, MPRIS, FLAC+Opus (`opus-pure 0.2.7`, нужен conformance/libopus-fallback до прода), `spotik-core`, CLI `--ponify-sync`, RPM; **Linux P0/L2/L3/HiDPI + ребрендинг ACCEPT**, **UI 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер; после фиксов desktop-only PonifyShell, CommandPalette, 9 локалей/195 ключей, 43 теста PASS; фиксы rail 232 dp `f7bdd29f` и Shuffle/Repeat `c245f09a`); **Linux artwork/lyrics ACCEPT** (`tagwriter` в `ponify-fetcher`, `AudioMetadata`, schema v3, `lyricsForPath`/`ponifyLyricsText`, UI «Текст»/обложки; `scripts/linux-e2e.sh` PASS=36 на сервере 0.3.0, schema 3; RPM пересобран); **T12/T12R3 ACCEPT**; **деплой на `glebprod` ВЫПОЛНЕН 2026-12-30** (O9/O5 resolved: `https://player.r4r1ty.fun`, 0.3.0, `max_seq` 5754, 1869 треков, 1700 update-операций, backup timer, restore-test 18087); **сервер 0.2.0 (T2 v2/O20), 0.3.0 (`artwork_url`/`lyrics`, O22) и фикс 413 ACCEPT**, ребрендинг сервера — ACCEPT WITH FIXES (пути в README исправлены); **O21 (код фетчера, включая `internal/tagwriter`), tools `--sources`, E2E (`scripts/e2e.sh`, PASS=51), Linux L3 E2E (`scripts/linux-e2e.sh`, PASS=36) ACCEPT**; **Android P0–P7 + ребрендинг Ponify + artwork/lyrics ACCEPT**, P8/P9 не начаты; **E2E-тестеры — 6/6 PASS:** логин/авторизация (`artifacts/e2e-tester-auth-20261230-043126/REPORT.md`), сервер/протокол (`artifacts/e2e-tester-server-20261230-043127/report.md`), масштаб (`artifacts/e2e-tester-scale-20261230-043230/report.md`), добавление треков (`artifacts/e2e-tester-tracks-20261230-051211/`), прослушивание/плеер (`.../e2e-tester-playback-20261230-051247/REPORT.md` — первый FAIL по Shuffle, после фикса `.../e2e-tester-playback-recheck-20261230-060507/REPORT.md` — PASS), стиль/UI (`artifacts/e2e-tester-style-20261230-052212/REPORT.md`); **AVD `Joty_API34` на этом хосте не стартует (SIGSEGV 139)** — рабочий раннер Tinydroid; **T2-rate/T2R6 ACCEPT**; T13 — T13R2 ACCEPT WITH FIXES, правки внесены. Android-форк `app/`: приложение **Ponify** (`fun.r4r1ty.ponify`, `Music/Ponify`, namespace `com.pixel.player` legacy internal); Room **v3** (`MIGRATION_2_3`, `artwork_url`/`lyrics`), `SpotikCoverDownloader`, теги `LYRICS`+Front Cover, обложки в UI; unit-прогон **619 suites / 4686 tests**, 0 failures/errors/skipped (Spotik — **35 suites / 228 тестов**), androidTest на Tinydroid **8 tests OK** (FLAC/MP3/Opus, миграция 1→2→3), lint 0 errors, release unsigned, APK sha256 `98a47201…f606`, коммит `7e46cb7a3` в `ponify-player`, smoke Tinydroid `SMOKE OK`; карта источников: lossless 638/unresolved 60; сервер 0.3.0 задеплоен (`max_seq` 5754).
> **Дата:** 2026-12-30
> **Основано на:** `scripts/bootstrap-dev.sh`, `scripts/android-test.sh`, `scripts/e2e.sh` (+ `e2e_client.py`/`e2e_probe.py`/`e2e_fixtures.py`), `artifacts/bootstrap-report.md`, `server/README.md` (0.3.0), `fetcher/README.md`, `tools/README.md`, `docs/pixelplayer-integration.md` §5–6, `docs/linux-player-integration.md` §10–11, `artifacts/vds-audit.md`, `artifacts/deploy-glebprod-20261230-065403/REPORT.md`, `artifacts/deploy-0.3.0-20261230T142913Z/REPORT.md`, `artifacts/android-artwork-fix-20261230-175732/summary.txt`, `artifacts/artwork-fetcher-fix-20261230-180555/REPORT.md`, `artifacts/linux-l3-e2e-20261230-183607/report.md`.

## Оглавление

1. [Зачем этот документ](#зачем-этот-документ)
2. [Bootstrap окружения](#bootstrap-окружения)
3. [Тулчейн по компонентам](#тулчейн-по-компонентам)
4. [Android-раннеры и автономные тесты](#android-раннеры-и-автономные-тесты)
5. [Скрипт `scripts/android-test.sh`](#скрипт-scriptsandroid-testsh)
6. [adb: logcat, скриншоты, uiautomator](#adb-logcat-скриншоты-uiautomator)
7. [Серверные, контрактные и Python-тесты](#серверные-контрактные-и-python-тесты)
8. [Linux-сборка и тесты](#linux-сборка-и-тесты)
9. [E2E-сценарии](#e2e-сценарии)
10. [Артефакты и логи](#артефакты-и-логи)
11. [Ревьюер-гейт и приёмка](#ревьюер-гейт-и-приёмка)
12. [Git-правила](#git-правила)
13. [Стиль кода и логирования](#стиль-кода-и-логирования)
14. [Чек-лист исполнителя перед сдачей](#чек-лист-исполнителя-перед-сдачей)

## Зачем этот документ

Агент и разработчик должны уметь **автономно** подготовить окружение, собрать, установить, запустить, снять логи/скриншоты, прогнать тесты и показать результат ревьюеру — без ручных действий в Android Studio и без утечки секретов. Здесь — конкретные команды, пути и правила.

## Bootstrap окружения

Скрипт `scripts/bootstrap-dev.sh` (идемпотентный; повторный запуск безопасен; в систему без беспарольного sudo ничего не ставит; пользовательские тулчейны — в `$HOME`):

```bash
cd /home/alex/dev/spotik
scripts/bootstrap-dev.sh
# опционально (не нужны для Android-базы PixelPlayer):
INSTALL_FLUTTER=1 scripts/bootstrap-dev.sh   # Flutter 3.47.5 (для Linthra/Looper — по необходимости)
INSTALL_RUST=1 scripts/bootstrap-dev.sh      # Rust 1.100.0 + Android-таргеты (опционально)
```

Что делает:

- **JDK 21 (Temurin)** → `~/.jdks/temurin-21.0.13+2` (скачивает с Adoptium API, проверяет sha256); `JDK17=~/.jdks/jbr-17.0.14` остаётся только для старых нужд (Linthra).
- **Android SDK** (`ANDROID_HOME` по умолчанию `~/Android/Sdk`): `platforms;android-37.1`, `build-tools;36.0.0` и `37.0.0`, `ndk;27.2.12479018`, `cmake;3.22.1`; при сбое `sdkmanager` — зеркало Tencent с проверкой SHA1 (`platform-37.1_r01.zip`, `android-ndk-r27c-linux.zip`); лицензии принимаются.
- **Tinydroid v0.11.5** → `~/.local/share/tinydroid/tinydroid-linux-x86_64/tinydroid` (tar.xz с GitHub Releases + проверка SHA256SUMS), симлинк `~/.local/bin/tinydroid`.
- Проверяет существующие AVD (`Joty_API34`, `Joty_API34_NEW`), не изменяет их.
- Проверяет системные пакеты Fedora для Linux desktop (`clang cmake ninja-build pkgconf-pkg-config gtk3-devel xz-devel libsecret-devel mpv-libs mpv-devel`) — предупреждает/ставит при `INSTALL_SYSTEM=auto` и беспарольном sudo. Для Rustify нужны другие пакеты (см. `06-LINUX-APP.md` §11: `java-21-openjdk-devel alsa-lib-devel dbus-devel webkit2gtk4.1-devel gtk3-devel rpm-build ...`).
- Кэш скачиваний — `~/.cache/ponify`; **отчёт — `artifacts/bootstrap-report.md` (есть, T1-fix 23:05)**: установлены JDK 21 Temurin `21.0.13.1+2` (`~/.jdks/temurin-21.0.13+2`), Android SDK platform 37.1, NDK 27.2.12479018, CMake 3.22.1, Gradle wrapper 9.9.4 (закэширован), Tinydroid v0.11.5; повторный запуск проверен: **`BOOTSTRAP_RC=0`**, ничего не ломает. Flutter не ставился (обрывы загрузки ~1.5 ГБ; для PixelPlayer не нужен); Rust 1.100.0 + Android-targets и JDK 17/JBR 17 сохранены для возможного возврата к Linthra на Linux. Статус T1: **ACCEPT (T1R2)**; §9 отчёта: сборка апстрима PixelPlayer из исходников — `BUILD SUCCESSFUL in 7m 57s` (4 ABI), debug universal APK `artifacts/apk/PixelPlayer-debug-1.0.0-universal.apk` (164 425 747 Б, sha256 `d8748788…`, package `com.pixel.player.debug`) — это апстрим, не форк.
- Переменные: `INSTALL_SYSTEM=auto|never`, `INSTALL_FLUTTER=0|1`, `INSTALL_RUST=0|1`, `TINYDROID_VERSION`, `ANDROID_HOME`, `JDK21`, `PONIFY_CACHE_DIR`. Грабля из отчёта: `package.xml` обязателен для platform/NDK (fallback Tencent его генерирует), `sdkmanager 19.0` не обновлялся; Gradle wrapper 9.9.4 скачан отдельно из-за таймаута; `artifacts/pixelplayer-mirror-init.gradle` (Maven Central перед Aliyun) — для сетевых ограничений.

## Тулчейн по компонентам

| Компонент | Тулчейн | Проверка/сборка |
|---|---|---|
| **Сервер `server/`** | Go **1.27**; модули `modernc.org/sqlite v1.60.1`, `golang.org/x/text v0.37.0`; cgo не нужен | `cd server && go build ./... && go vet ./... && go test ./...`; бинарник `go build -o /tmp/ponify-syncd ./cmd/ponify-syncd` |
| **Фетчер `fetcher/`** | Go **1.27**, только stdlib, `CGO_ENABLED=0`; arm64-сборка для Termux | `cd fetcher && go test ./... && go vet ./... && go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher` |
| **Инструменты `tools/`** | Python **3.15** (нужен 3.11+), только stdlib; pytest в `tools/.venv` (или `uv`) | `tools/.venv/bin/python -m pytest tools/tests -q`; `uv run --with pytest pytest tools/tests -q` |
| **Android (PixelPlayer)** | **JDK 21**, Gradle wrapper **9.9.4**, AGP **9.5.3**, Kotlin **2.5.0**, compileSdk **37.1**, targetSdk **37**, minSdk **30**, NDK **27.2.12479018**, CMake **3.22.1**; NDK/CMake — только для NEON-DSP | `JAVA_HOME="$HOME/.jdks/temurin-21.0.13+2" ./gradlew :app:assembleDebug -Ppixelplayer.enableAbiSplits=false`; `:app:testDebugUnitTest`; `:app:lintDebug` |
| **Linux (Rustify)** | **JDK 21**, Gradle wrapper **9.8.2**, Kotlin **2.5.0**, CMP **1.13.0**, Material3 **1.13.0**, Rust стабильный (1.96.0), `rpm-build` + нативные libs | `./gradlew -Prustify.desktop=true :desktopApp:createDistributable`, `:desktopApp:packageDistributionForCurrentOS`, `:sharedUi:desktopTest :shared:desktopTest`, `cargo test --locked --manifest-path core_engine/Cargo.toml --features desktop-audio,media-controls,secure-store` |
| **Linux fallback (Looper)** | Flutter **3.50.1** (Dart ≥3.11), Rust для `metadata_god` (cargokit), `ffprobe`, `libmpv-devel`, `rpm-build` | `flutter build linux --release`, `./package.sh linux --build`, `flutter test` (тестов в апстриме нет — писать) |
| **Flutter/Linthra (superseded)** | Flutter 3.47.5, Rust 1.100.0, FRB 2.11.1, JDK 17 — исторический контекст | Не требуется для текущих баз |

Секреты/ключи подписи: `keystore.properties`, `.env`, `local.properties`, `~/.config/ponify/*` (0600), `~/.config/ponify/*` — не коммитить; в `.gitignore` уже: `artifacts/`, `.venv/`, `__pycache__/`, `.pytest_cache/`, `.mypy_cache/`, `.ruff_cache/`, `.env`, `.env.*`, `secrets/`, `*.tmp`, `*.bak`.

## Android-раннеры и автономные тесты

| Раннер | Роль | Запуск | Ограничения |
|---|---|---|---|
| **Tinydroid v0.11.5** (основной, лёгкий, ~50 МБ RAM) | **единственный рабочий раннер на этом хосте**: быстрый автономный adb-совместимый раннер (Android 11/API 30, arm64-v8a) | `tinydroid --serve 18080 --net --adb 5555 --no-stats --log 4`; `adb connect localhost:5555` | лёгкий: лимиты памяти/функций; Android 17/`ACCESS_LOCAL_NETWORK` тут не проверить; порт 8080 занят (`llama-server`), UI на 18080 |
| **Официальный AVD headless** (`Joty_API34`, `Joty_API34_NEW`) | эталон совместимости на других хостах; **на этом хосте НЕ стартует** | `emulator -avd Joty_API34 -no-window -no-audio -no-snapshot -no-boot-anim -memory 2048 -gpu off ...` | **SIGSEGV (exit 139)** на emulator 36.6.11 и с `swiftshader_indirect`, и с `-gpu off`, до `sys.boot_completed=1`; AVD-файлы не трогать; использовать только после обновления/починки emulator. API 34 не проверяет `ACCESS_LOCAL_NETWORK` |
| **Waydroid** | запасной, полноценный Android 13 + adb по сети | требует установки и Wayland-сессии | не основной |
| **Halcyon** | Rust VM, KVM | следить за зрелостью | не основной |
| **API 37 образ/устройство** | проверка `ACCESS_LOCAL_NETWORK` (Tailscale `100.64.0.0/10`) | если образа нет — unit-тест `LocalNetworkAccess` + фиксация в отчёте | ручная проверка с Tailscale значима только на API 37 |

- Раннеры поднимают `scripts/android-test.sh` (см. §5) или вручную. **Факт:** release APK PixelPlayer `v1.0.0-alpha.40` (`artifacts/apk/PixelPlayer-1.0.0-alpha.40-900040-arm64-v8a.apk`, sha256 `0d94699b…`) установлен и запущен на Tinydroid (`artifacts/android-20261229-224537/`: `meta.txt`, `am_start.txt`, `foreground.txt`, `logcat.txt`, `screen.png`; pid 4321, `com.pixel.player/.MainActivity`, FATAL/ANR нет).
- Тесты: unit — `:app:testDebugUnitTest`; instrumentation — `adb shell am instrument` (androidTest, WorkManager `work-testing`, Room in-memory); Compose UI — по возможности/скриншоты; `flutter test integration_test -d <device>` — для Looper/Linthra.
- Требование ADR-0003 (с поправкой на хост): форк PixelPlayer собирается и запускается на **Tinydroid `localhost:5555`**; для AVD достаточно зафиксировать причину отказа (сейчас — SIGSEGV хоста, не приложения); для `ACCESS_LOCAL_NETWORK` — API 37/unit-тест.

## Скрипт `scripts/android-test.sh`

Назначение: поднять раннер → установить APK → очистить/снять `logcat` → запустить Activity → скриншот/uiautomator → сложить в `artifacts/android-<timestamp>/` → упасть с ненулевым кодом при FATAL/ANR.

```bash
scripts/android-test.sh                                  # авто: локальная debug-сборка PixelPlayer или скачает release v1.0.0-alpha.40; Tinydroid
scripts/android-test.sh --apk path/to/app-debug.apk --package fun.r4r1ty.ponify --activity com.pixel.player.MainActivity
scripts/android-test.sh --runner tinydroid --keep        # не останавливать раннер после теста
scripts/android-test.sh --runner avd --avd Joty_API34    # сейчас на этом хосте AVD падает SIGSEGV 139 — только после починки
```

Параметры/переменные: `--apk`, `--runner auto|tinydroid|avd`, `--avd Joty_API34`, `--package` (иначе через `aapt2 dump badging` или `com.pixel.player`), `--activity` (класс activity, например `com.pixel.player.MainActivity`; пусто — скрипт разрешает компонент), `--timeout`, `--keep`; env `ANDROID_HOME`, `ADB`, `EMULATOR`, `TINYDROID`, `AVD_GPU=off`, `TINYDROID_PORT=18080`, `ADB_PORT=5555`, `RUNNER`, `APK`, `PACKAGE`, `MAIN_ACTIVITY`, `PIXELPLAYER_VERSION=v1.0.0-alpha.40`, `PIXELPLAYER_APK=PixelPlayer-1.0.0-alpha.40-900040-arm64-v8a.apk`.

**Компонент запуска форка:** при `applicationId = fun.r4r1ty.ponify` и `namespace = com.pixel.player` полное имя Activity — **`fun.r4r1ty.ponify/com.pixel.player.MainActivity`** (не `fun.r4r1ty.ponify/.MainActivity` — будет `Error type 3`). Скрипт определяет компонент через `cmd package resolve-activity --brief -a android.intent.action.MAIN -c android.intent.category.LAUNCHER "$PACKAGE"` (учитывает `activity-alias`, например у апстрима resolved `.AppIconDefault` → фактическая `MainActivity`; fallback — resolve без action/category и `$PACKAGE/com.pixel.player.MainActivity`), проверяет вывод `am start` на `Error type 3` (код возврата бывает 0), пробует fallback-компонент/`monkey`, падает при пустом `pidof`. Ручная проверка: `adb shell cmd package resolve-activity --brief -a android.intent.action.MAIN -c android.intent.category.LAUNCHER "$PKG"`.

Что делает скрипт:

1. Создаёт `artifacts/android-<YYYYMMDD-HHMMSS>/`.
2. Поднимает Tinydroid (`--serve 18080 --net --adb 5555 --no-stats --log 4`) или AVD (`-gpu off`), подключает `adb connect localhost:5555`, ждёт устройство/загрузку.
3. Если `--apk` не задан — ищет локальную сборку (`app/app/build/outputs/apk/debug/app-debug.apk`, `app/build/outputs/apk/debug/app-debug.apk`, `.../app-arm64-v8a-debug.apk`) или скачивает готовый релиз PixelPlayer в `artifacts/apk/`.
4. Пишет `devices.txt`, `build.txt` (`ro.build.version.release/sdk`, `ro.product.model/abi`).
5. `adb install -r`, проверяет `Success`; определяет `component` (`--activity` → `resolve-activity` → fallback); `logcat -c`, `am force-stop`, `am start -W -n "$component"` (fallback `monkey -p "$PACKAGE" -c android.intent.category.LAUNCHER 1`).
6. Ждёт 10 с, проверяет `pidof <pkg>` (иначе падает с `logcat.txt`, пробуя `monkey` как fallback); проверяет `foreground.txt` на присутствие пакета; снимает `screen.png`, `uiautomator` (`dump.xml`, если debuggable), `logcat.txt`, `meta.txt` (timestamp, runner/serial, apk, sha256 APK, package/component, pid).
7. Ищет в `logcat.txt` `FATAL EXCEPTION|AndroidRuntime: FATAL|ANR in |Fatal signal|Process .* has died` → падает с `crash.txt`. Успех: `SMOKE OK: <pkg> запущен (pid=...)`.

Примеры реальных прогонов:
- `artifacts/android-20261229-221700/` — Linthra APK на Tinydroid (`io.github.thezupzup.linthra`, pid 4321, `screen.png`, без FATAL) — подтверждает работу раннера/скрипта.
- `artifacts/android-20261229-224537/` — **PixelPlayer release APK v1.0.0-alpha.40** на Tinydroid: `apk_sha256=0d94699b…`, `package=com.pixel.player`, pid 4321, `am start` ok/COLD, `screen.png` 94 КБ, без FATAL/ANR.
- `artifacts/android-20261229-230549/` — повторный smoke release APK `com.pixel.player` (resolved component `com.pixel.player/.AppIconDefault` → фактическая `com.pixel.player/.MainActivity`, pid 4321, без FATAL).
- `artifacts/android-20261229-230039/` — **debug universal апстрима** (`artifacts/apk/PixelPlayer-debug-1.0.0-universal.apk`, `d8748788…`, `package=com.pixel.player.debug`, component `com.pixel.player.debug/com.pixel.player.AppIconDefault` → `com.pixel.player.MainActivity`, pid 4321, `SyncWorker` стартует, без FATAL).
- `artifacts/avd-segfault.log` — лог падения AVD `Joty_API34` (SIGSEGV 139). Старый каталог `artifacts/android-20261229-223208/` удалён.

## adb: logcat, скриншоты, uiautomator

```bash
export ANDROID_HOME="$HOME/Android/Sdk"; ADB="$ANDROID_HOME/platform-tools/adb"; PKG=fun.r4r1ty.ponify
SERIAL=localhost:5555   # Tinydroid (рабочий раннер; AVD на этом хосте не стартует)
COMPONENT="$("$ADB" -s "$SERIAL" shell cmd package resolve-activity --brief -a android.intent.action.MAIN -c android.intent.category.LAUNCHER "$PKG" | tr -d '\r' | grep -E '^[^ ]+/[^ ]+$' | tail -n 1)"
# ожидается fun.r4r1ty.ponify/com.pixel.player.MainActivity (не $PKG/.MainActivity!);
# у activity-alias resolve может вернуть alias (как у апстрима .AppIconDefault) — фактическая Activity в am_start/foreground
"$ADB" -s "$SERIAL" logcat -c
"$ADB" -s "$SERIAL" shell am start -W -n "$COMPONENT"
# проверять pidof и вывод am start: код возврата 0 бывает и при Error type 3
"$ADB" -s "$SERIAL" logcat -d -s Spotik:V AndroidRuntime:E > artifacts/logcat.txt
"$ADB" -s "$SERIAL" exec-out screencap -p > artifacts/screen.png
"$ADB" -s "$SERIAL" shell uiautomator dump /sdcard/window.xml
"$ADB" -s "$SERIAL" pull /sdcard/window.xml artifacts/dump.xml
"$ADB" -s "$SERIAL" shell dumpsys activity activities | grep -E 'mResumedActivity|topResumedActivity' | head -5
"$ADB" -s "$SERIAL" shell pm grant "$PKG" android.permission.READ_MEDIA_AUDIO
"$ADB" -s "$SERIAL" shell dumpsys activity services | grep -i spotik
"$ADB" -s "$SERIAL" shell dumpsys jobscheduler | grep -i -A5 spotik
```

- Для release APK `uiautomator dump` может не работать (не debuggable) — это ожидаемо, фиксировать в отчёте.
- Логи приложения: тег `Spotik` (Timber; внутреннее legacy-имя), в release `ReleaseTree` пропускает WARN/ERROR; `adb logcat -s Spotik:V AndroidRuntime:E`.
- В логах **не должно быть** Bearer-токена, `Authorization`, полных URL с токеном, cookies, паролей; токен только в заголовке, `redactHeader("Authorization")`.
- Для эмулятора локальный сервер: `adb reverse tcp:8787 tcp:8787` + URL `http://127.0.0.1:8787` (только debug opt-in) или `10.0.2.2:<port>`.

## Серверные, контрактные и Python-тесты

```bash
# Go-сервер: unit + httptest, race
cd /home/alex/dev/spotik/server
go build ./... && go vet ./...
go test ./...
go test -race ./...

# Фетчер
cd /home/alex/dev/spotik/fetcher
go test ./... && go vet ./... && go build ./...

# Python-инструменты
cd /home/alex/dev/spotik
tools/.venv/bin/python -m pytest tools/tests -q
# либо: uv run --with pytest pytest tools/tests -q
```

Покрытие тестами (по README):

- **server:** `internal/protocol` — валидация `set`/полей/путей/секретных ключей, HLC, тест-векторы `docs/protocol-test-vectors.json` (v1) и `protocol-test-vectors-v2.json` (v2, 11 кейсов, включая `album_completion`, `album_artist: null`, сборники), включая независимость от порядка операций, парсинг реального `catalog.jsonl` и `album-completion.jsonl` (42 альбома / 416 записей); `internal/store` — токены (ротация/отзыв/персистентность), идемпотентность `op_id`, пагинация `since/limit`, `AllOpsWithSeq`, backup; `internal/api` — `/healthz` (`0.3.0`, `protocol: 2`, `features: ["album_completion","artwork","lyrics"]`), `/v1/time`, auth (401/403, отзыв, `device_id` из токена/mismatch), идемпотентность батча и дубли `op_id` внутри батча, атомарность, пагинация, валидация (400, trailing JSON, будущий `ts`/`deleted_at` → 400), лимиты (500/1 MiB → 413, в т.ч. chunked, bounded drain/Connection: close на реальном сервере), snapshot/delete/restore/конфликты, кэш снимка по `max_seq`, `last_seen_at`, HTTP-логи без токенов, rate limiter (429 + `Retry-After`, раздельные bucket'ы, восстановление, отключение `0`, eviction/cleanup, конкурентность, XFF trusted/untrusted и разбор цепочки); `cmd` — идемпотентный импорт (`import-catalog` — с 0.3.0 принимает `artwork_url`/`lyrics`, только non-null в `add`; `import-album-completion`, детерминированный `op_id="album-completion:<track_id>:<sha16>"`, ULID), валидация `artwork_url`/`lyrics` (LWW/tie/null/delete-restore/канонический JSON), `ts` импорта, revoke → рестарт с bootstrap-токенами остаётся 403, лишние аргументы `token list/revoke`; `go test`/`-race` зелёные.
- **fetcher:** `go test ./...` полностью герметичные (без сети/реальных загрузок): config, sanitize, manifest, state, importer, verify (фейковые `ffprobe`/`ffmpeg`/`flac` в PATH), qbit/slskd `httptest`-моки (включая add-running → filelist → stop → filePrio → start, `.torrent`-URL `ListHashes`, cleanup-state `torrent_hash`/`cleanup_hash`, seeding off), executors (выбор файлов торрента, yt-dlp фейковый скрипт + `youtube.proxy`/`PONIFY_YOUTUBE_PROXY`, `soundcloud` lossy-only, slskd, http Range/416/лимиты, `IsLosslessFormat`), engine (сквозные сценарии, dry-run, backoff, fallback, lossy/lossless, path traversal, отсутствие секретов), cmd.
- **tools:** `test_build_catalog.py`, `test_build_manifest.py` (включая `--sources sources.jsonl`), `test_m3u.py`, `test_verify_audio.py`, `test_protocol_compat.py`, тесты `build_album_completion`, `test_fetch_artwork.py` (9 тестов), `fetch_lyrics`; **123 pytest passed**; `test_protocol_compat.py` прогоняет чанки `initial-ops-NNN.json` (лимиты ≤500/≤1 MiB, `ParseWireOp`/`ParseSet`, сверка полей каталога с `ParseCatalog`) через реальный Go-валидатор `server/internal/protocol` (`go test -overlay`, без изменения `server/`). Бинарные аудиофикстуры не хранятся — `verify_audio` генерирует их через `ffmpeg` во временной папке.

**Кросс-тест протокола:** один и тот же файл `docs/protocol-test-vectors.json` (8 кейсов v1) и `docs/protocol-test-vectors-v2.json` (11 кейсов v2) обязаны проходить Go-сервер, Python-кросс-тест, Android JUnit (`SpotikReducer`; v1/v2 включены в P0–P7 (ACCEPT)), Linux `commonTest`/`desktopTest` (`reducer.kt`/Rust). Изменение протокола = обновление `docs/protocol.md` + векторов + тестов всех сторон (после ACCEPT).

## Linux-сборка и тесты

```bash
export JAVA_HOME=/usr/lib/jvm/java-21-openjdk   # или ~/.jdks/temurin-21.0.13+2
export PATH="$JAVA_HOME/bin:$PATH"
cd /home/alex/dev/spotik/app-linux   # форк Rustify (после spike T11R/P0)
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:packageDistributionForCurrentOS
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :sharedUi:desktopTest :shared:desktopTest
cargo test --locked --manifest-path core_engine/Cargo.toml --features desktop-audio,media-controls,secure-store
# запуск на niri:
desktopApp/build/compose/binaries/main/app/Rustify/bin/Rustify > artifacts/linux-run.log 2>&1 &
grim artifacts/linux-screen.png; playerctl -l
```

- Headless UI-проверки — через `xvfb-run`/`weston --backend=headless` (если применимо); скриншоты — `grim` (niri/Wayland) или `import`; логи — в файл `artifacts/linux-run.log`.
- Тесты `spotik-core` (KMP): `commonTest`/`desktopTest` — тест-векторы, HLC, reducer, M3U, path validation; Android-таргет — те же векторы в `testDebugUnitTest`.
- Etalon: `linux-player-integration.md` §11 (7 пунктов), spike — §13.
- Для Looper: Flutter 3.50.1, `package.sh linux --build`, `flutter test` (в апстриме тестов нет — писать), Android-совместимость не требуется.

## E2E-сценарии

**Сервер + клиенты (реализовано: `scripts/e2e.sh`, `scripts/e2e_client.py`, `scripts/e2e_probe.py`, `scripts/e2e_fixtures.py`; базовый сценарий описан в `ARCHITECTURE.md` §8.4 и `linux-player-integration.md` §11):**

Запуск: `scripts/e2e.sh` (герметично, только loopback 127.0.0.1, внешняя сеть не нужна, ~39–44 с; `KEEP_TMP=1` оставляет временный каталог для отладки; повторный запуск безопасен — свободные порты с retry, tmp-БД/библиотеки, `GOCACHE=$TMP/gocache`, cleanup процессов и tmp; SIGINT/SIGTERM завершают с кодом 130/143 и записью FAIL в checks). Результат — `artifacts/e2e-<YYYYMMDD-HHMMSS>-<pid>/`: `report.md` (формируется после финального security-scan; его PASS/FAIL входит в `checks.tsv`/`security-scan.json`), `checks.tsv`, `server.log`, `rate-server.log`, `client-*.log`, `fetcher-B.log`, `http-summary.json`, `security-scan.json`; exit 0 только при всех PASS. **Статус: ACCEPT** — 25 треков (20 FLAC + 5 Opus), PASS=51/FAIL=0, 5+2 прогонов без флейков; e2e-клиент — тестовый (полевой LWW не реализован, ops идут по `seq` сервера); GUI/Android/VDS в E2E не входят.

`scripts/linux-e2e.sh` — живой L3 E2E продакшн-JVM CLI (app-image `Ponify`/`ponify-linux`): **ACCEPT**, PASS=36/FAIL=0 (сервер 0.3.0, schema 3; ~38 с; `artifacts/linux-l3-e2e-20261230-183607/report.md`); 2–3 клиента (`linux-a`, `android-b`, свежий `linux-c`), импорт 25 треков, точные per-field клоки через replay `since=0`, скан 25 файлов, M3U, `wanted=25` и mock-fetcher, tombstone → trash → свежий C не воскрешает, restore, 401/429/офлайн-outbox, статические проверки `app-linux/packaging/systemd/ponify-sync.{service,timer}` и `config.example.json`, запуск CLI из app-image без `java` в PATH, скан секретов; артефакты `artifacts/linux-l3-e2e-<timestamp>/`.

1. Сборка `server/ponify-syncd` и `fetcher/ponify-fetcher` в tmp; tmp-SQLite, свободные порты, библиотеки A/B/C и state-каталоги (реальные `~/Music`, `~/.config`, БД не трогаются); токены — только в tmp-файлах 0600.
2. Каталог-фикстура: 20 liked-only (FLAC) + 5 top/`top2026` (Opus) из `catalog.jsonl` с сохранением полей/алиасов; `import-catalog` дважды (`accepted=25/duplicates=0`, затем `accepted=0/duplicates=25`); `/healthz` → `protocol=2`, `features=["album_completion","artwork","lyrics"]` (сервер 0.3.0); `verify_audio.py` на FLAC и Opus.
3. Клиент A (`linux-a`): первый синк строго `GET /v1/snapshot?include_deleted=1`, 25 update-ops (path/format/size_bytes/sha256/duration_ms), повторная отправка реальной op → `duplicates`, повторный синк без ops; M3U `liked_newest`/`liked_oldest`/`top_2026` с абсолютными существующими путями, `missing.m3u8` с абсолютными ожидаемыми путями (сверяется с `wanted.json`), `wanted.json` с относительными путями/причинами — в `state_dir/playlists`. Клиент B (`android-b`, пустая библиотека): первый синк с `include_deleted=1`, 25 треков в состоянии, `wanted=25`, пустые M3U.
4. Докачка: API `add` нового трека с `source.type=http` на локальный `python -m http.server`; реальный прогон `ponify-fetcher sync --server ... --only ...` → файл в `library-B`, state `done`, sha256/format/duration проверены; B синк → outbox `update` с `path/sha256/size_bytes`; A синк увидел трек и update от B.
5. Tombstone/trash/restore: удаление локального файла X → delete-op; явный `delete` Y через клиент → B переносит файл в `<state_dir>/trash/<track_id>/<имя>` вне `library-B`, скрывает из active/`wanted`, повторный скан не создаёт `add` (tombstone-защита, `trash` не сканируется); свежий клиент C с файлами X и Y на диске и пустым состоянием после `include_deleted=1` переносит их в `trash` и не воскрешает; `restore` Y через A → B возвращает файл из `trash` и активирует трек (у A Y в `wanted`).
6. Ошибки/лимиты: 401 (без/битый токен), 403 `token_revoked` (временный токен + revoke; клиентский sync при 401/403 → код 2, `auth_error`, без ретраев), 403 `device_mismatch`, 400 `invalid_op` (атомарность батча — seq/снимок не меняются), 413 `payload_too_large` (>1 MiB: Content-Length с полным телом и chunked через `http.client`, `Connection: close`, по 3 повтора; ретрай только при обрыве соединения как страховка), 400 `too_many_ops` (>500), 429 + `Retry-After` на отдельном сервере с `--rate-limit-*-per-min 30 --rate-limit-*-burst 1` (ip и device bucket; клиент ждёт и успешно завершает синк), офлайн-outbox (сервер остановлен → add в outbox, код 3 → рестарт → доставка). Основной сервер запускается с высокими лимитами, чтобы длинный сценарий не упирался в дефолтный IP-лимит; лимиты проверяются на выделенном инстансе.
7. Проверки: финальная проверка `server.log`, `rate-server.log`, клиентских логов, `fetcher-B.log`, mock HTTP лога и артефактов на значения токенов, заголовки авторизации, пароли и куки — отдельный PASS в `checks.tsv`, `security-scan.json`; token-файлы 0600; `http-summary.json` и `report.md` в артефактах (отчёт генерируется после security-scan и сам проверяется на секреты до записи). Ограничения: `e2e_client.py` — тестовый клиент (state JSON, HLC observe и offset с RTT/2 есть, но полевой LWW по тройке `(ts, device_id, op_id)` не реализован — ops применяются в порядке `seq` сервера); GUI/`playerctl`/`grim`, Android-раннер и реальный VDS в E2E не входят; access-лог сервера пишет `path` без query, поэтому `include_deleted=1` подтверждается клиентским логом/состоянием и серверным сравнением `snapshot` (`include_deleted=0` vs `1` после tombstone).

**E2E-тестеры (6 аспектов, независимые прогоны, все PASS):** (1) логин/авторизация/доступ — PASS (`artifacts/e2e-tester-auth-20261230-043126/REPORT.md`: токены/ротация/revoke/bootstrap, 401/403/429, SQLite-хэши, token-file 0600); (2) сервер/протокол синхронизации — PASS (`artifacts/e2e-tester-server-20261230-043127/report.md`: импорт 1745 + 416, `/healthz` v2, snapshot/tracks/ops, LWW/tie-break, 413, рестарт/backup/restore, 48/48 сверок `docs/API.md`, Go-тесты); (3) масштаб/производительность — PASS (`artifacts/e2e-tester-scale-20261230-043230/report.md`: импорт 1745+416, 20 000 ops push 0.65 с ~30.9k ops/s, snapshot 6869 треков 0.25 с, pull 22 161 ops 0.12 с, 4 параллельных клиента без `database is locked`, RSS 75–90 МБ, M3U 0.17 с); (4) добавление треков — PASS (`artifacts/e2e-tester-tracks-20261230-051211/`: `scripts/linux-e2e.sh` PASS=36, `scripts/e2e.sh` PASS=51, сканер/ISRC/ULID/M3U/trash/restore, ДСН `import-catalog` 1745 + `import-album-completion` 416, `build_manifest --sources` 1030/640/15/60 и alt_sources 3061, Android targeted 61 тест); после 0.3.0 — дополнительные прогоны `scripts/e2e.sh` PASS=51 (artifacts/e2e-20261230-180618-1584928) и `scripts/linux-e2e.sh` PASS=36; (5) прослушивание/плеер — PASS после фикса Shuffle/Repeat (`artifacts/e2e-tester-playback-20261230-051247/REPORT.md` — первый прогон FAIL по Shuffle; `artifacts/e2e-tester-playback-recheck-20261230-060507/REPORT.md` — PASS: Ponify Linux GUI на nested niri, скан 7 треков, MP3/Opus/FLAC звук через PipeWire (peak/rms), пауза/продолжение, next/prev, MPRIS `fun.r4r1ty.ponify`, «В любимые»/«Очередь»/«Текст»; Android на Tinydroid декодирует FLAC/Opus, `onIsPlayingChanged=true`; cargo decode 10/10); (6) стиль/UI — PASS (`artifacts/e2e-tester-style-20261230-052212/REPORT.md`: 48 Light + 48 Dark ролей совпали с Android `Color.kt`, AMOLED 10/10, seed `#6C4FF5`, Shapes/MaterialShapes/Roboto Flex/15 стилей, фоны скриншотов `#141318`/`#FDF8FF`/`#000000`, бренд Ponify, маскот, сайт 200, репо public).

**Android E2E (локальный сервер):** см. `05-ANDROID-APP.md` §13 — первый синк (**`GET /v1/snapshot?include_deleted=1`**, 1745/1869 треков + tombstone → «Любимые» 1743), `artwork_url`/`lyrics` и feature-gating (Room v3), локальный файл → outbox → сервер, второе устройство → pull → докачка → `Music/Ponify` → MediaStore/скан/M3U, tombstone/restore (авто-`add` для известного tombstone запрещён), ошибки, M3U через SAF, загрузчик (T10 ACCEPT: P7 HTTP/верификатор/MediaStore writer/worker ACCEPT; P8 YouTube/торрент/Soulseek не начат).

**Реальный VDS — только после локальных тестов и ACCEPT:** деплой по runbook `04-SERVER-AND-DEPLOY.md`, healthcheck, тестовые токены, проверка rate limit/401/403, откат.

## Артефакты и логи

- Всё складывать в `artifacts/<компонент>-<timestamp>/` или `artifacts/<timestamp>/` (gitignored): логи сборки (`build.log`), `logcat.txt`, `screen.png`, `dump.xml`, `meta.txt`, `tinydroid.log`/`avd.log`, `linux-run.log`, `linux-screen.png`, `build.txt`, `devices.txt`, результаты тестов/отчёты, скриншоты.
- Имена существующих артефактов: `artifacts/android-20261229-221700/` (Linthra smoke), `artifacts/android-20261229-224537/`, `...230039/`, `...230549/` (PixelPlayer release/debug апстрима на Tinydroid, smoke OK), `artifacts/apk/` (APK Linthra, PixelPlayer release arm64 и debug universal `PixelPlayer-debug-1.0.0-universal.apk`), `artifacts/bootstrap-report.md` (T1-fix/bootstrap, включая сборку апстрима из исходников), `artifacts/pilot-10/` (T8: `music/` 10 файлов, `verify/` 10 JSON, `report.md`, `sources.jsonl`), `artifacts/e2e-*/` (E2E ACCEPT: `report.md`, `checks.tsv`, логи, `http-summary.json`, `security-scan.json`), `artifacts/pixelplayer-mirror-init.gradle`, `artifacts/vds-audit.md` (T6). Каталога `android-20261229-223208` больше нет; `artifacts/pilot-10/torrents/` удалён после пилота. `artifacts/` в `.gitignore`.
- **Android (форк `app/`, P0–P7 + ребрендинг + artwork/lyrics ACCEPT):** полный unit-прогон **619 suites / 4686 tests** (0 failures/errors/skipped; Spotik — **35 suites / 228 тестов**), androidTest на Tinydroid **8 tests OK** (FLAC/MP3/Opus теги, миграция 1→2→3), lint **0 errors**, release unsigned собирается, APK `ponify-android-artwork-fix-debug-universal.apk` sha256 `98a47201…f606`, коммит `7e46cb7a3`, smoke Tinydroid `SMOKE OK`; P1–P7 приняты (P7 — HTTP-докачка/верификатор/MediaStore writer/worker); P7+ — artwork/lyrics (Room v3, `SpotikCoverDownloader`, теги `LYRICS`+Front Cover, обложки Coil); P8/P9 не начаты; device-smoke MediaStore/SAF на реальном телефоне — open.
- **Логи без секретов:** не логировать токены/`Authorization`/cookies/пароли/ARL/`client_secret`; маскировать `<скрыто>`; в тестах проверять, что синтетический секретный маркер отсутствует в логах. Уровни: `error` — сбои, `warn` — recoverable, `info` — операции, `debug`/`trace` — подробности. Сервер — JSON (`slog`) в stderr; Android — Timber тег `Spotik` (внутреннее имя); Linux — тег `[Ponify]` (`SpotikLog`, внутреннее имя класса) + `~/.local/state/ponify/app.log`; Rust — `tracing`/`log`; Python — `logging` в stderr.
- Обязательно логировать вход/выход/ветки/ошибки/длительности операций (правило проекта), но без секретов и без «шумных» tautological-комментариев.

## Ревьюер-гейт и приёмка

1. Исполнитель делает задачу в отдельной ветке/папке (не ломая принятое), пишет код + тесты + логи, собирает артефакты.
2. Сдаёт результат **ревьюеру** (`code-reviewer`/профильный ревьюер): проверка на баги, гонки, безопасность (утечки секретов), регрессии, соответствие `docs/spec/*` и `docs/protocol.md`, наличие тестов.
3. Только после **ACCEPT** ревьюера оркестратор/приёмка обновляет статус задачи (pending → accepted), `09-ROADMAP-AND-TASKS.md`, `CHANGELOG.md`; при замечаниях — цикл исправлений.
4. **Pending не считается accepted.** Если задача в работе/ждёт ревью — так и писать в отчёте и документах.
5. Спорные архитектурные изменения — через ADR/открытый вопрос (`10-OPEN-QUESTIONS.md`), не «по ходу».
6. Коммит после ACCEPT (если Алексей просил/разрешил коммиты) — см. §Git-правила.

## Git-правила

- Репозиторий Ponify — git-репозиторий (`r4r1ty-tech/ponify`, ветка `main`); форки `app/` (`r4r1ty-tech/ponify-player`, ветка `spotik`) и `app-linux/` (`r4r1ty-tech/ponify-linux`) — отдельные репозитории с `upstream` remote (ветка форка `spotik` — внутреннее имя).
- **Коммиты — только по просьбе Алексея** (или после ACCEPT, если это правило проекта для конкретного репо); никогда не менять `git config`.
- Сообщения коммитов — **только по-русски**, по стилю репозитория, через HEREDOC, кратко «зачем» (1–2 предложения); **без** трейлеров `Co-authored-by: Cursor/Claude/AI`, `Made-with`, `Generated by`.
- **Не пушить** без явной просьбы; не использовать интерактивные флаги (`-i`); никаких деструктивных операций (`reset --hard`, `push --force`, `clean -fd`) без явной просьбы; не пропускать хуки.
- Не коммитить секреты, `.env`, `local.properties`, `keystore.properties`, `artifacts/`, `.venv/`, `*.tmp`, `cookies`, токены; проверять `git status`/`git diff` перед коммитом.
- В форках сохранять `LICENSE`, `THIRD_PARTY_NOTICES.md`, атрибуцию апстрима; не переименовывать апстрим-теги/remote.

## Стиль кода и логирования

- **Языки:** системное (CLI/утилиты/демоны/TUI) — Rust по общим правилам, но фактические базы: сервер/фетчер — **Go 1.27** (принято, stdlib/минимальные зависимости), Android — **Kotlin/Compose**, Linux — **Kotlin/Compose + Rust core**, инструменты — **Python 3.11+ stdlib**; в существующем проекте — на его языке.
- **Go:** `gofmt`, `go vet`, `go test -race`, структурированные логи `log/slog` JSON в stderr, ошибки с контекстом, секреты не логировать, `context` отмена, `flock`/атомарная запись state (tmp+fsync+rename), никаких `panic` в обработке запросов (recovery middleware), пути валидировать.
- **Kotlin/Compose:** JUnit Jupiter, Timber (не `android.util.Log`), `navigateSafely`, `ImmutableList`, `kotlinx.serialization` для протокола, `explicitNulls=false`, тег `Spotik` (внутреннее имя), без хардкода строк (ru/en ресурсы), не менять `PixelPlayerDatabase` (своя `SpotikDatabase`), guardrails апстрима не ломать.
- **Rust (`core_engine`):** `cargo fmt`, `cargo clippy`, `cargo test`, `tracing`/`log`, без `unwrap` в библиотечном коде, без секретов в `Debug`.
- **Python (`tools/`):** stdlib, логирование в stderr, `--json` вывод в stdout, атомарная запись, коды возврата 0/1/2, тесты pytest, никаких системных pip-пакетов вне venv/uv.
- **Логирование (общее правило):** каждый чих программы логируется (вход/выход/ветки/ошибки/длительность), но **никогда** не логируются секреты; тесты проверяют отсутствие синтетических маркеров; документация — отдельно от кода (этот сборник).
- **Секреты:** только env/файлы 0600/Keystore/Secret Service; примеры env — без реальных значений; не печатать токены в вывод команд (`token add` — в файл 0600, stdout только токен).

## Чек-лист исполнителя перед сдачей

- [ ] Код/документ соответствует `docs/spec/*`, `docs/protocol.md` (если менялся контракт — обновлены векторы и тесты всех сторон).
- [ ] Тесты зелёные: `go test ./...`/`-race`, `pytest`, `:app:testDebugUnitTest`, `:sharedUi:desktopTest`/`cargo test` — по затронутой части.
- [ ] Сборка проходит: `go build ./...`/`go vet`, Gradle assemble, RPM/jpackage — по затронутой части.
- [ ] Логи структурированные, без секретов (приложен тест/проверка).
- [ ] Артефакты (логи, скриншоты, `meta.txt`) лежат в `artifacts/<timestamp>/`.
- [ ] Секреты/ключи/`keystore.properties`/`.env` не в репозитории; `.gitignore` актуален.
- [ ] Статус честный: pending/in progress/open, а не «accepted» без ACCEPT ревьюера.
- [ ] Git: коммиты только по просьбе, сообщения по-русски, без AI-трейлеров, не запушено.
- [ ] Отчёт: что сделано, что не сделано/открыто, как проверено, где артефакты.
