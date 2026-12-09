import Foundation
import DropdropAppleShell

final class SelfTestCoreNode: CoreNodeAdapting, @unchecked Sendable {
    var stopped = false

    func dispatchJSON(_ requestJSON: String, onEvent: @escaping @Sendable (String) -> Void) -> String {
        guard
            let data = requestJSON.data(using: .utf8),
            let req = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
        else {
            return #"{"ok":false}"#
        }
        let id = req["id"] as? String ?? ""
        let method = req["method"] as? String ?? ""

        switch method {
        case "startHost":
            return #"{"id":"\#(id)","ok":true,"data":{"role":"host","hostAddr":"192.168.1.33:50001"}}"#
        case "stop":
            return #"{"id":"\#(id)","ok":true,"data":{"role":"idle"}}"#
        case "receiveByCode":
            let params = req["params"] as? [String: Any] ?? [:]
            let destDir = params["destDir"] as? String ?? ""
            return #"{"id":"\#(id)","ok":true,"data":{"destDirEcho":"\#(destDir)"}}"#
        default:
            return #"{"id":"\#(id)","ok":true,"data":{}}"#
        }
    }

    func stop() {
        stopped = true
    }
}

final class SelfTestApplePlatform: ApplePlatformAdapting, @unchecked Sendable {
    var keepAwakeHistory: [Bool] = []
    var files: [ApplePickedFile] = []
    var qrResult: AppleQRScanResult = .cancelled
    var clipboardText: String = "apple-clip-v2"

    func pickFiles() -> [ApplePickedFile] { files }
    func scanQR() -> AppleQRScanResult { qrResult }
    func readClipboard() -> String { clipboardText }
    func writeClipboard(_ text: String) { clipboardText = text }
    func defaultReceiveDir() -> String { "/Users/apple/Documents/Dropdrop" }
    func setHostKeepAwake(_ active: Bool) { keepAwakeHistory.append(active) }
}

func check(_ cond: Bool, _ msg: String) {
    if !cond {
        fputs("FAIL: \(msg)\n", stderr)
        exit(1)
    }
}

func parseJSON(_ raw: String) -> [String: Any] {
    guard
        let data = raw.data(using: .utf8),
        let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
    else {
        fputs("FAIL: invalid JSON \(raw)\n", stderr)
        exit(1)
    }
    return obj
}

// 1. Verify synced WebView index.html is packaged inside DropdropAppleShell bundle.
check(DropdropBridgeController.bundledWebIndexURL() != nil, "bundledWebIndexURL must exist")

// 2. Verify startHost / stop toggle iOS keep-awake cleanly.
let core = SelfTestCoreNode()
let platform = SelfTestApplePlatform()
let ctrl = DropdropBridgeController(core: core, platform: platform)

let startObj = parseJSON(ctrl.handleRequest(#"{"id":"1","method":"startHost"}"#) { _ in })
check(startObj["ok"] as? Bool == true, "startHost ok")
check(platform.keepAwakeHistory == [true], "startHost enables keep-awake")

let stopObj = parseJSON(ctrl.handleRequest(#"{"id":"2","method":"stop"}"#) { _ in })
check(stopObj["ok"] as? Bool == true, "stop ok")
check(platform.keepAwakeHistory == [true, false], "stop disables keep-awake")

// 3. Verify pickFiles & receiveByCode destDir injection contract.
platform.files = [ApplePickedFile(path: "/tmp/img.heic", name: "img.heic", size: 8192)]
let pickObj = parseJSON(ctrl.handleRequest(#"{"id":"3","method":"pickFiles"}"#) { _ in })
let pickData = pickObj["data"] as? [String: Any]
let files = pickData?["files"] as? [[String: Any]]
check(files?.count == 1 && files?[0]["name"] as? String == "img.heic", "pickFiles contract")

let recvObj = parseJSON(ctrl.handleRequest(#"{"id":"4","method":"receiveByCode","params":{"code":"998877"}}"#) { _ in })
let recvData = recvObj["data"] as? [String: Any]
check(recvData?["destDirEcho"] as? String == "/Users/apple/Documents/Dropdrop", "receiveByCode destDir injection")

// 4. Verify malformed JSON returns BAD_REQUEST envelope.
let badObj = parseJSON(ctrl.handleRequest("not-json") { _ in })
let badErr = badObj["error"] as? [String: Any]
check(badObj["ok"] as? Bool == false && badErr?["code"] as? String == "BAD_REQUEST", "BAD_REQUEST envelope")

// 5. Verify native clipboard read/write contract.
let clipReadObj = parseJSON(ctrl.handleRequest(#"{"id":"5","method":"readClipboard"}"#) { _ in })
let clipReadData = clipReadObj["data"] as? [String: Any]
check(clipReadData?["text"] as? String == "apple-clip-v2", "readClipboard contract")

let clipWriteObj = parseJSON(ctrl.handleRequest(#"{"id":"6","method":"writeClipboard","params":{"text":"from-windows"}}"#) { _ in })
check(clipWriteObj["ok"] as? Bool == true && platform.clipboardText == "from-windows", "writeClipboard contract")

print("PASS: DropdropAppleShell self-tests (5/5 assertions passed)")
