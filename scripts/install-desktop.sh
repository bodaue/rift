#!/usr/bin/env bash
set -e
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CFG="$HOME/.config/rift"
APPS="$HOME/.local/share/applications"
ICONS="$HOME/.local/share/icons/hicolor"
APPID="org.wails.rift"

if [ ! -x "$ROOT/bin/riftd" ]; then
  echo "Сначала собери проект: task build" >&2
  exit 1
fi

if [ ! -f "$ROOT/cmd/gui/build/icons/256.png" ]; then
  echo "Нет иконок — генерирую (task icon)…"
  ( cd "$ROOT" && node scripts/render-icon.mjs )
fi

echo "→ Делаю riftd setuid-root (нужен пароль, один раз)…"
pkexec sh -c "setcap -r '$ROOT/bin/riftd' 2>/dev/null; chown root:root '$ROOT/bin/riftd'; chmod u+s '$ROOT/bin/riftd'; pkill -x riftd 2>/dev/null; rm -f /tmp/rift.sock '$CFG'/cache-*.db '$CFG'/core-*.log 2>/dev/null; chown -fR $(id -u):$(id -g) '$CFG' 2>/dev/null; true"

for size in 16 24 32 48 64 128 256 512; do
  src="$ROOT/cmd/gui/build/icons/$size.png"
  [ -f "$src" ] || continue
  dir="$ICONS/${size}x${size}/apps"
  mkdir -p "$dir"
  cp -f "$src" "$dir/rift.png"
done
mkdir -p "$ICONS/scalable/apps"
cp -f "$ROOT/cmd/gui/build/appicon.svg" "$ICONS/scalable/apps/rift.svg"

mkdir -p "$APPS"
rm -f "$APPS/rift.desktop"
cat > "$APPS/$APPID.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Rift
GenericName=VPN
Comment=VPN-клиент Rift
Exec=$ROOT/bin/rift-gui
Icon=rift
Terminal=false
Categories=Network;
StartupNotify=true
StartupWMClass=$APPID
EOF

gtk-update-icon-cache -f -t "$ICONS" 2>/dev/null || true
update-desktop-database "$APPS" 2>/dev/null || true
rm -f "$HOME/.cache/icon-cache.kcache" 2>/dev/null || true
kbuildsycoca6 2>/dev/null || kbuildsycoca5 2>/dev/null || true

echo "Готово ✓"
echo "  • riftd теперь setuid-root — пароль и запросы NetworkManager больше не появятся."
echo "  • Иконка установлена в тему (hicolor/rift), ярлык: $APPID.desktop."
echo "  • Иконка окна берётся из этого ярлыка по app_id $APPID."
echo "Закрой текущий Rift через трей «Выход» (или: pkill -x rift-gui) и запусти заново из меню."
