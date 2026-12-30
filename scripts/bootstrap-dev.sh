#!/usr/bin/env bash
# Ponify: идемпотентный bootstrap окружения разработки (Android + Linux).
# Ничего не ставит в систему без беспарольного sudo; пользовательские тулчейны
# кладёт в $HOME. Повторный запуск безопасен.
#
# База Android-приложения — PixelPlayer (PixelPlayerHQ/PixelPlayer, v1.0.0-alpha.40,
# см. docs/ADR-0002-app-base.md). Его требования:
#   JDK 21, compileSdk 37.1 / targetSdk 37, build-tools 37.0.0 (и 36.0.0),
#   NDK 27.2.12479018, CMake 3.22.1, Gradle wrapper 9.9.4, AGP 9.5.3, Kotlin 2.5.0.
# Flutter 3.47.5 (Linthra) и Rust 1.100.0 больше не нужны для Android-базы —
# оставлены опционально (INSTALL_FLUTTER=1 / INSTALL_RUST=1), если Linux-плеер
# всё же будет на Linthra. Tinydroid v0.11.5 — основной лёгкий Android-раннер.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export ANDROID_HOME="${ANDROID_HOME:-$HOME/Android/Sdk}"
export ANDROID_SDK_ROOT="$ANDROID_HOME"
JDK17="${JDK17:-$HOME/.jdks/jbr-17.0.14}"
JDK21="${JDK21:-$HOME/.jdks/temurin-21.0.13+2}"
INSTALL_FLUTTER="${INSTALL_FLUTTER:-0}"
INSTALL_RUST="${INSTALL_RUST:-0}"
FLUTTER_VERSION="${FLUTTER_VERSION:-3.47.5}"
FLUTTER_SHA256="${FLUTTER_SHA256:-2132e990f236f8d22e7c6314b29a191a95b10d7cbcfec9b4e2e303d996652cbb}"
FLUTTER_DIR="${FLUTTER_DIR:-$HOME/dev/flutter}"
FLUTTER_URL="${FLUTTER_URL:-https://storage.googleapis.com/flutter_infra_release/releases/stable/linux/flutter_linux_${FLUTTER_VERSION}-stable.tar.xz}"
RUST_VERSION="${RUST_VERSION:-1.100.0}"
RUST_TARGETS=(aarch64-linux-android armv7-linux-androideabi x86_64-linux-android i686-linux-android)
ANDROID_PLATFORM="${ANDROID_PLATFORM:-platforms;android-37.1}"
ANDROID_PLATFORM_DIR="${ANDROID_PLATFORM_DIR:-android-37.1}"
ANDROID_PLATFORM_ZIP="${ANDROID_PLATFORM_ZIP:-platform-37.1_r01.zip}"
ANDROID_PLATFORM_SHA1="${ANDROID_PLATFORM_SHA1:-62aeba1ec09c2b1fdf888e79549daf678fa0d75f}"
NDK_VERSION="${NDK_VERSION:-27.2.12479018}"
NDK_ZIP="${NDK_ZIP:-android-ndk-r27c-linux.zip}"
NDK_SHA1="${NDK_SHA1:-090e8083a715fdb1a3e402d0763c388abb03fb4e}"
CMAKE_VERSION="${CMAKE_VERSION:-3.22.1}"
TINYDROID_VERSION="${TINYDROID_VERSION:-v0.11.5}"
TINYDROID_DIR="${TINYDROID_DIR:-$HOME/.local/share/tinydroid}"
CACHE_DIR="${PONIFY_CACHE_DIR:-$HOME/.cache/ponify}"
INSTALL_SYSTEM="${INSTALL_SYSTEM:-auto}"   # auto | never
UPDATE_CMDLINE_TOOLS="${UPDATE_CMDLINE_TOOLS:-never}"  # auto | never (172 МБ; необязательно)
INSTALL_FRB_CODEGEN="${INSTALL_FRB_CODEGEN:-0}"
TENCENT_SDK_MIRROR="${TENCENT_SDK_MIRROR:-https://mirrors.cloud.tencent.com/AndroidSDK}"

log()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mWARN:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31mERROR:\033[0m %s\n' "$*" >&2; exit 1; }

mkdir -p "$CACHE_DIR" "$HOME/.local/bin"
export PATH="$FLUTTER_DIR/bin:$HOME/.local/bin:$HOME/.cargo/bin:$ANDROID_HOME/platform-tools:$ANDROID_HOME/cmdline-tools/latest/bin:$PATH"

# ---------------------------------------------------------------- система
check_system_packages() {
  log "Проверка системных пакетов Fedora (Linux desktop/Flutter — опционально; PixelPlayer Android они не нужны)"
  local pkgs=(clang cmake ninja-build pkgconf-pkg-config gtk3-devel xz-devel libsecret-devel mpv-libs mpv-devel)
  local missing=() p
  for p in "${pkgs[@]}"; do
    rpm -q "$p" >/dev/null 2>&1 || missing+=("$p")
  done
  if ((${#missing[@]} == 0)); then
    log "Все системные пакеты на месте"
    return 0
  fi
  warn "Не хватает системных пакетов: ${missing[*]}"
  if [ "$INSTALL_SYSTEM" = auto ] && sudo -n true 2>/dev/null; then
    log "Есть беспарольный sudo — ставлю недостающее (без обновления всей системы)"
    sudo dnf install -y "${missing[@]}"
  else
    warn "Беспарольного sudo нет — выполните вручную:"
    printf '    sudo dnf install -y %s\n' "${missing[*]}"
  fi
  if ! pkg-config --exists gtk+-3.0 2>/dev/null; then
    warn "pkg-config --exists gtk+-3.0 -> НЕТ (Flutter Linux desktop не соберётся до установки gtk3-devel)"
  fi
  if ! pkg-config --exists mpv 2>/dev/null && ! rpm -q mpv-libs >/dev/null 2>&1; then
    warn "libmpv не найден (нужен mpv-libs + mpv-devel для media_kit/libmpv)"
  fi
}

# ---------------------------------------------------------------- JDK 21
install_jdk21() {
  log "JDK 21 (Temurin) -> $JDK21"
  if [ -x "$JDK21/bin/java" ]; then
    log "JDK 21 уже установлен: $("$JDK21/bin/java" -version 2>&1 | head -1)"
    return 0
  fi
  local json url sha archive dir
  json="$(curl -fsSL --retry 5 'https://api.adoptium.net/v3/assets/latest/21/hotspot?architecture=x64&image_type=jdk&os=linux&vendor=eclipse')"
  read -r url sha <<<"$(printf '%s' "$json" | python3 -c '
import json,sys
d=json.load(sys.stdin)
p=d[0]["binary"]["package"]
print(p["link"], p["checksum"])
')"
  archive="$CACHE_DIR/$(basename "$url")"
  log "Скачивание $url"
  curl -fL --retry 5 --retry-all-errors --continue-at - -o "$archive" "$url"
  echo "$sha  $archive" | sha256sum -c -
  mkdir -p "$(dirname "$JDK21")"
  local tmp
  tmp="$(mktemp -d "$HOME/.jdks/.tmp.XXXXXX")"
  tar -xzf "$archive" -C "$tmp"
  dir="$(find "$tmp" -mindepth 1 -maxdepth 1 -type d | head -1)"
  [ -n "$dir" ] || die "не найден каталог после распаковки JDK"
  if [ -e "$JDK21" ]; then
    warn "$JDK21 уже существует, но без bin/java — заменяю"
    rm -rf "$JDK21"
  fi
  mv "$dir" "$JDK21"
  rm -rf "$tmp"
  "$JDK21/bin/java" -version 2>&1 | head -1
}

# ---------------------------------------------------------------- Flutter
install_flutter() {
  log "Flutter $FLUTTER_VERSION -> $FLUTTER_DIR"
  if [ -x "$FLUTTER_DIR/bin/flutter" ] && [ -f "$FLUTTER_DIR/version" ] && \
     [ "$(tr -d '[:space:]' < "$FLUTTER_DIR/version")" = "$FLUTTER_VERSION" ]; then
    log "Flutter нужной версии уже установлен"
  else
    if [ -e "$FLUTTER_DIR" ]; then
      local cur="?"
      [ -f "$FLUTTER_DIR/version" ] && cur="$(tr -d '[:space:]' < "$FLUTTER_DIR/version")"
      die "$FLUTTER_DIR уже существует с версией '$cur' (нужна $FLUTTER_VERSION). Уберите/переименуйте каталог вручную."
    fi
    local archive="$CACHE_DIR/flutter_linux_${FLUTTER_VERSION}-stable.tar.xz"
    if [ ! -f "$archive" ] || ! echo "$FLUTTER_SHA256  $archive" | sha256sum -c - >/dev/null 2>&1; then
      log "Скачивание $FLUTTER_URL (~1.5 ГБ; при обрыве перезапустите — скачивание продолжится)"
      # Официальное зеркало + запасные (файл один и тот же, sha256 проверяется).
      local urls=("$FLUTTER_URL"
        "https://mirrors.nju.edu.cn/flutter/flutter_infra_release/releases/stable/linux/flutter_linux_${FLUTTER_VERSION}-stable.tar.xz"
        "https://s3.jcloud.sjtu.edu.cn/899a892efef34b1b944a19981040f55b-oss01/flutter_infra/releases/stable/linux/flutter_linux_${FLUTTER_VERSION}-stable.tar.xz"
        "https://storage.googleapis.com/flutter_infra_release/releases/stable/linux/flutter_linux_${FLUTTER_VERSION}-stable.tar.xz")
      local ok=0 u
      for u in "${urls[@]}"; do
        if curl -fL --retry 5 --retry-all-errors --continue-at - -o "$archive" "$u"; then
          if echo "$FLUTTER_SHA256  $archive" | sha256sum -c -; then ok=1; break; fi
        fi
        warn "не удалось скачать с $u — пробую зеркало"
      done
      [ "$ok" = 1 ] || die "не удалось скачать Flutter $FLUTTER_VERSION"
    fi
    echo "$FLUTTER_SHA256  $archive" | sha256sum -c -
    local tmp
    tmp="$(mktemp -d "$(dirname "$FLUTTER_DIR")/.flutter-tmp.XXXXXX")"
    tar -xJf "$archive" -C "$tmp"
    [ -x "$tmp/flutter/bin/flutter" ] || die "в архиве нет flutter/bin/flutter"
    mv "$tmp/flutter" "$FLUTTER_DIR"
    rmdir "$tmp" 2>/dev/null || true
  fi
  export PATH="$FLUTTER_DIR/bin:$PATH"
  "$FLUTTER_DIR/bin/flutter" --version
  "$FLUTTER_DIR/bin/flutter" config --enable-linux-desktop --enable-android 2>/dev/null || \
    "$FLUTTER_DIR/bin/flutter" config --enable-linux-desktop
  "$FLUTTER_DIR/bin/flutter" config --list 2>/dev/null | grep -E 'enable-linux-desktop|enable-android' || true
}

# ---------------------------------------------------------------- Rust
install_rust() {
  log "Rust $RUST_VERSION + Android targets"
  if ! command -v rustup >/dev/null 2>&1; then
    warn "rustup не найден — ставлю через rustup.rs"
    curl -fsSL --retry 5 https://sh.rustup.rs | sh -s -- -y --profile minimal --default-toolchain stable
    export PATH="$HOME/.cargo/bin:$PATH"
  fi
  rustup toolchain install "$RUST_VERSION" --profile minimal >/dev/null
  local t
  for t in "${RUST_TARGETS[@]}"; do
    if ! rustup target list --toolchain "$RUST_VERSION" --installed | grep -qx "$t"; then
      rustup target add --toolchain "$RUST_VERSION" "$t"
    fi
  done
  # Цели также на текущем default toolchain (системный 1.96/stable не меняем).
  for t in "${RUST_TARGETS[@]}"; do
    if ! rustup target list --installed | grep -qx "$t"; then
      rustup target add "$t"
    fi
  done
  log "$(rustup run "$RUST_VERSION" rustc --version)"
  rustup target list --toolchain "$RUST_VERSION" --installed | paste -sd' ' -
  if [ "$INSTALL_FRB_CODEGEN" = 1 ]; then
    log "Установка flutter_rust_bridge_codegen 2.11.1 (нужен только для регенерации FRB-биндингов)"
    command -v flutter_rust_bridge_codegen >/dev/null 2>&1 || \
      cargo install flutter_rust_bridge_codegen --version 2.11.1 --locked
  else
    log "flutter_rust_bridge_codegen не ставится (для сборки не нужен; при необходимости: cargo install flutter_rust_bridge_codegen --version 2.11.1 --locked)"
  fi
}

# ---------------------------------------------------------------- Android SDK
ensure_cmdline_tools() {
  local sm="$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager"
  local rev="0"
  [ -f "$ANDROID_HOME/cmdline-tools/latest/source.properties" ] && \
    rev="$(sed -n 's/^Pkg.Revision=//p' "$ANDROID_HOME/cmdline-tools/latest/source.properties" | head -1)"
  # Обновляем всё, что не равно целевой версии: 19.0/25.0/0 -> да, 24.0 -> нет.
  if [ "$UPDATE_CMDLINE_TOOLS" = auto ] && [ "$rev" != "24.0" ]; then
    log "Обновление cmdline-tools ($rev -> 24.0) — старый sdkmanager плохо понимает repository XML v4"
    local zip="$CACHE_DIR/commandlinetools-linux-17093898_latest.zip"
    if [ ! -f "$zip" ]; then
      curl -fL --retry 5 --retry-all-errors --continue-at - -o "$zip" \
        https://dl.google.com/android/repository/commandlinetools-linux-17093898_latest.zip
    fi
    local tmp
    tmp="$(mktemp -d "$CACHE_DIR/clt.XXXXXX")"
    unzip -q "$zip" -d "$tmp"
    if [ -d "$ANDROID_HOME/cmdline-tools/latest" ] && [ ! -d "$ANDROID_HOME/cmdline-tools/latest.bak-$rev" ]; then
      mv "$ANDROID_HOME/cmdline-tools/latest" "$ANDROID_HOME/cmdline-tools/latest.bak-$rev"
    fi
    rm -rf "$ANDROID_HOME/cmdline-tools/latest"
    cp -a "$tmp/cmdline-tools" "$ANDROID_HOME/cmdline-tools/latest"
    sed -i 's#^Pkg.Path=.*#Pkg.Path=cmdline-tools;latest#' "$ANDROID_HOME/cmdline-tools/latest/source.properties"
    rm -rf "$tmp"
  fi
  [ -x "$sm" ] || die "sdkmanager не найден: $sm"
}

# Запасной путь, если sdkmanager не может скачать manifest/архив с dl.google.com:
# берём те же архивы с зеркала Tencent и проверяем SHA1 из repository2-3.xml.
install_android_fallback() {
  local need_platform="$1" need_ndk="$2"
  download_checked() {
    local url="$1" out="$2" sha1="$3"
    if [ ! -s "$out" ] || ! echo "$sha1  $out" | sha1sum -c - >/dev/null 2>&1; then
      rm -f "$out"
      log "Зеркало: $url"
      curl -fL --retry 5 --retry-all-errors --continue-at - -o "$out" "$url" || return 1
      echo "$sha1  $out" | sha1sum -c - || return 1
    fi
    return 0
  }
  # Архивы с зеркала не содержат package.xml — генерируем его, иначе AGP не видит пакет
  # и пытается заново скачать SDK через sdkmanager.
  make_package_xml() {
    python3 - "$ANDROID_HOME" "$1" "$2" <<'PY' || return 1
import pathlib, re, sys
sdk = pathlib.Path(sys.argv[1]); kind = sys.argv[2]; path = sys.argv[3]
try:
    if kind == 'platform':
        src = (sdk/'platforms/android-36.1/package.xml').read_text()
        api = path.replace('android-', '')
        ext = {'37.1': 23, '37.0': 22}.get(api, 22)
        rev = 1 if api == '37.1' else 2
        s = src.replace('path="platforms;android-36.1"', f'path="platforms;{path}"')
        s = s.replace('<api-level>36.1</api-level>', f'<api-level>{api}</api-level>')
        s = s.replace('<extension-level>20</extension-level>', f'<extension-level>{ext}</extension-level>')
        s = re.sub(r'<revision>\s*<major>1</major>\s*</revision>', f'<revision><major>{rev}</major></revision>', s)
        s = s.replace('Android SDK Platform 36.1', f'Android SDK Platform {api}')
        (sdk/'platforms'/path/'package.xml').write_text(s)
    elif kind == 'ndk':
        src = (sdk/'build-tools/37.0.0/package.xml').read_text()
        major, minor, micro = path.split('.')
        s = src.replace('path="build-tools;37.0.0"', f'path="ndk;{path}"')
        s = re.sub(r'<revision>\s*<major>37</major>\s*<minor>0</minor>\s*<micro>0</micro>\s*</revision>',
                   f'<revision>\n            <major>{major}</major>\n            <minor>{minor}</minor>\n            <micro>{micro}</micro>\n        </revision>', s)
        s = s.replace('Android SDK Build-Tools 37', f'NDK (Side by Side) {path}')
        (sdk/'ndk'/path/'package.xml').write_text(s)
except Exception as e:
    print(f'package.xml: {e}', file=sys.stderr); sys.exit(1)
PY
  }
  if [ "$need_platform" = 1 ]; then
    local pz="$CACHE_DIR/$ANDROID_PLATFORM_ZIP"
    download_checked "$TENCENT_SDK_MIRROR/$ANDROID_PLATFORM_ZIP" "$pz" "$ANDROID_PLATFORM_SHA1" || return 1
    local tmp; tmp="$(mktemp -d "$CACHE_DIR/plat.XXXXXX")"
    unzip -q "$pz" -d "$tmp"
    rm -rf "$ANDROID_HOME/platforms/$ANDROID_PLATFORM_DIR"
    cp -a "$tmp/$ANDROID_PLATFORM_DIR" "$ANDROID_HOME/platforms/$ANDROID_PLATFORM_DIR"
    rm -rf "$tmp"
    make_package_xml platform "$ANDROID_PLATFORM_DIR" || warn "не удалось создать package.xml для $ANDROID_PLATFORM_DIR"
    log "platform $ANDROID_PLATFORM_DIR установлен из зеркала"
  fi
  if [ "$need_ndk" = 1 ]; then
    local nz="$CACHE_DIR/$NDK_ZIP"
    download_checked "$TENCENT_SDK_MIRROR/$NDK_ZIP?download=1" "$nz" "$NDK_SHA1" || return 1
    local tmp; tmp="$(mktemp -d "$CACHE_DIR/ndk.XXXXXX")"
    unzip -q "$nz" -d "$tmp"
    local root; root="$(find "$tmp" -mindepth 1 -maxdepth 1 -type d | head -1)"
    [ -n "$root" ] || { rm -rf "$tmp"; return 1; }
    rm -rf "$ANDROID_HOME/ndk/$NDK_VERSION"
    mkdir -p "$ANDROID_HOME/ndk"
    mv "$root" "$ANDROID_HOME/ndk/$NDK_VERSION"
    rm -rf "$tmp"
    make_package_xml ndk "$NDK_VERSION" || warn "не удалось создать package.xml для NDK"
    log "NDK $NDK_VERSION установлен из зеркала"
  fi
  return 0
}

install_android_sdk() {
  log "Android SDK: platform $ANDROID_PLATFORM_DIR (compileSdk 37.1), build-tools 36.0.0/37.0.0, NDK $NDK_VERSION, CMake $CMAKE_VERSION"
  [ -d "$ANDROID_HOME" ] || die "нет $ANDROID_HOME — установите Android SDK"
  ensure_cmdline_tools
  local sm="$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager"
  local use_java="$JDK21"
  [ -x "$use_java/bin/java" ] || use_java="$JDK17"
  [ -x "$use_java/bin/java" ] || use_java=""
  if [ -n "$use_java" ]; then export JAVA_HOME="$use_java"; export PATH="$JAVA_HOME/bin:$PATH"; fi
  log "sdkmanager $("$sm" --version 2>/dev/null | tr -d '\n') (JAVA_HOME=${JAVA_HOME:-system})"
  yes | "$sm" --licenses >/dev/null 2>&1 || true
  local need_platform=0 need_ndk=0
  [ -f "$ANDROID_HOME/platforms/$ANDROID_PLATFORM_DIR/android.jar" ] || need_platform=1
  [ -f "$ANDROID_HOME/ndk/$NDK_VERSION/source.properties" ] || need_ndk=1
  local pkgs=()
  [ "$need_platform" = 1 ] && pkgs+=("$ANDROID_PLATFORM")
  [ -d "$ANDROID_HOME/build-tools/36.0.0" ] || pkgs+=("build-tools;36.0.0")
  [ -d "$ANDROID_HOME/build-tools/37.0.0" ] || pkgs+=("build-tools;37.0.0")
  [ "$need_ndk" = 1 ] && pkgs+=("ndk;$NDK_VERSION")
  [ -x "$ANDROID_HOME/cmake/$CMAKE_VERSION/bin/cmake" ] || pkgs+=("cmake;$CMAKE_VERSION")
  if ((${#pkgs[@]})); then
    log "Установка через sdkmanager: ${pkgs[*]}"
    if ! timeout 900 "$sm" --install "${pkgs[@]}"; then
      warn "sdkmanager не смог скачать пакеты (сеть/старый cmdline-tools) — пробую зеркало Tencent"
    fi
  else
    log "Все нужные пакеты Android SDK уже установлены"
  fi
  [ -f "$ANDROID_HOME/platforms/$ANDROID_PLATFORM_DIR/android.jar" ] || need_platform=1
  [ -f "$ANDROID_HOME/ndk/$NDK_VERSION/source.properties" ] || need_ndk=1
  if [ "$need_platform" = 1 ] || [ "$need_ndk" = 1 ]; then
    install_android_fallback "$need_platform" "$need_ndk" || warn "не удалось добить пакеты из зеркала"
  fi
  local missing=()
  [ -f "$ANDROID_HOME/platforms/$ANDROID_PLATFORM_DIR/android.jar" ] || missing+=("platforms;android-37.1")
  [ -f "$ANDROID_HOME/ndk/$NDK_VERSION/source.properties" ] || missing+=("ndk;$NDK_VERSION")
  [ -x "$ANDROID_HOME/cmake/$CMAKE_VERSION/bin/cmake" ] || missing+=("cmake;$CMAKE_VERSION")
  if ((${#missing[@]})); then
    warn "Не установлено: ${missing[*]} — повторите запуск bootstrap"
  else
    log "Android SDK готов"
  fi
}

# ---------------------------------------------------------------- Tinydroid
install_tinydroid() {
  log "Tinydroid $TINYDROID_VERSION -> $TINYDROID_DIR"
  local bin="$TINYDROID_DIR/tinydroid-linux-x86_64/tinydroid"
  local verfile="$TINYDROID_DIR/.version"
  if [ -x "$bin" ] && [ -f "$verfile" ] && [ "$(cat "$verfile")" = "$TINYDROID_VERSION" ]; then
    log "Tinydroid уже установлен"
  else
    local base="https://github.com/zhinea/tinydroid/releases/download/$TINYDROID_VERSION"
    local archive="$CACHE_DIR/tinydroid-${TINYDROID_VERSION}-linux-x86_64.tar.xz"
    local sums="$CACHE_DIR/tinydroid-${TINYDROID_VERSION}-SHA256SUMS"
    [ -f "$archive" ] || curl -fL --retry 5 --retry-all-errors -o "$archive" \
      "$base/tinydroid-${TINYDROID_VERSION}-linux-x86_64.tar.xz"
    [ -f "$sums" ] || curl -fL --retry 5 -o "$sums" "$base/SHA256SUMS"
    local want
    want="$(awk -v f="tinydroid-${TINYDROID_VERSION}-linux-x86_64.tar.xz" '$2==f{print $1}' "$sums")"
    [ -n "$want" ] || die "не найден sha256 Tinydroid в SHA256SUMS"
    echo "$want  $archive" | sha256sum -c -
    mkdir -p "$TINYDROID_DIR"
    tar -xJf "$archive" -C "$TINYDROID_DIR"
    printf '%s\n' "$TINYDROID_VERSION" > "$verfile"
  fi
  ln -sfn "$bin" "$HOME/.local/bin/tinydroid"
  log "Tinydroid: $("$bin" --help 2>&1 | head -1 || true) ($bin)"
}

# ---------------------------------------------------------------- AVD (только проверка)
check_avds() {
  log "Существующие AVD (не изменяются):"
  local emu="$ANDROID_HOME/emulator/emulator"
  if [ -x "$emu" ]; then
    "$emu" -list-avds || true
  else
    warn "emulator не найден в $ANDROID_HOME/emulator"
  fi
  if [ -d "$HOME/.android/avd/Joty_API34.avd" ]; then
    log "Joty_API34 на месте"
  else
    warn "AVD Joty_API34 не найден"
  fi
}

summary() {
  log "Итог окружения (PixelPlayer: JDK 21, platform 37.1, NDK $NDK_VERSION, CMake $CMAKE_VERSION)"
  printf 'ANDROID_HOME=%s\n' "$ANDROID_HOME"
  printf 'JDK21=%s (%s)\n' "$JDK21" "$([ -x "$JDK21/bin/java" ] && "$JDK21/bin/java" -version 2>&1 | head -1 || echo MISSING)"
  printf 'Platform=%s (%s)\n' "$ANDROID_PLATFORM_DIR" "$([ -f "$ANDROID_HOME/platforms/$ANDROID_PLATFORM_DIR/android.jar" ] && echo OK || echo MISSING)"
  printf 'NDK=%s (%s)\n' "$NDK_VERSION" "$([ -f "$ANDROID_HOME/ndk/$NDK_VERSION/source.properties" ] && echo OK || echo MISSING)"
  printf 'CMake=%s (%s)\n' "$CMAKE_VERSION" "$([ -x "$ANDROID_HOME/cmake/$CMAKE_VERSION/bin/cmake" ] && echo OK || echo MISSING)"
  printf 'JDK17 (Linthra/старое)=%s (%s)\n' "$JDK17" "$([ -x "$JDK17/bin/java" ] && "$JDK17/bin/java" -version 2>&1 | head -1 || echo MISSING)"
  printf 'Flutter (опционально)=%s (%s)\n' "$FLUTTER_DIR" "$([ -x "$FLUTTER_DIR/bin/flutter" ] && "$FLUTTER_DIR/version" 2>/dev/null || echo MISSING)"
  printf 'Rust (опционально)=%s (%s)\n' "$RUST_VERSION" "$(rustup run "$RUST_VERSION" rustc --version 2>/dev/null || echo MISSING)"
  printf 'Tinydroid=%s\n' "$TINYDROID_DIR/tinydroid-linux-x86_64/tinydroid"
  printf 'Gradle wrapper PixelPlayer=9.9.4 (скачивается ./gradlew, в ~/.gradle/wrapper/dists)\n'
  printf 'Отчёт: %s\n' "$ROOT/artifacts/bootstrap-report.md"
}

main() {
  check_system_packages
  mkdir -p "$HOME/.jdks"
  install_jdk21
  if [ "$INSTALL_RUST" = 1 ]; then install_rust; else log "Rust пропущен (для PixelPlayer не нужен; INSTALL_RUST=1 — если понадобится Linthra)"; fi
  install_android_sdk
  if [ "$INSTALL_FLUTTER" = 1 ]; then install_flutter; else log "Flutter пропущен (Android-база — PixelPlayer; INSTALL_FLUTTER=1 — если Linux-плеер будет на Linthra)"; fi
  install_tinydroid
  check_avds
  summary
}

main "$@"
