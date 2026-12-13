#!/bin/sh
# Builds wa-lite and installs it for the current user, with a menu entry.
set -e
cd "$(dirname "$0")/../.."
bin="$HOME/.local/bin/wa-lite"
data="${XDG_DATA_HOME:-$HOME/.local/share}"
go build -tags novulkan -trimpath -ldflags "-s -w" -o wa-lite ./cmd/wa-lite
install -Dm755 wa-lite "$bin"
install -Dm644 assets/icon/icon-256.png "$data/icons/hicolor/256x256/apps/wa-lite.png"
mkdir -p "$data/applications"
sed "s|^Exec=.*|Exec=\"$bin\"|" build/linux/wa-lite.desktop > "$data/applications/wa-lite.desktop"
echo "Installed $bin"
