// Command gui — десктопное приложение Rift на Wails v3.
// UI общается с этим Go-бэкендом (методы Bridge), а бэкенд — мост к демону
// riftd по ConnectRPC. Живые обновления (статус/скорость/логи) идут во фронт
// событиями Wails.
package main

import (
	"context"
	"embed"
	"log"
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var appIcon []byte

// socketPath — unix-сокет демона riftd (см. cmd/riftd).
const socketPath = "/tmp/rift.sock"

func init() {
	// WebKitGTK на Linux изолирует web-процесс через bubblewrap. На Ubuntu/KDE neon 24.04
	// непривилегированные user namespaces урезаны AppArmor → bwrap падает. Наш webview грузит
	// только локальный встроенный фронт (без внешнего контента), поэтому sandbox можно отключить.
	os.Setenv("WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS", "1")

	// Регистрируем события — генератор биндингов сделает по ним типизированный TS API.
	application.RegisterEvent[StatusDTO]("status")
	application.RegisterEvent[StatsDTO]("stats")
	application.RegisterEvent[LogDTO]("log")
	application.RegisterEvent[ConnectionsDTO]("connections")
}

func main() {
	client := newDaemonClient(socketPath)
	daemon := newDaemonManager(socketPath)
	bridge := &Bridge{client: client, daemon: daemon}

	app := application.New(application.Options{
		Name:        "Rift",
		Description: "VPN-клиент Rift",
		// На GTK4 иконку окна задаёт .desktop по app_id (см. scripts/install-desktop.sh);
		// здесь Icon идёт в about-box и используется на macOS/Windows.
		Icon: appIcon,
		Services: []application.Service{
			application.NewService(bridge),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		// На Linux держим приложение живым в трее при закрытии окна.
		Linux: application.LinuxOptions{
			DisableQuitOnLastWindowClosed: true,
		},
	})
	bridge.app = app

	windowOpts := application.WebviewWindowOptions{
		Title:            "Rift",
		Width:            420,
		Height:           680,
		MinWidth:         380,
		MinHeight:        560,
		BackgroundColour: application.NewRGB(34, 35, 46),
		URL:              "/",
	}

	// На Linux Wails (alpha) X-кнопка уничтожает окно, и отменить это нельзя.
	// Поэтому приложение не выходит (DisableQuitOnLastWindowClosed выше), а окно
	// пересоздаём по клику на трей / «Показать».
	var (
		winMu      sync.Mutex
		windowOpen bool
		curWin     *application.WebviewWindow
	)
	showWindow := func() {
		winMu.Lock()
		if windowOpen {
			w := curWin
			winMu.Unlock()
			if w != nil {
				w.Show()
			}
			return
		}
		windowOpen = true
		winMu.Unlock()

		w := app.Window.NewWithOptions(windowOpts)
		winMu.Lock()
		curWin = w
		winMu.Unlock()
		w.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
			winMu.Lock()
			// Чистим учёт только если закрылось именно текущее окно — иначе поздний
			// WindowClosing от старого окна осиротит уже пересозданное (трей откроет дубль).
			if curWin == w {
				windowOpen = false
				curWin = nil
			}
			winMu.Unlock()
		})
	}

	showWindow() // первое окно

	// Системный трей + меню.
	tray := app.SystemTray.New()
	tray.SetLabel("Rift")
	tray.SetTooltip("Rift")
	if len(appIcon) > 0 {
		tray.SetIcon(appIcon)
	}
	menu := app.NewMenu()
	menu.Add("Открыть").OnClick(func(_ *application.Context) { showWindow() })
	menu.AddSeparator()
	menu.Add("Выход").OnClick(func(_ *application.Context) { app.Quit() })
	tray.SetMenu(menu)
	// Левый клик открывает окно; правый клик показывает меню (рендерит сам KDE).
	tray.OnClick(func() { showWindow() })

	// Демон запускаем сразу (под юзером; права на TUN — через setcap, без пароля).
	watchCtx, stopWatch := context.WithCancel(context.Background())
	go func() { _ = daemon.ensure() }()
	go bridge.watch(watchCtx)

	err := app.Run()
	stopWatch()   // останавливаем watch-стримы
	daemon.stop() // при выходе гасим демон (SIGTERM)
	if err != nil {
		log.Fatal(err)
	}
}
