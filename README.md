<div align="center">
  <img src="cmd/gui/build/appicon.svg" width="96" alt="Rift" />
  <h1>Rift</h1>
  <p>Десктопный VPN/прокси-клиент: системный <b>TUN</b> поверх ядра <b>sing-box</b>. Свой Karing на Go.</p>
</div>

## Возможности
- **VLESS / Reality / TLS / Vision / WebSocket** — через встроенный sing-box.
- **Системный TUN** (gVisor / system / mixed-стек, `auto_route`) — трафик всей системы, не только браузера.
- **Split-tunnel «РФ напрямую»** — `geoip-ru` + `geosite-category-ru` мимо прокси.
- **DNS как в Karing** — DoH через прокси + прямой резолвер + **FakeIP**.
- **Живая скорость** ↓/↑ и экран **активных соединений** (хост, назначение, скорость, proxy/direct) через clash-API.
- **Автозапуск** при входе в систему + авто-подключение.
- **Трей**, сворачивание в трей, запуск из меню приложений.
- **Пароль один раз** — демон делается setuid-root при установке (как `karingService` у Karing), дальше без запросов polkit.

## Стек
- **Go** — весь код: ядро, демон, бэкенд GUI.
- **[sing-box](https://github.com/SagerNet/sing-box)** как библиотека — прокси-ядро и TUN.
- **[Wails v3](https://github.com/wailsapp/wails)** (Go + WebView) + **Svelte 5 / Vite** — GUI. CSS рукописный (без Tailwind).
- **[ConnectRPC](https://connectrpc.com/)** поверх Unix-сокета — связь GUI ↔ демон, со стримами статуса/скорости/логов/соединений.

## Архитектура
```
cmd/gui (под юзером) ──ConnectRPC / unix-socket──► cmd/riftd (setuid root): sing-box + TUN
```
TUN нельзя поднять без прав, поэтому логика разнесена на два процесса:

| Путь | Назначение |
|------|-----------|
| `cmd/riftd`       | привилегированный демон: TUN + ядро sing-box + RPC-сервер |
| `cmd/gui`         | Wails-приложение (UI); само поднимает демон как дочерний процесс |
| `internal/core`   | жизненный цикл sing-box (сборка JSON-конфига, старт/стоп) |
| `internal/config` | парсинг share-ссылок (`vless://…`) → профиль |
| `internal/store`  | персистентность профилей и настроек (`~/.config/rift/state.json`) |
| `internal/ipc`    | код ConnectRPC, сгенерированный из `proto/` |
| `proto/`          | контракт IPC (`.proto`) |
| `scripts/`        | установка (setuid + ярлык), рендер иконки, dev-запуск |
| `design/`         | HTML-эскизы тем и логотипа |

## Требования
- Linux (разрабатывается под KDE/Plasma).
- **Go 1.26+**, **Node 20+** (для фронта), [Task](https://taskfile.dev), `buf` + `wails3` в `PATH` (для регенерации).
- Системные пакеты GTK4: `libgtk-4-dev`, `libwebkitgtk-6.0-dev` (НЕ gtk3/webkit2gtk).

## Сборка и запуск
```
task build      # собрать демон riftd + GUI в ./bin
task install    # setuid-root для riftd (один раз, спросит пароль) + ярлык в меню + иконка
task run        # запустить Rift
```
После `task install` запускай Rift из меню приложений или `./bin/rift-gui`.

Прочие задачи: `task proto` (код из `.proto`), `task bindings` (TS-биндинги Wails), `task icon` (PNG-иконки из `appicon.svg`), `task frontend`, `task daemon`, `task gui`, `task tidy`.

> **Сборочные теги.** Демон требует `with_gvisor,with_utls,with_clash_api,badlinkname,tfogo_checklinkname0` и `-ldflags=-checklinkname=0` (sing-box `badtls` лезет в `crypto/tls` через `//go:linkname`, Go 1.23+ блокирует это без флага). Всё зашито в `Taskfile.yml`.

## Заметки по реализации
- **setuid вместо setcap.** NetworkManager/polkit при `auto_route` проверяет UID процесса, а не capabilities — с `setcap` (процесс под юзером) на каждый connect выскакивают запросы пароля. Реальный root (setuid) их убирает. Файлы конфигурации при этом остаются за пользователем (chown).
- **Иконка окна на GTK4.** Задать иконку окна из кода нельзя (Wails `setIcon` — no-op на GTK4); KWin берёт её из `.desktop`, имя которого совпадает с app_id (`org.wails.rift`). Установщик кладёт ярлык `org.wails.rift.desktop` и иконку в тему `hicolor`.

## Лицензия
[MIT](LICENSE) © 2026 Тимур Керимов
