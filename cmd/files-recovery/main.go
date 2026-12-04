// Command files-recovery is the desktop app: the user interface of frontend/
// in its own window, on the user's virtual disk. The window talks to the Go
// code inside this process; nothing listens on a port.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"recovery-lab/frontend"
	"recovery-lab/internal/app"
	"recovery-lab/internal/desktop"
	"recovery-lab/internal/storage"
)

// version is set by the build (make app).
var version = "dev"

const (
	appName     = "Files Recovery"
	programName = "files-recovery" // WM_CLASS on X11: the name of the .desktop file
	// appID is the app id on Wayland (StartupWMClass in the .desktop file) and the name that finds a running instance.
	appID = "org.recoverylab.FilesRecovery"
)

func main() {
	var c app.Config
	// developer options, not in --help
	flag.StringVar(&c.Storage, "storage", storage.Virtual, "")
	flag.StringVar(&c.Image, "image", "", "")
	flag.IntVar(&c.SizeMB, "size", 512, "")
	flag.BoolVar(&c.Reset, "reset", false, "")
	flag.StringVar(&c.Seed, "seed", "", "")
	showVersion := flag.Bool("version", false, "")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [--version]\n\nOpens the %s window.\n", programName, appName)
	}
	flag.Parse()
	if *showVersion {
		fmt.Println(programName, version)
		return
	}
	if err := run(c); err != nil {
		log.Fatal(err)
	}
}

func run(c app.Config) error {
	if err := desktop.DiskPaths(&c); err != nil {
		return err
	}
	settingsFile, err := desktop.SettingsFile()
	if err != nil {
		return err
	}

	var win *application.WebviewWindow
	var server *desktop.Server
	notifier := notifications.New()
	gui := application.New(application.Options{
		Name:        appName,
		Description: "A file manager with a Trash and a Recover page, on a real ext4 virtual disk",
		Services:    []application.Service{application.NewService(notifier)},
		Linux:       application.LinuxOptions{ProgramName: programName, ApplicationID: appID},
		Assets: application.AssetOptions{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { server.ServeHTTP(w, r) }),
			// the JavaScript side of the window functions comes from Wails
			Middleware: func(next http.Handler) http.Handler {
				runtime := application.BundledAssetFileServer(frontend.FS)
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/wails/runtime.js" {
						runtime.ServeHTTP(w, r)
						return
					}
					next.ServeHTTP(w, r)
				})
			},
		},
		// A second start ends inside New, before it can touch the disk of the first.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: appID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if win != nil {
					win.Restore()
					win.Focus()
				}
			},
		},
	})

	removeTemp, err := desktop.UseTempDir()
	if err != nil {
		return err
	}
	defer removeTemp()
	settings := desktop.LoadSettings(settingsFile)
	n := &native{gui: gui, notifier: notifier}
	server = desktop.NewServer(c, settings, n)
	server.Version = version
	defer server.Close()

	// A stream, not events: only streams promise to keep the order.
	gui.HandleStream("scan", func(c *application.StreamConn) {
		var req struct {
			ID string `json:"id"`
		}
		if c.ReceiveJSON(&req) == nil {
			// The page notices a connection that ends before the scan does.
			_ = server.ScanEvents(c.Context(), req.ID, func(e desktop.ScanEvent) error { return c.SendJSON(e) })
		}
	})

	win = newWindow(gui, settings)
	n.win = win
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		if to := e.Context().DropTargetDetails(); to != nil {
			gui.Event.Emit("files-dropped", map[string]any{"dir": to.Attributes["data-drop"], "offer": server.Offer(e.Context().DroppedFiles())})
		}
	})
	notifier.OnNotificationResponse(func(notifications.NotificationResult) { win.Restore(); win.Focus() })
	return gui.Run()
}

// newWindow opens the window where it was last time, and remembers its size.
func newWindow(gui *application.App, settings *desktop.Settings) *application.WebviewWindow {
	last := settings.Window
	opt := application.WebviewWindowOptions{
		Name: "main", Title: appName, URL: "/", Frameless: true, EnableFileDrop: true,
		Width: last.Width, Height: last.Height, MinWidth: desktop.MinWidth, MinHeight: desktop.MinHeight,
		BackgroundColour: application.NewRGB(0x1e, 0x1e, 0x21),
	}
	if last.Maximised {
		opt.StartState = application.WindowStateMaximised
	}
	// Wayland does not let a window choose its place
	movable := !desktop.Wayland()
	if movable && last.Placed {
		opt.InitialPosition, opt.X, opt.Y = application.WindowXY, last.X, last.Y
	}
	win := gui.Window.NewWithOptions(opt)
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) { setTitle(win, appName) })
	save := sync.OnceFunc(func() {
		now := last
		now.Maximised = win.IsMaximised()
		if !now.Maximised && !win.IsFullscreen() {
			now.Width, now.Height = win.Size()
			if movable {
				now.X, now.Y = win.Position()
				now.Placed = true
			}
		}
		if err := settings.Update(func(s *desktop.Settings) { s.Window = now }); err != nil {
			log.Print("settings: ", err)
		}
	})
	var unsaved atomic.Bool // the text editor has changes
	gui.Event.On("unsaved", func(e *application.CustomEvent) { v, _ := e.Data.(bool); unsaved.Store(v) })
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if unsaved.Load() { // the page asks, and quits if the user agrees
			e.Cancel()
			gui.Event.Emit("ask-to-quit")
			return
		}
		save()
	})
	gui.OnShutdown(save) // Quit ends the app without closing the window first
	return win
}
