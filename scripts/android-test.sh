#!/usr/bin/env bash
# Ponify: автономный smoke-тест Android APK на Tinydroid (основной) или AVD (эталон).
# Поднимает раннер, ставит APK, чистит и снимает logcat, делает скриншот/dump,
# складывает всё в artifacts/android-<timestamp>/ и возвращает ненулевой код при падении.
#
# Примеры:
#   scripts/android-test.sh                              # авто: локальная сборка PixelPlayer или release APK PixelPlayer
#   scripts/android-test.sh --apk path/to/app-debug.apk
#   scripts/android-test.sh --apk path/to/app-debug.apk --package fun.r4r1ty.ponify --activity com.pixel.player.MainActivity
#   scripts/android-test.sh --runner avd --avd Joty_API34
#   scripts/android-test.sh --keep                       # не останавливать раннер после теста
#
# ВАЖНО: у форка applicationId = fun.r4r1ty.ponify (debug: fun.r4r1ty.ponify.debug),
# namespace = com.varuna.rustify, поэтому компонент запуска —
# fun.r4r1ty.ponify/com.varuna.rustify.MainActivity (или с .debug).
# Скрипт разрешает компонент через `cmd package resolve-activity --brief` (или берёт --activity),
# НЕ полагается на код возврата `am start` (он бывает 0 при Error type 3) и проверяет pidof.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Android/Sdk}"
ADB="${ADB:-$ANDROID_HOME/platform-tools/adb}"
EMULATOR="${EMULATOR:-$ANDROID_HOME/emulator/emulator}"
TINYDROID="${TINYDROID:-$HOME/.local/share/tinydroid/tinydroid-linux-x86_64/tinydroid}"
PACKAGE="${PACKAGE:-}"
# Явный класс activity (например com.varuna.rustify.MainActivity); пусто — разрешить через PackageManager.
MAIN_ACTIVITY="${MAIN_ACTIVITY:-}"
DEFAULT_ACTIVITY="com.varuna.rustify.MainActivity"
RUNNER="${RUNNER:-auto}"            # auto | tinydroid | avd
APK="${APK:-}"
AVD_NAME="${AVD_NAME:-Joty_API34}"
AVD_GPU="${AVD_GPU:-off}"           # swiftshader_indirect на этом ноуте падает SIGSEGV (см. отчёт)
TINYDROID_PORT="${TINYDROID_PORT:-18080}"
ADB_PORT="${ADB_PORT:-5555}"
BOOT_TIMEOUT="${BOOT_TIMEOUT:-180}"
KEEP="${KEEP:-0}"
# PixelPlayer v1.0.0-alpha.40: релизные APK только arm64-v8a / armeabi-v7a (x86_64 нет).
PIXELPLAYER_VERSION="${PIXELPLAYER_VERSION:-v1.0.0-alpha.40}"
PIXELPLAYER_APK="${PIXELPLAYER_APK:-PixelPlayer-1.0.0-alpha.40-900040-arm64-v8a.apk}"
TS="$(date +%Y%m%d-%H%M%S)"
ART="$ROOT/artifacts/android-$TS"
STARTED_RUNNER=""
TINYDROID_PID=""
SERIAL=""

log()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mWARN:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31mERROR:\033[0m %s\n' "$*" >&2; exit 1; }

while (($#)); do
  case "$1" in
    --apk) APK="${2:?}"; shift 2 ;;
    --runner) RUNNER="${2:?}"; shift 2 ;;
    --avd) AVD_NAME="${2:?}"; shift 2 ;;
    --package) PACKAGE="${2:?}"; shift 2 ;;
    --activity) MAIN_ACTIVITY="${2:?}"; shift 2 ;;
    --timeout) BOOT_TIMEOUT="${2:?}"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
    *) die "неизвестный аргумент: $1" ;;
  esac
done

[ -x "$ADB" ] || die "adb не найден: $ADB (SDK: $ANDROID_HOME)"
mkdir -p "$ART"

cleanup() {
  local rc=$?
  if [ "$KEEP" = 1 ]; then
    log "Раннер оставлен запущенным (--keep); артефакты: $ART"
    exit $rc
  fi
  if [ -n "$SERIAL" ] && [ "$SERIAL" != "localhost:$ADB_PORT" ]; then
    "$ADB" -s "$SERIAL" emu kill >/dev/null 2>&1 || true
  fi
  if [ "$STARTED_RUNNER" = tinydroid ] && [ -n "$TINYDROID_PID" ]; then
    kill "$TINYDROID_PID" >/dev/null 2>&1 || true
    sleep 1
    kill -9 "$TINYDROID_PID" >/dev/null 2>&1 || true
  fi
  exit $rc
}
trap cleanup EXIT

download_apk() {
  local dir="$ROOT/artifacts/apk"
  local out="$dir/$PIXELPLAYER_APK"
  mkdir -p "$dir"
  if [ ! -s "$out" ]; then
    log "Скачивание готового APK PixelPlayer $PIXELPLAYER_VERSION ($PIXELPLAYER_APK) для быстрой проверки" >&2
    curl -fL --retry 5 --retry-all-errors -o "$out.part" \
      "https://github.com/PixelPlayerHQ/PixelPlayer/releases/download/${PIXELPLAYER_VERSION}/${PIXELPLAYER_APK}" >&2
    mv "$out.part" "$out"
  fi
  printf '%s' "$out"
}

detect_package() {
  local aapt=""
  local d
  for d in "$ANDROID_HOME"/build-tools/*/aapt2 "$ANDROID_HOME"/build-tools/*/aapt; do
    [ -x "$d" ] && aapt="$d"
  done
  if [ -n "$aapt" ]; then
    local pkg
    pkg="$("$aapt" dump badging "$APK" 2>/dev/null | sed -n "s/^package: name='\([^']*\)'.*/\1/p" | head -1 || true)"
    if [ -n "$pkg" ]; then printf '%s' "$pkg"; return 0; fi
  fi
  printf '%s' "fun.r4r1ty.ponify"
}

ensure_apk() {
  if [ -n "$APK" ]; then
    [ -s "$APK" ] || die "APK не найден: $APK"
    return 0
  fi
  local built
  for built in \
    "$ROOT/artifacts/apk/ponify-unified-debug-universal.apk" \
    "$ROOT/app-linux/app/build/outputs/apk/debug/app-universal-debug.apk" \
    "$ROOT/app/app/build/outputs/apk/debug/app-debug.apk" \
    "$ROOT/app/build/outputs/apk/debug/app-debug.apk" \
    "$ROOT/app/app/build/outputs/apk/debug/app-arm64-v8a-debug.apk"; do
    if [ -s "$built" ]; then
      APK="$built"; log "Использую локальную сборку: $APK"; return 0
    fi
  done
  APK="$(download_apk)"
  log "Использую release APK: $APK"
}

start_tinydroid() {
  log "Запуск Tinydroid (serve :$TINYDROID_PORT, adb :$ADB_PORT, --net, --no-stats)"
  [ -x "$TINYDROID" ] || return 1
  if "$ADB" devices | grep -q "^localhost:${ADB_PORT}[[:space:]]*device"; then
    log "Tinydroid уже подключён по adb"
    SERIAL="localhost:$ADB_PORT"
    return 0
  fi
  if ! ss -ltn 2>/dev/null | grep -q ":$ADB_PORT "; then
    nohup "$TINYDROID" --serve "$TINYDROID_PORT" --net --adb "$ADB_PORT" --no-stats --log 4 \
      > "$ART/tinydroid.log" 2>&1 &
    TINYDROID_PID=$!
    STARTED_RUNNER=tinydroid
    for _ in $(seq 1 30); do
      ss -ltn 2>/dev/null | grep -q ":$ADB_PORT " && break
      sleep 1
    done
  fi
  "$ADB" connect "localhost:$ADB_PORT" >/dev/null 2>&1 || true
  for _ in $(seq 1 20); do
    if "$ADB" devices | grep -q "^localhost:${ADB_PORT}[[:space:]]*device"; then
      SERIAL="localhost:$ADB_PORT"
      return 0
    fi
    sleep 1
  done
  warn "Tinydroid не поднял adb на localhost:$ADB_PORT"
  return 1
}

start_avd() {
  log "Запуск AVD $AVD_NAME headless (gpu=$AVD_GPU)"
  [ -x "$EMULATOR" ] || return 1
  "$EMULATOR" -list-avds | grep -qx "$AVD_NAME" || { warn "AVD $AVD_NAME не найден"; return 1; }
  nohup "$EMULATOR" -avd "$AVD_NAME" -no-window -no-audio -no-snapshot -no-boot-anim \
    -memory 2048 -gpu "$AVD_GPU" -netdelay none -netspeed full \
    > "$ART/avd.log" 2>&1 &
  STARTED_RUNNER=avd
  local dev="" b
  for _ in $(seq 1 "$BOOT_TIMEOUT"); do
    if ! pgrep -f "emulator.*-avd $AVD_NAME" >/dev/null 2>&1; then
      warn "Эмулятор завершился до загрузки (см. $ART/avd.log)"
      return 1
    fi
    dev="$("$ADB" devices | awk '/^emulator-/{print $1}' | head -1)"
    if [ -n "$dev" ]; then
      b="$("$ADB" -s "$dev" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r' || true)"
      if [ "$b" = "1" ]; then
        SERIAL="$dev"
        log "AVD загрузился: $SERIAL"
        return 0
      fi
    fi
    sleep 1
  done
  warn "AVD не загрузился за ${BOOT_TIMEOUT}s"
  return 1
}

start_runner() {
  case "$RUNNER" in
    tinydroid)
      start_tinydroid || die "Tinydroid недоступен"
      ensure_apk
      ;;
    avd)
      start_avd || die "AVD недоступен"
      ensure_apk
      ;;
    auto)
      if [ -x "$TINYDROID" ] && start_tinydroid; then
        ensure_apk
      else
        warn "Tinydroid не сработал — пробую AVD $AVD_NAME"
        start_avd || die "Ни Tinydroid, ни AVD не запустились"
        ensure_apk
      fi
      ;;
    *) die "неизвестный runner: $RUNNER" ;;
  esac
}

main() {
  log "Артефакты: $ART"
  start_runner
  log "Устройство: $SERIAL"
  "$ADB" devices -l | tee "$ART/devices.txt"
  timeout 15 "$ADB" -s "$SERIAL" shell getprop ro.build.version.release > "$ART/build.txt" 2>&1 || true
  timeout 15 "$ADB" -s "$SERIAL" shell getprop ro.build.version.sdk >> "$ART/build.txt" 2>&1 || true
  timeout 15 "$ADB" -s "$SERIAL" shell getprop ro.product.model >> "$ART/build.txt" 2>&1 || true
  timeout 15 "$ADB" -s "$SERIAL" shell getprop ro.product.cpu.abi >> "$ART/build.txt" 2>&1 || true

  [ -n "$PACKAGE" ] || PACKAGE="$(detect_package)"
  log "Пакет: $PACKAGE"
  local apk_sha
  apk_sha="$(sha256sum "$APK" | awk '{print $1}')"
  log "Установка APK: $APK ($apk_sha)"
  "$ADB" -s "$SERIAL" install -r "$APK" | tee "$ART/install.txt"
  grep -q "Success" "$ART/install.txt" || die "adb install не вернул Success"

  # Компонент запуска: --activity, иначе resolve-activity launcher-интента
  # (у PixelPlayer это activity-alias .AppIconDefault → IconLauncherActivity), иначе
  # дефолт Ponify-форка fun.r4r1ty.ponify/com.pixel.player.MainActivity.
  local component=""
  local fallback_component="$PACKAGE/$DEFAULT_ACTIVITY"
  if [ -n "$MAIN_ACTIVITY" ]; then
    if [[ "$MAIN_ACTIVITY" == */* ]]; then
      component="$MAIN_ACTIVITY"
    else
      component="$PACKAGE/$MAIN_ACTIVITY"
    fi
  else
    local resolved=""
    resolved="$(timeout 15 "$ADB" -s "$SERIAL" shell cmd package resolve-activity --brief \
      -a android.intent.action.MAIN -c android.intent.category.LAUNCHER "$PACKAGE" 2>/dev/null | tr -d '\r' | grep -E '^[^ ]+/[^ ]+$' | tail -n 1 || true)"
    if [ -n "$resolved" ]; then
      component="$resolved"
    else
      # fallback без action/category (старые прошивки) и затем явный MainActivity
      resolved="$(timeout 15 "$ADB" -s "$SERIAL" shell cmd package resolve-activity --brief "$PACKAGE" 2>/dev/null | tr -d '\r' | grep -E '^[^ ]+/[^ ]+$' | tail -n 1 || true)"
      component="${resolved:-$fallback_component}"
    fi
  fi
  log "Компонент запуска: $component (fallback: $fallback_component)"

  log "Очистка logcat и запуск $component"
  "$ADB" -s "$SERIAL" logcat -c || true
  "$ADB" -s "$SERIAL" shell am force-stop "$PACKAGE" >/dev/null 2>&1 || true

  local started=0
  local am_out=""
  if am_out="$(timeout 30 "$ADB" -s "$SERIAL" shell am start -W -n "$component" 2>&1)"; then
    started=1
  fi
  printf '%s\n' "$am_out" > "$ART/am_start.txt"
  cat "$ART/am_start.txt"
  # `am start` может вернуть 0 даже при ошибке компонента — проверяем текст.
  if printf '%s' "$am_out" | grep -qE 'Error type 3|Error:|does not exist|Unable to find explicit activity'; then
    warn "am start вернул ошибку компонента ($component)"
    started=0
    if [ "$component" != "$fallback_component" ]; then
      log "Пробую явный fallback-компонент $fallback_component"
      if am_out="$(timeout 30 "$ADB" -s "$SERIAL" shell am start -W -n "$fallback_component" 2>&1)"; then
        started=1
      fi
      printf '%s\n' "$am_out" >> "$ART/am_start.txt"
      cat "$ART/am_start.txt"
      if printf '%s' "$am_out" | grep -qE 'Error type 3|Error:|does not exist|Unable to find explicit activity'; then
        warn "fallback-компонент тоже вернул ошибку"
        started=0
      fi
    fi
  fi
  if [ "$started" != 1 ]; then
    warn "am start не сработал — пробую monkey (launcher)"
    timeout 30 "$ADB" -s "$SERIAL" shell monkey -p "$PACKAGE" -c android.intent.category.LAUNCHER 1 \
      > "$ART/monkey_start.txt" 2>&1 || true
    cat "$ART/monkey_start.txt"
  fi
  sleep 10

  local pid
  pid="$("$ADB" -s "$SERIAL" shell pidof "$PACKAGE" 2>/dev/null | tr -d '\r' || true)"
  if [ -z "$pid" ]; then
    warn "Процесс $PACKAGE не найден после am start — пробую monkey как fallback"
    timeout 30 "$ADB" -s "$SERIAL" shell monkey -p "$PACKAGE" -c android.intent.category.LAUNCHER 1 \
      > "$ART/monkey_start.txt" 2>&1 || true
    sleep 8
    pid="$("$ADB" -s "$SERIAL" shell pidof "$PACKAGE" 2>/dev/null | tr -d '\r' || true)"
  fi
  if [ -z "$pid" ]; then
    warn "Процесс $PACKAGE не найден после запуска"
    "$ADB" -s "$SERIAL" logcat -d > "$ART/logcat.txt" 2>&1 || true
    die "APK не запустился (pid пуст); component=$component; logcat: $ART/logcat.txt"
  fi
  log "PID приложения: $pid"

  timeout 20 "$ADB" -s "$SERIAL" shell dumpsys activity activities 2>/dev/null | \
    grep -E 'mResumedActivity|topResumedActivity|ResumedActivity' | head -5 > "$ART/foreground.txt" || true
  local pkg_re="${PACKAGE//./\\.}"
  # Граница пакета: не матчить com.pixel.player внутри com.pixel.player.debug.
  if [ -s "$ART/foreground.txt" ] && ! grep -qE "(^|[^[:alnum:]_.])${pkg_re}(/|[[:space:]]|$)" "$ART/foreground.txt"; then
    warn "Процесс есть (pid=$pid), но $PACKAGE не в топе activity — проверьте $ART/foreground.txt"
  fi
  timeout 30 "$ADB" -s "$SERIAL" shell screencap -p /sdcard/ponify-screen.png >/dev/null 2>&1 || warn "screencap не сработал"
  "$ADB" -s "$SERIAL" pull /sdcard/ponify-screen.png "$ART/screen.png" > "$ART/screencap.txt" 2>&1 || warn "pull screen.png не сработал"
  timeout 30 "$ADB" -s "$SERIAL" shell uiautomator dump /sdcard/ponify-window.xml > "$ART/uiautomator.txt" 2>&1 || warn "uiautomator dump не сработал (release APK не debuggable — это ожидаемо)"
  "$ADB" -s "$SERIAL" pull /sdcard/ponify-window.xml "$ART/dump.xml" >> "$ART/uiautomator.txt" 2>&1 || true

  "$ADB" -s "$SERIAL" logcat -d > "$ART/logcat.txt" 2>&1 || true
  {
    echo "timestamp=$TS"
    echo "runner=$RUNNER serial=$SERIAL"
    echo "apk=$APK"
    echo "apk_sha256=$apk_sha"
    echo "package=$PACKAGE component=$component"
    echo "pid=$pid"
  } > "$ART/meta.txt"
  log "Проверка logcat на FATAL/ANR"
  # Системные "Process ... has died" не считаем падением приложения (может быть посторонний процесс).
  if grep -nE 'FATAL EXCEPTION|AndroidRuntime: FATAL|ANR in |Fatal signal' "$ART/logcat.txt" > "$ART/crash.txt"; then
    cat "$ART/crash.txt"
    die "Обнаружены ошибки в logcat; см. $ART/logcat.txt"
  fi
  rm -f "$ART/crash.txt"

  log "SMOKE OK: $PACKAGE запущен (pid=$pid)"
  ls -lh "$ART"
}

main "$@"
