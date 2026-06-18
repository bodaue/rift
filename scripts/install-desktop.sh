#!/usr/bin/env bash
# Установка Rift:
#  1) делает riftd setuid-root (как karingService у Karing) — один раз, через pkexec.
#     Тогда демон работает с правами root, и NetworkManager не просит пароль на
#     каждую операцию (маршрут/DNS/домены), а запуск идёт без пароля.
#  2) убирает старый демон и root-файлы прошлых запусков;
#  3) ставит иконку в тему hicolor и ярлык в меню приложений.
#
# Важно про иконку окна: на GTK4 иконку окна нельзя задать из кода (Wails setIcon —
# пустышка). KWin берёт её из .desktop, ИМЯ КОТОРОГО должно совпадать с app_id окна.
# Wails формирует app_id как org.wails.<lower(Name)> = "org.wails.rift", поэтому файл
# называется org.wails.rift.desktop, а иконка ставится в hicolor под именем "rift".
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

# --- иконка в тему hicolor (растровые размеры + scalable SVG) ---
for size in 16 24 32 48 64 128 256 512; do
  src="$ROOT/cmd/gui/build/icons/$size.png"
  [ -f "$src" ] || continue
  dir="$ICONS/${size}x${size}/apps"
  mkdir -p "$dir"
  cp -f "$src" "$dir/rift.png"
done
mkdir -p "$ICONS/scalable/apps"
cp -f "$ROOT/cmd/gui/build/appicon.svg" "$ICONS/scalable/apps/rift.svg"

# --- ярлык в меню; ИМЯ файла = app_id окна, чтобы KWin подхватил иконку окна ---
mkdir -p "$APPS"
rm -f "$APPS/rift.desktop"   # старое имя (не матчилось с app_id) — убираем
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

# --- обновляем кэши (иконок, .desktop, KDE sycoca) ---
gtk-update-icon-cache -f -t "$ICONS" 2>/dev/null || true
update-desktop-database "$APPS" 2>/dev/null || true
rm -f "$HOME/.cache/icon-cache.kcache" 2>/dev/null || true
kbuildsycoca6 2>/dev/null || kbuildsycoca5 2>/dev/null || true

echo "Готово ✓"
echo "  • riftd теперь setuid-root — пароль и запросы NetworkManager больше не появятся."
echo "  • Иконка установлена в тему (hicolor/rift), ярлык: $APPID.desktop."
echo "  • Иконка окна берётся из этого ярлыка по app_id $APPID."
echo "Закрой текущий Rift через трей «Выход» (или: pkill -x rift-gui) и запусти заново из меню."
