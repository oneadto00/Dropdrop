export type DeviceOS = "windows" | "macos" | "ios" | "android" | "linux";
export type Role = "idle" | "host" | "client";

export interface NodeStatus {
  role: Role;
  deviceId: string;
  deviceOS: DeviceOS;
  hostId?: string;
  hostOS?: string;
  hostAddr?: string;
  joinUri?: string;
  fingerprint?: string;
}

export interface PickedFile {
  path: string;
  name: string;
  size: number;
}

export interface SendTicket {
  code: string;
  pickupUri: string;
  expiresAtUnixMs: number;
  fileCount: number;
  totalBytes: number;
}

export interface SavedFile {
  name: string;
  path: string;
  size: number;
}

export interface ProgressEventData {
  direction: "send" | "receive";
  transferredBytes: number;
  totalBytes: number;
}

export interface ClipboardPeer {
  peerId: string;
  deviceOS: DeviceOS;
  label: string;
  connectedAtUnixMs: number;
}

export interface ClipboardPeersPayload {
  selfPeerId: string;
  peers: ClipboardPeer[];
}

export interface ClipboardIncomingPayload {
  fromPeerId: string;
  fromOS: DeviceOS;
  fromLabel: string;
  text: string;
  charCount: number;
  sentAtUnixMs: number;
}

export interface BridgeEvent {
  event: "progress" | "status" | "clipboardPeers" | "clipboardIncoming";
  data:
    | ProgressEventData
    | NodeStatus
    | ClipboardPeersPayload
    | ClipboardIncomingPayload;
}

export interface BridgeError {
  code: string;
  message: string;
}

export interface BridgeResponse<T = unknown> {
  id: string;
  ok: boolean;
  data?: T;
  error?: BridgeError;
}

export interface NativeTransport {
  postMessage(requestJSON: string): void | Promise<string>;
}

export class DropdropBridgeError extends Error {
  constructor(
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = "DropdropBridgeError";
  }
}

declare global {
  interface Window {
    webkit?: {
      messageHandlers?: {
        dropdrop?: { postMessage(msg: string): void };
      };
    };
    DropdropAndroid?: { postMessage(msg: string): void };
    DropdropDesktop?: { invoke(msg: string): Promise<string> | string };
    go?: {
      main?: {
        App?: { Invoke(msg: string): Promise<string> };
      };
    };
    runtime?: {
      EventsOn(eventName: string, callback: (payload: string) => void): () => void;
    };
    __dropdropResolve?: (responseJSON: string) => void;
    __dropdropEvent?: (eventJSON: string) => void;
  }
}

type PendingCall = {
  resolve: (value: unknown) => void;
  reject: (err: Error) => void;
};

type EventHandler = (ev: BridgeEvent) => void;

export class BridgeClient {
  private seq = 0;
  private pending = new Map<string, PendingCall>();
  private listeners = new Set<EventHandler>();
  private customTransport?: NativeTransport;

  constructor(transport?: NativeTransport) {
    this.customTransport = transport;
    if (typeof window !== "undefined") {
      window.__dropdropResolve = (raw: string) => this.handleResponse(raw);
      window.__dropdropEvent = (raw: string) => this.handleEvent(raw);
      if (window.runtime?.EventsOn) {
        window.runtime.EventsOn("dropdrop:event", (raw: string) =>
          this.handleEvent(raw),
        );
      }
    }
  }

  setTransport(transport?: NativeTransport) {
    this.customTransport = transport;
  }

  onEvent(handler: EventHandler): () => void {
    this.listeners.add(handler);
    return () => this.listeners.delete(handler);
  }

  handleResponse(raw: string) {
    let resp: BridgeResponse;
    try {
      resp = JSON.parse(raw) as BridgeResponse;
    } catch {
      return;
    }
    const call = this.pending.get(resp.id);
    if (!call) return;
    this.pending.delete(resp.id);
    if (resp.ok) {
      call.resolve(resp.data);
    } else {
      call.reject(
        new DropdropBridgeError(
          resp.error?.code ?? "INTERNAL",
          resp.error?.message ?? "操作失败，请重试",
        ),
      );
    }
  }

  handleEvent(raw: string) {
    try {
      const ev = JSON.parse(raw) as BridgeEvent;
      for (const listener of this.listeners) listener(ev);
    } catch {
      // Ignore malformed native event frames.
    }
  }

  invoke<T>(method: string, params: Record<string, unknown> = {}): Promise<T> {
    const id = String(++this.seq);
    const payload = JSON.stringify({ id, method, params });

    return new Promise<T>((resolve, reject) => {
      this.pending.set(id, {
        resolve: resolve as (v: unknown) => void,
        reject,
      });

      try {
        const transport = this.resolveTransport();
        const maybeResult = transport.postMessage(payload);
        if (maybeResult && typeof (maybeResult as Promise<string>).then === "function") {
          (maybeResult as Promise<string>)
            .then((raw) => {
              if (typeof raw === "string") this.handleResponse(raw);
            })
            .catch((err) => {
              this.pending.delete(id);
              reject(err instanceof Error ? err : new Error(String(err)));
            });
        }
      } catch (err) {
        this.pending.delete(id);
        reject(err instanceof Error ? err : new Error(String(err)));
      }
    });
  }

  private resolveTransport(): NativeTransport {
    if (this.customTransport) return this.customTransport;
    if (typeof window !== "undefined") {
      if (window.DropdropDesktop?.invoke) {
        return {
          postMessage: (msg) => Promise.resolve(window.DropdropDesktop!.invoke(msg)),
        };
      }
      if (window.go?.main?.App?.Invoke) {
        return {
          postMessage: (msg) => window.go!.main!.App!.Invoke(msg),
        };
      }
      if (window.webkit?.messageHandlers?.dropdrop?.postMessage) {
        return {
          postMessage: (msg) =>
            window.webkit!.messageHandlers!.dropdrop!.postMessage(msg),
        };
      }
      if (window.DropdropAndroid?.postMessage) {
        return {
          postMessage: (msg) => window.DropdropAndroid!.postMessage(msg),
        };
      }
    }
    throw new DropdropBridgeError("NO_BRIDGE", "未检测到原生运行环境");
  }

  boot(timeoutMs = 800) {
    return this.invoke<NodeStatus>("boot", { timeoutMs });
  }

  startHost() {
    return this.invoke<NodeStatus>("startHost");
  }

  stop() {
    return this.invoke<NodeStatus>("stop");
  }

  status() {
    return this.invoke<NodeStatus>("status");
  }

  connectJoinUri(uri: string) {
    return this.invoke<NodeStatus>("connectJoinUri", { uri });
  }

  pickFiles() {
    return this.invoke<{ files: PickedFile[] }>("pickFiles");
  }

  sendFiles(paths: string[]) {
    return this.invoke<SendTicket>("sendFiles", { paths });
  }

  receiveByCode(code: string) {
    return this.invoke<{ saved: SavedFile[] }>("receiveByCode", { code });
  }

  receiveByQr(uri: string) {
    return this.invoke<{ saved: SavedFile[] }>("receiveByQr", { uri });
  }

  scanQr() {
    return this.invoke<{ uri?: string; cancelled?: boolean; unsupported?: boolean }>(
      "scanQr",
    );
  }

  clipboardJoin() {
    return this.invoke<ClipboardPeersPayload>("clipboardJoin");
  }

  clipboardLeave() {
    return this.invoke<{ left: boolean }>("clipboardLeave");
  }

  clipboardPeers() {
    return this.invoke<ClipboardPeersPayload>("clipboardPeers");
  }

  clipboardSend(targetPeerId: string, text: string) {
    return this.invoke<{ sent: boolean }>("clipboardSend", {
      targetPeerId,
      text,
    });
  }

  readClipboard() {
    return this.invoke<{ text: string }>("readClipboard");
  }

  writeClipboard(text: string) {
    return this.invoke<{ written: boolean }>("writeClipboard", { text });
  }
}

export const defaultBridge = new BridgeClient();
