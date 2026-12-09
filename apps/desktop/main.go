package main

import (
	"context"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/oneadto00/dropdrop/apps/desktop/assets"
	"github.com/oneadto00/dropdrop/apps/desktop/internal/shell"
	"github.com/oneadto00/dropdrop/core/engine"
)

type wailsDialogs struct {
	ctx context.Context
}

func (d *wailsDialogs) PickFiles() ([]string, error) {
	return runtime.OpenMultipleFilesDialog(d.ctx, runtime.OpenDialogOptions{
		Title: "选择要发送的文件",
	})
}

func (d *wailsDialogs) PickDestDir(defaultDir string) (string, error) {
	return runtime.OpenDirectoryDialog(d.ctx, runtime.OpenDialogOptions{
		Title:            "选择解密保存目录",
		DefaultDirectory: defaultDir,
	})
}

type wailsClipboard struct {
	ctx context.Context
}

func (c *wailsClipboard) ReadText() (string, error) {
	return runtime.ClipboardGetText(c.ctx)
}

func (c *wailsClipboard) WriteText(text string) error {
	return runtime.ClipboardSetText(c.ctx, text)
}

// App exposes a single unified DropdropBridge RPC entrypoint to Wails WebView2 / WebKitGTK.
type App struct {
	ctx       context.Context
	dialogs   *wailsDialogs
	clipboard *wailsClipboard
	ctrl      *shell.Controller
}

func newApp() (*App, error) {
	dialogs := &wailsDialogs{}
	clip := &wailsClipboard{}
	ctrl, err := shell.NewController(shell.Config{
		EngineConfig: engine.Config{
			DeviceOS:      shell.DefaultDesktopOS(),
			SpoolDir:      shell.DefaultSpoolDir(),
			AllowLoopback: false,
		},
		Dialogs:     dialogs,
		Clipboard:   clip,
		DefaultDest: shell.DefaultDownloadsDir(),
	})
	if err != nil {
		return nil, err
	}
	return &App{dialogs: dialogs, clipboard: clip, ctrl: ctrl}, nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.dialogs.ctx = ctx
	a.clipboard.ctx = ctx
}

func (a *App) shutdown(_ context.Context) {
	_ = a.ctrl.Close()
}

// Invoke is bound as window.go.main.App.Invoke(reqJSON) in Wails v2.
func (a *App) Invoke(reqJSON string) string {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.ctrl.InvokeJSON(ctx, reqJSON, func(eventJSON string) {
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "dropdrop:event", eventJSON)
		}
	})
}

func main() {
	webFS, err := assets.WebFS()
	if err != nil {
		log.Fatal(err)
	}
	app, err := newApp()
	if err != nil {
		log.Fatal(err)
	}

	err = wails.Run(&options.App{
		Title:     "Dropdrop",
		Width:     440,
		Height:    660,
		MinWidth:  360,
		MinHeight: 540,
		AssetServer: &assetserver.Options{
			Assets: webFS,
		},
		BackgroundColour: &options.RGBA{R: 242, G: 242, B: 242, A: 255},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind: []any{
			app,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
