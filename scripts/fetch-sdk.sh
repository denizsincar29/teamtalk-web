#!/bin/sh
# Кладёт в third_party/ заголовок TeamTalk.h и libTeamTalk5.so из официального
# SDK BearWare (Standard Edition, Linux x86_64).
#
# В архиве SDK .so собран под Ubuntu 26.04 (glibc 2.43), поэтому собирать и
# запускать гейтвей нужно на базе с такой же или новее glibc (Dockerfile так и делает).
set -eu
cd "$(dirname "$0")/.."
mkdir -p third_party/lib

SDK_URL="${SDK_URL:-https://www.bearware.dk/teamtalksdk/v5.23a/tt5sdk_v5.23a_ubuntu26_x86_64.7z}"
CACHE="${CACHE_DIR:-.cache}"
ARCHIVE="$CACHE/tt5sdk.7z"

if [ -f third_party/TeamTalk.h ] && [ -f third_party/lib/libTeamTalk5.so ]; then
  echo "SDK уже на месте"
  exit 0
fi

mkdir -p "$CACHE"
if [ ! -f "$ARCHIVE" ]; then
  echo "Скачиваю SDK ($SDK_URL)"
  curl -fsSL -o "$ARCHIVE" "$SDK_URL"
fi

if ! command -v 7z >/dev/null 2>&1; then
  echo "Нужен 7z (пакет p7zip-full)." >&2
  exit 1
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
7z x -y -o"$TMP" "$ARCHIVE" '*/Library/TeamTalk_DLL/*' >/dev/null

HEADER="$(find "$TMP" -name TeamTalk.h | head -1)"
LIB="$(find "$TMP" -name libTeamTalk5.so | head -1)"
[ -n "$HEADER" ] && [ -n "$LIB" ] || { echo "В архиве нет TeamTalk.h/libTeamTalk5.so" >&2; exit 1; }

cp "$HEADER" third_party/TeamTalk.h
cp "$LIB" third_party/lib/libTeamTalk5.so
echo "SDK распакован: third_party/TeamTalk.h, third_party/lib/libTeamTalk5.so"
