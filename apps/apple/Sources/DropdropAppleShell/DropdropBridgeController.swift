import Foundation

public struct ApplePickedFile: Sendable, Equatable {
    public let path: String
    public let name: String
    public let size: Int64

    public init(path: String, name: String, size: Int64) {
        self.path = path
        self.name = name
        self.size = size
    }
}

public enum AppleQRScanResult: Sendable, Equatable {
    case scanned(uri: String)
    case cancelled
    case unsupported
}

/// Decouples gomobile-generated `DropdropCore.xcframework` (`MobileNode`)
/// so Swift Package unit tests run identically without requiring iOS Simulator.
public protocol CoreNodeAdapting: Sendable {
    func dispatchJSON(_ requestJSON: String, onEvent: @escaping @Sendable (String) -> Void) -> String
    func stop()
}

public protocol ApplePlatformAdapting: Sendable {
    func pickFiles() -> [ApplePickedFile]
    func scanQR() -> AppleQRScanResult
    func readClipboard() -> String
    func writeClipboard(_ text: String)
    func defaultReceiveDir() -> String
    func setHostKeepAwake(_ active: Bool)
}

/// Thin Apple shell RPC router implementing the exact same DropdropBridge contract
/// as Desktop (Go) and Android (Kotlin).
public final class DropdropBridgeController: Sendable {
    private let core: any CoreNodeAdapting
    private let platform: any ApplePlatformAdapting

    public init(core: any CoreNodeAdapting, platform: any ApplePlatformAdapting) {
        self.core = core
        self.platform = platform
    }

    public func handleRequest(
        _ requestJSON: String,
        onEvent: @escaping @Sendable (String) -> Void
    ) -> String {
        guard
            let data = requestJSON.data(using: .utf8),
            var req = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
        else {
            return makeErrorJSON(id: "", code: "BAD_REQUEST", message: "请求格式无效")
        }

        let id = req["id"] as? String ?? ""
        let method = req["method"] as? String ?? ""

        switch method {
        case "pickFiles":
            let files = platform.pickFiles().map { item -> [String: Any] in
                ["path": item.path, "name": item.name, "size": item.size]
            }
            return makeOKJSON(id: id, data: ["files": files])

        case "readClipboard":
            return makeOKJSON(id: id, data: ["text": platform.readClipboard()])

        case "writeClipboard":
            guard
                let params = req["params"] as? [String: Any],
                let text = params["text"] as? String
            else {
                return makeErrorJSON(id: id, code: "BAD_REQUEST", message: "剪切板写入参数无效")
            }
            platform.writeClipboard(text)
            return makeOKJSON(id: id, data: ["written": true])

        case "scanQr":
            switch platform.scanQR() {
            case .scanned(let uri):
                return makeOKJSON(id: id, data: ["uri": uri])
            case .cancelled:
                return makeOKJSON(id: id, data: ["cancelled": true])
            case .unsupported:
                return makeOKJSON(id: id, data: ["unsupported": true])
            }

        case "startHost":
            let raw = core.dispatchJSON(requestJSON, onEvent: onEvent)
            if let respData = raw.data(using: .utf8),
               let obj = (try? JSONSerialization.jsonObject(with: respData)) as? [String: Any],
               obj["ok"] as? Bool == true {
                platform.setHostKeepAwake(true)
            }
            return raw

        case "stop":
            let raw = core.dispatchJSON(requestJSON, onEvent: onEvent)
            platform.setHostKeepAwake(false)
            return raw

        case "receiveByCode", "receiveByQr":
            var params = req["params"] as? [String: Any] ?? [:]
            if (params["destDir"] as? String ?? "").isEmpty {
                params["destDir"] = platform.defaultReceiveDir()
                req["params"] = params
            }
            guard
                let forwardedData = try? JSONSerialization.data(withJSONObject: req),
                let forwardedJSON = String(data: forwardedData, encoding: .utf8)
            else {
                return makeErrorJSON(id: id, code: "INTERNAL", message: "请求编码失败")
            }
            return core.dispatchJSON(forwardedJSON, onEvent: onEvent)

        default:
            return core.dispatchJSON(requestJSON, onEvent: onEvent)
        }
    }

    public func shutdown() {
        core.stop()
        platform.setHostKeepAwake(false)
    }

    /// Returns the URL of the bundled local WebView entrypoint (`Resources/web/index.html`).
    public static func bundledWebIndexURL() -> URL? {
        Bundle.module.url(forResource: "index", withExtension: "html", subdirectory: "web")
    }

    private func makeOKJSON(id: String, data: [String: Any]) -> String {
        let obj: [String: Any] = ["id": id, "ok": true, "data": data]
        return encodeJSON(obj)
    }

    private func makeErrorJSON(id: String, code: String, message: String) -> String {
        let obj: [String: Any] = [
            "id": id,
            "ok": false,
            "error": ["code": code, "message": message],
        ]
        return encodeJSON(obj)
    }

    private func encodeJSON(_ obj: [String: Any]) -> String {
        guard
            let data = try? JSONSerialization.data(withJSONObject: obj),
            let str = String(data: data, encoding: .utf8)
        else {
            return #"{"ok":false,"error":{"code":"INTERNAL","message":"序列化失败"}}"#
        }
        return str
    }
}
