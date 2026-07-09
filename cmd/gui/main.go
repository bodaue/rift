// Command gui is the Rift desktop application.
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

const socketPath = "/tmp/rift.sock"

func init() {
	os.Setenv("WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS", "1")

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
		// On GTK4 the window icon comes from the .desktop file, not code; Icon is for the about box / macOS / Windows.
		Icon: appIcon,
		Services: []application.Service{
			application.NewService(bridge),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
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
			if curWin == w {
				windowOpen = false
				curWin = nil
			}
			winMu.Unlock()
		})
	}

	showWindow()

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
	tray.OnClick(func() { showWindow() })

	watchCtx, stopWatch := context.WithCancel(context.Background())
	go func() { _ = daemon.ensure() }()
	go bridge.watch(watchCtx)

	err := app.Run()
	stopWatch()
	bridge.shutdownDaemon()
	daemon.stop()
	if err != nil {
		log.Fatal(err)
	}
}
