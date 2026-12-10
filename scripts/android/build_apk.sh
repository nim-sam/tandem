#!/usr/bin/env bash
# Builds a standalone Android APK: the app, the Go backend and the MOTIS
# routing engine with the region's timetables, street network and address
# search, so routes and times need no laptop and no connection. (The map's
# tiles are fetched online.)
#
# Usage: scripts/android/build_apk.sh            (make apk)
#   ABIS=x86_64 scripts/android/build_apk.sh     for the Android emulator on a PC
#   ABIS=arm64-v8a,x86_64 ...                    both (a larger APK)
#
# Needs: make routing (done first), Go, Node.js, a JDK and the Android SDK
# (ANDROID_HOME, or ~/Android/Sdk). The output is dist/tandem-<abis>.apk.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
ABIS="${ABIS:-arm64-v8a}"
ROUTING="$ROOT/routing"
MODULE="$ROOT/frontend/modules/tandem-server/android/src/main"
export ANDROID_HOME="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Android/Sdk}}"

die() { echo "$*" >&2; exit 1; }

[ -f "$ROUTING/.built" ] || die "No routing data yet: run 'make routing' first."
# Data from an older make routing carries map tiles (now fetched online), and
# its config makes MOTIS load them: rebuild it without.
! grep -q '^tiles:' "$ROUTING/data/config.yml" || die "The routing data still has map tiles: run 'make routing' again."
[ -d "$ANDROID_HOME/platform-tools" ] || die "No Android SDK at $ANDROID_HOME (set ANDROID_HOME)."
MOTIS_VERSION="$(cat "$ROUTING/.motis-version")"

# 1. The two servers, as jniLibs: Android only executes files from the app's
#    native library directory, so they are named lib*.so.
rm -rf "$MODULE/jniLibs"
IFS=',' read -ra abi_list <<< "$ABIS"
for abi in "${abi_list[@]}"; do
  case "$abi" in
    arm64-v8a) goarch=arm64; motis_target=linux-arm64 ;;
    x86_64) goarch=amd64; motis_target=linux-amd64 ;;
    *) die "Unsupported ABI: $abi (use arm64-v8a or x86_64)" ;;
  esac
  out="$MODULE/jniLibs/$abi"
  mkdir -p "$out"

  # A static Linux binary, like MOTIS: it runs on Android without its C
  # library (and android/amd64 would need cgo).
  echo "Building the backend for $abi..."
  (cd "$ROOT/backend" && CGO_ENABLED=0 GOOS=linux GOARCH=$goarch \
    go build -trimpath -ldflags "-s -w" -o "$out/libtandem.so" ./cmd/api)

  # MOTIS publishes static Linux builds, which run as they are on Android.
  cache="$ROUTING/android/motis-$MOTIS_VERSION-$motis_target"
  if [ ! -x "$cache" ]; then
    echo "Downloading MOTIS $MOTIS_VERSION for $abi..."
    tmp="$(mktemp -d)"
    curl -fsSL "https://github.com/motis-project/motis/releases/download/$MOTIS_VERSION/motis-$motis_target.tar.bz2" | tar xj -C "$tmp"
    mkdir -p "$(dirname "$cache")"
    mv "$tmp/motis" "$cache"
    rm -rf "$tmp"
  fi
  cp "$cache" "$out/libmotis.so"
  # Android's seccomp filter kills a process using the old accept() call,
  # which musl makes: switched to the equivalent accept4 (see the script).
  if [ "$abi" = arm64-v8a ]; then
    python3 "$ROOT/scripts/android/patch_motis.py" "$out/libmotis.so" || die "Could not adapt MOTIS for Android."
  fi
done

# 2. The routing data, as one tar.xz the app unpacks on its first launch. The
#    server needs only data/ (not the OSM file, the GTFS feeds or the web UI).
#    xz -9e is a third smaller than zip. It needs about 700 MB of memory per
#    thread: XZ_THREADS (default 4) keeps that within a 16 GB machine.
#    VERSION: line 1 tells the app whether to unpack again, line 2 is the size.
# (data/tiles is left over from builds when the map was offline: unused.)
DATA_VERSION="$(cat "$ROUTING/.built")-$(find "$ROUTING/data" \( -path "$ROUTING/data/logs" -o -path "$ROUTING/data/tiles" \) -prune -o -type f -printf '%s\n' | awk '{s+=$1} END {print s}')"
STAMP="$MODULE/assets/routing/VERSION"
ARCHIVE="$MODULE/assets/routing/data.tar.xz"
if [ "$(head -1 "$STAMP" 2>/dev/null)" != "$DATA_VERSION" ] || [ ! -f "$ARCHIVE" ]; then
  echo "Packing the routing data ($(du -sh --exclude=logs --exclude=tiles "$ROUTING/data" | cut -f1); a few minutes)..."
  mkdir -p "$MODULE/assets/routing"
  rm -f "$MODULE/assets/routing/data.zip" "$ARCHIVE"
  # ustar: the plain format the app's unpacker reads (LocalServers.untar).
  (cd "$ROUTING" && tar --format=ustar --owner=0 --group=0 --numeric-owner --exclude=data/logs --exclude=data/tiles -cf - data) \
    | xz -9e -T "${XZ_THREADS:-4}" > "$ARCHIVE.part"
  mv "$ARCHIVE.part" "$ARCHIVE"
  printf '%s\n%s\n' "$DATA_VERSION" "${DATA_VERSION##*-}" > "$STAMP"
fi

# 3. The app: generate the native Android project from app.json, then build.
cd "$ROOT/frontend"
[ -d node_modules ] || npm install
npx expo prebuild --platform android --clean --no-install
cd android
# Gradle and the Kotlin compiler take as much memory and as many cores as they
# can by default, which can exhaust a 16 GB machine. Capped; raise with
# GRADLE_WORKERS / GRADLE_HEAP on a bigger one.
./gradlew assembleRelease -PreactNativeArchitectures="$ABIS" --console=plain \
  --max-workers="${GRADLE_WORKERS:-4}" \
  -Dorg.gradle.jvmargs="-Xmx${GRADLE_HEAP:-3g} -XX:MaxMetaspaceSize=768m" \
  -Pkotlin.daemon.jvmargs="-Xmx2g"

mkdir -p "$ROOT/dist"
APK="$ROOT/dist/tandem-${ABIS//,/-}.apk"
cp app/build/outputs/apk/release/app-release.apk "$APK"
echo
echo "Built $APK ($(du -h "$APK" | cut -f1))."
echo "Install on a phone with USB debugging on:  adb install -r \"$APK\""
