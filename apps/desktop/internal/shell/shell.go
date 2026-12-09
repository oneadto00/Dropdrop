package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"

	"github.com/oneadto00/dropdrop/core/bridge"
	"github.com/oneadto00/dropdrop/core/engine"
)

// PickedFile mirrors ui/src/bridge/client.ts PickedFile contract.
type PickedFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// NativeDialogs abstracts OS native file/folder pickers so Desktop shell logic
// can be tested identically to production without spawning GUI windows.
type NativeDialogs interface {
	PickFiles() ([]string, error)
	PickDestDir(defaultDir string) (string, error)
}

// NativeClipboard abstracts OS system clipboard read/write (invoked only after explicit user consent).
type NativeClipboard interface {
	ReadText() (string, error)
	WriteText(text string) error
}

// DefaultDesktopOS maps Go's GOOS to Dropdrop's 5 canonical OS identifiers.
func DefaultDesktopOS() engine.DeviceOS {
	switch runtime.GOOS {
	case "windows":
		return engine.OSWindows
	case "darwin":
		return engine.OSMacOS
	default:
		return engine.OSLinux
	}
}

// DefaultSpoolDir returns a dedicated ephemeral cache directory owned by Dropdrop.
func DefaultSpoolDir() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "Dropdrop", "spool")
}

// DefaultDownloadsDir returns the user's Downloads/Dropdrop directory.
func DefaultDownloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "Dropdrop-Received")
	}
	return filepath.Join(home, "Downloads", "Dropdrop")
}

// Controller is the thin Desktop shell bridge that intercepts OS-native UI methods
// (pickFiles, scanQr, destination folder selection) and delegates all core methods
// verbatim to core/bridge.Router.
type Controller struct {
	eng        *engine.Engine
	router     *bridge.Router
	dialogs    NativeDialogs
	clipboard  NativeClipboard
	defaultDst string
}

type Config struct {
	EngineConfig engine.Config
	Dialogs      NativeDialogs
	Clipboard    NativeClipboard
	DefaultDest  string
}

func NewController(cfg Config) (*Controller, error) {
	if cfg.EngineConfig.DeviceOS == "" {
		cfg.EngineConfig.DeviceOS = DefaultDesktopOS()
	}
	if cfg.EngineConfig.SpoolDir == "" {
		cfg.EngineConfig.SpoolDir = DefaultSpoolDir()
	}
	eng, err := engine.New(cfg.EngineConfig)
	if err != nil {
		return nil, err
	}
	dst := cfg.DefaultDest
	if dst == "" {
		dst = DefaultDownloadsDir()
	}
	return &Controller{
		eng:        eng,
		router:     bridge.NewRouter(eng),
		dialogs:    cfg.Dialogs,
		clipboard:  cfg.Clipboard,
		defaultDst: dst,
	}, nil
}

func (c *Controller) Engine() *engine.Engine {
	return c.eng
}

func (c *Controller) Close() error {
	return c.eng.Stop()
}

// InvokeJSON executes one unified DropdropBridge RPC request from the embedded WebView.
func (c *Controller) InvokeJSON(ctx context.Context, reqJSON string, emit bridge.Emitter) string {
	var req bridge.Request
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		return marshalResp(bridge.Response{
			OK:    false,
			Error: &bridge.ErrorPayload{Code: "BAD_REQUEST", Message: "请求格式无效"},
		})
	}

	switch req.Method {
	case "pickFiles":
		return c.handlePickFiles(req.ID)
	case "readClipboard":
		return c.handleReadClipboard(req.ID)
	case "writeClipboard":
		return c.handleWriteClipboard(req.ID, req.Params)
	case "scanQr":
		return marshalResp(bridge.Response{
			ID:   req.ID,
			OK:   true,
			Data: map[string]any{"unsupported": true},
		})
	case "receiveByCode", "receiveByQr":
		injected, errResp := c.ensureDestDir(req)
		if errResp != nil {
			return marshalResp(*errResp)
		}
		return marshalResp(c.router.Dispatch(ctx, injected, emit))
	default:
		return marshalResp(c.router.Dispatch(ctx, req, emit))
	}
}

func (c *Controller) handleReadClipboard(reqID string) string {
	if c.clipboard == nil {
		return marshalResp(bridge.Response{
			ID:    reqID,
			OK:    false,
			Error: &bridge.ErrorPayload{Code: "CLIPBOARD_UNAVAILABLE", Message: "当前环境不支持读取系统剪切板"},
		})
	}
	text, err := c.clipboard.ReadText()
	if err != nil {
		return marshalResp(bridge.Response{
			ID:    reqID,
			OK:    false,
			Error: &bridge.ErrorPayload{Code: "CLIPBOARD_READ_FAILED", Message: "读取系统剪切板失败"},
		})
	}
	return marshalResp(bridge.Response{
		ID:   reqID,
		OK:   true,
		Data: map[string]any{"text": text},
	})
}

func (c *Controller) handleWriteClipboard(reqID string, rawParams json.RawMessage) string {
	if c.clipboard == nil {
		return marshalResp(bridge.Response{
			ID:    reqID,
			OK:    false,
			Error: &bridge.ErrorPayload{Code: "CLIPBOARD_UNAVAILABLE", Message: "当前环境不支持写入系统剪切板"},
		})
	}
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(rawParams, &p); err != nil {
		return marshalResp(bridge.Response{
			ID:    reqID,
			OK:    false,
			Error: &bridge.ErrorPayload{Code: "BAD_REQUEST", Message: "剪切板写入参数无效"},
		})
	}
	if err := c.clipboard.WriteText(p.Text); err != nil {
		return marshalResp(bridge.Response{
			ID:    reqID,
			OK:    false,
			Error: &bridge.ErrorPayload{Code: "CLIPBOARD_WRITE_FAILED", Message: "写入系统剪切板失败"},
		})
	}
	return marshalResp(bridge.Response{
		ID:   reqID,
		OK:   true,
		Data: map[string]any{"written": true},
	})
}

func (c *Controller) handlePickFiles(reqID string) string {
	if c.dialogs == nil {
		return marshalResp(bridge.Response{
			ID:   reqID,
			OK:   true,
			Data: map[string]any{"files": []PickedFile{}},
		})
	}
	paths, err := c.dialogs.PickFiles()
	if err != nil {
		return marshalResp(bridge.Response{
			ID:    reqID,
			OK:    false,
			Error: &bridge.ErrorPayload{Code: "PICK_FAILED", Message: "打开文件选择器失败"},
		})
	}
	files := make([]PickedFile, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, PickedFile{
			Path: p,
			Name: filepath.Base(p),
			Size: info.Size(),
		})
	}
	return marshalResp(bridge.Response{
		ID:   reqID,
		OK:   true,
		Data: map[string]any{"files": files},
	})
}

func (c *Controller) ensureDestDir(req bridge.Request) (bridge.Request, *bridge.Response) {
	var params map[string]any
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}
	if params == nil {
		params = make(map[string]any)
	}
	if existing, ok := params["destDir"].(string); !ok || existing == "" {
		chosen := c.defaultDst
		if c.dialogs != nil {
			picked, err := c.dialogs.PickDestDir(c.defaultDst)
			if err != nil {
				r := bridge.Response{
					ID:    req.ID,
					OK:    false,
					Error: &bridge.ErrorPayload{Code: "PICK_FAILED", Message: "选择保存目录失败"},
				}
				return req, &r
			}
			if picked == "" {
				r := bridge.Response{
					ID:    req.ID,
					OK:    false,
					Error: &bridge.ErrorPayload{Code: "CANCELLED", Message: "已取消保存"},
				}
				return req, &r
			}
			chosen = picked
		}
		params["destDir"] = chosen
		encoded, _ := json.Marshal(params)
		req.Params = encoded
	}
	return req, nil
}

func marshalResp(resp bridge.Response) string {
	b, err := json.Marshal(resp)
	if err != nil {
		return `{"ok":false,"error":{"code":"INTERNAL","message":"序列化失败"}}`
	}
	return string(b)
}
