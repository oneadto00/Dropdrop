package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/oneadto00/dropdrop/core/clipboard"
	"github.com/oneadto00/dropdrop/core/crypto"
	"github.com/oneadto00/dropdrop/core/engine"
	"github.com/oneadto00/dropdrop/core/spool"
	"github.com/oneadto00/dropdrop/core/transport"
)

// Request is the single JSON RPC envelope shared by UI, Desktop, Android, and Apple shells.
type Request struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Response struct {
	ID    string        `json:"id"`
	OK    bool          `json:"ok"`
	Data  any           `json:"data,omitempty"`
	Error *ErrorPayload `json:"error,omitempty"`
}

type Event struct {
	Event string `json:"event"`
	Data  any    `json:"data"`
}

type ProgressData struct {
	Direction        string `json:"direction"` // "send" | "receive"
	TransferredBytes int64  `json:"transferredBytes"`
	TotalBytes       int64  `json:"totalBytes"`
}

// Emitter delivers asynchronous bridge events (such as transfer progress) back to the WebView.
type Emitter func(eventJSON string)

// Router executes all core engine methods identically across every platform shell.
type Router struct {
	eng *engine.Engine
}

func NewRouter(eng *engine.Engine) *Router {
	return &Router{eng: eng}
}

func (r *Router) DispatchJSON(ctx context.Context, reqJSON string, emit Emitter) string {
	var req Request
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		return encodeResp(Response{
			OK:    false,
			Error: &ErrorPayload{Code: "BAD_REQUEST", Message: "请求格式无效"},
		})
	}
	resp := r.Dispatch(ctx, req, emit)
	return encodeResp(resp)
}

func (r *Router) Dispatch(ctx context.Context, req Request, emit Emitter) Response {
	switch req.Method {
	case "status":
		return Response{ID: req.ID, OK: true, Data: r.eng.Status()}

	case "boot":
		var p struct {
			TimeoutMs int64 `json:"timeoutMs"`
		}
		_ = json.Unmarshal(req.Params, &p)
		bootCtx := ctx
		var cancel context.CancelFunc
		if p.TimeoutMs > 0 {
			bootCtx, cancel = context.WithTimeout(ctx, time.Duration(p.TimeoutMs)*time.Millisecond+3*time.Second)
			defer cancel()
		}
		st, err := r.eng.Boot(bootCtx)
		if err != nil {
			return failResp(req.ID, err)
		}
		return Response{ID: req.ID, OK: true, Data: st}

	case "startHost":
		st, err := r.eng.StartHost()
		if err != nil {
			return failResp(req.ID, err)
		}
		emitEvent(emit, "status", st)
		return Response{ID: req.ID, OK: true, Data: st}

	case "stop":
		if err := r.eng.Stop(); err != nil {
			return failResp(req.ID, err)
		}
		st := r.eng.Status()
		emitEvent(emit, "status", st)
		return Response{ID: req.ID, OK: true, Data: st}

	case "connectJoinUri":
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.URI == "" {
			return Response{ID: req.ID, OK: false, Error: &ErrorPayload{Code: "BAD_REQUEST", Message: "连接地址无效"}}
		}
		st, err := r.eng.ConnectJoinURI(ctx, p.URI)
		if err != nil {
			return failResp(req.ID, err)
		}
		emitEvent(emit, "status", st)
		return Response{ID: req.ID, OK: true, Data: st}

	case "sendFiles":
		var p struct {
			Paths []string `json:"paths"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || len(p.Paths) == 0 {
			return Response{ID: req.ID, OK: false, Error: &ErrorPayload{Code: "BAD_REQUEST", Message: "请选择要发送的文件"}}
		}
		ticket, err := r.eng.SendFiles(ctx, p.Paths, func(sent, total int64) {
			emitEvent(emit, "progress", ProgressData{
				Direction:        "send",
				TransferredBytes: sent,
				TotalBytes:       total,
			})
		})
		if err != nil {
			return failResp(req.ID, err)
		}
		return Response{ID: req.ID, OK: true, Data: ticket}

	case "receiveByCode":
		var p struct {
			Code    string `json:"code"`
			DestDir string `json:"destDir"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Code == "" || p.DestDir == "" {
			return Response{ID: req.ID, OK: false, Error: &ErrorPayload{Code: "BAD_REQUEST", Message: "请输入 6 位取件码并选择保存目录"}}
		}
		saved, err := r.eng.ReceiveByCode(ctx, p.Code, p.DestDir, func(rcvd int64) {
			emitEvent(emit, "progress", ProgressData{
				Direction:        "receive",
				TransferredBytes: rcvd,
			})
		})
		if err != nil {
			return failResp(req.ID, err)
		}
		return Response{ID: req.ID, OK: true, Data: map[string]any{"saved": saved}}

	case "receiveByQr":
		var p struct {
			URI     string `json:"uri"`
			DestDir string `json:"destDir"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.URI == "" || p.DestDir == "" {
			return Response{ID: req.ID, OK: false, Error: &ErrorPayload{Code: "BAD_REQUEST", Message: "二维码无效或未指定保存目录"}}
		}
		saved, err := r.eng.ReceiveByQR(ctx, p.URI, p.DestDir, func(rcvd int64) {
			emitEvent(emit, "progress", ProgressData{
				Direction:        "receive",
				TransferredBytes: rcvd,
			})
		})
		if err != nil {
			return failResp(req.ID, err)
		}
		return Response{ID: req.ID, OK: true, Data: map[string]any{"saved": saved}}

	case "clipboardJoin":
		err := r.eng.JoinClipboard(
			ctx,
			func(peers []clipboard.PeerInfo) {
				emitEvent(emit, "clipboardPeers", map[string]any{
					"selfPeerId": r.eng.Status().DeviceID,
					"peers":      peers,
				})
			},
			func(msg engine.ClipboardMessage) {
				emitEvent(emit, "clipboardIncoming", msg)
			},
		)
		if err != nil {
			return failResp(req.ID, err)
		}
		return Response{
			ID: req.ID,
			OK: true,
			Data: map[string]any{
				"selfPeerId": r.eng.Status().DeviceID,
				"peers":      r.eng.ClipboardPeers(),
			},
		}

	case "clipboardLeave":
		r.eng.LeaveClipboard()
		return Response{ID: req.ID, OK: true, Data: map[string]any{"left": true}}

	case "clipboardPeers":
		return Response{
			ID: req.ID,
			OK: true,
			Data: map[string]any{
				"selfPeerId": r.eng.Status().DeviceID,
				"peers":      r.eng.ClipboardPeers(),
			},
		}

	case "clipboardSend":
		var p struct {
			TargetPeerID string `json:"targetPeerId"`
			Text         string `json:"text"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.TargetPeerID == "" {
			return Response{ID: req.ID, OK: false, Error: &ErrorPayload{Code: "BAD_REQUEST", Message: "请先选择目标在线设备"}}
		}
		if err := r.eng.SendClipboardText(ctx, p.TargetPeerID, p.Text); err != nil {
			return failResp(req.ID, err)
		}
		return Response{ID: req.ID, OK: true, Data: map[string]any{"sent": true}}

	default:
		return Response{
			ID:    req.ID,
			OK:    false,
			Error: &ErrorPayload{Code: "UNKNOWN_METHOD", Message: "不支持的操作"},
		}
	}
}

func emitEvent(emit Emitter, name string, data any) {
	if emit == nil {
		return
	}
	b, err := json.Marshal(Event{Event: name, Data: data})
	if err == nil {
		emit(string(b))
	}
}

func encodeResp(resp Response) string {
	b, err := json.Marshal(resp)
	if err != nil {
		return `{"ok":false,"error":{"code":"INTERNAL","message":"内部序列化失败"}}`
	}
	return string(b)
}

func failResp(id string, err error) Response {
	code, msg := classifyError(err)
	return Response{
		ID:    id,
		OK:    false,
		Error: &ErrorPayload{Code: code, Message: msg},
	}
}

func classifyError(err error) (string, string) {
	switch {
	case errors.Is(err, crypto.ErrInvalidCode):
		return "INVALID_CODE", "请输入 6 位数字取件码"
	case errors.Is(err, crypto.ErrInvalidManifest):
		return "INVALID_FILES", "文件列表无效，请重新选择"
	case errors.Is(err, crypto.ErrDecryptionFailed), errors.Is(err, crypto.ErrCorruptCiphertext), errors.Is(err, crypto.ErrTruncatedStream):
		return "DECRYPT_FAILED", "文件解密校验失败，密文已销毁"
	case errors.Is(err, spool.ErrDropUnavailable):
		return "DROP_UNAVAILABLE", "取件码无效、已过期或已被提取"
	case errors.Is(err, spool.ErrRateLimited):
		return "RATE_LIMITED", "尝试次数过多，请稍后再试"
	case errors.Is(err, spool.ErrSpoolFull):
		return "SPOOL_FULL", "宿主机临时暂存空间不足"
	case errors.Is(err, transport.ErrFingerprintMismatch):
		return "TRUST_FAILED", "宿主机证书指纹不匹配"
	case errors.Is(err, engine.ErrInvalidQRURI):
		return "INVALID_QR", "二维码内容无效"
	case errors.Is(err, engine.ErrNotConnected):
		return "NOT_CONNECTED", "尚未连接局域网宿主机"
	case errors.Is(err, engine.ErrAlreadyActive):
		return "ALREADY_ACTIVE", "服务已在运行中"
	case errors.Is(err, clipboard.ErrTargetOffline):
		return "TARGET_OFFLINE", "目标设备已离线，剪切板未发送"
	case errors.Is(err, clipboard.ErrSenderOffline):
		return "SENDER_OFFLINE", "本机未加入剪切板在线通道"
	case errors.Is(err, clipboard.ErrEmptyClipboard):
		return "EMPTY_CLIPBOARD", "本机剪切板为空"
	case errors.Is(err, clipboard.ErrClipboardTooLarge):
		return "CLIPBOARD_TOO_LARGE", "剪切板文本超过 256 KiB 上限"
	case errors.Is(err, clipboard.ErrSelfTarget):
		return "SELF_TARGET", "不能向本机发送剪切板"
	default:
		return "INTERNAL", "操作失败，请检查网络连接后重试"
	}
}
