import Foundation
import Testing
@testable import DropdropAppleShell

private final class FakeCoreNode: CoreNodeAdapting, @unchecked Sendable {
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

private final class FakeApplePlatform: ApplePlatformAdapting, @unchecked Sendable {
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

@Suite("DropdropAppleShell Bridge Tests")
struct DropdropBridgeControllerTests {
    @Test("Synced WebView index.html is packaged in Apple bundle")
    func bundledWebViewAssetsExistInPackage() {
        let url = DropdropBridgeController.bundledWebIndexURL()
        #expect(url != nil)
    }

    @Test("startHost and stop toggle keep-awake lifecycle")
    func startHostAndStopToggleKeepAwake() throws {
        let core = FakeCoreNode()
        let platform = FakeApplePlatform()
        let ctrl = DropdropBridgeController(core: core, platform: platform)

        let startRaw = ctrl.handleRequest(#"{"id":"1","method":"startHost"}"#) { _ in }
        let startObj = try #require(
            JSONSerialization.jsonObject(with: Data(startRaw.utf8)) as? [String: Any]
        )
        #expect(startObj["ok"] as? Bool == true)
        #expect(platform.keepAwakeHistory == [true])

        let stopRaw = ctrl.handleRequest(#"{"id":"2","method":"stop"}"#) { _ in }
        let stopObj = try #require(
            JSONSerialization.jsonObject(with: Data(stopRaw.utf8)) as? [String: Any]
        )
        #expect(stopObj["ok"] as? Bool == true)
        #expect(platform.keepAwakeHistory == [true, false])
    }

    @Test("pickFiles and receiveByCode match unified bridge contract")
    func pickFilesAndReceiveByCodeInjectDestDir() throws {
        let core = FakeCoreNode()
        let platform = FakeApplePlatform()
        platform.files = [ApplePickedFile(path: "/tmp/img.heic", name: "img.heic", size: 8192)]
        let ctrl = DropdropBridgeController(core: core, platform: platform)

        let pickRaw = ctrl.handleRequest(#"{"id":"3","method":"pickFiles"}"#) { _ in }
        let pickObj = try #require(
            JSONSerialization.jsonObject(with: Data(pickRaw.utf8)) as? [String: Any]
        )
        let dataObj = try #require(pickObj["data"] as? [String: Any])
        let files = try #require(dataObj["files"] as? [[String: Any]])
        #expect(files.count == 1)
        #expect(files[0]["name"] as? String == "img.heic")

        let recvRaw = ctrl.handleRequest(#"{"id":"4","method":"receiveByCode","params":{"code":"998877"}}"#) { _ in }
        let recvObj = try #require(
            JSONSerialization.jsonObject(with: Data(recvRaw.utf8)) as? [String: Any]
        )
        let recvData = try #require(recvObj["data"] as? [String: Any])
        #expect(recvData["destDirEcho"] as? String == "/Users/apple/Documents/Dropdrop")
    }

    @Test("malformed JSON returns BAD_REQUEST envelope")
    func malformedRequestReturnsBadRequest() throws {
        let ctrl = DropdropBridgeController(core: FakeCoreNode(), platform: FakeApplePlatform())
        let raw = ctrl.handleRequest("not-json") { _ in }
        let obj = try #require(
            JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [String: Any]
        )
        #expect(obj["ok"] as? Bool == false)
        let err = try #require(obj["error"] as? [String: Any])
        #expect(err["code"] as? String == "BAD_REQUEST")
    }

    @Test("readClipboard and writeClipboard follow unified bridge contract")
    func clipboardBridgeContract() throws {
        let platform = FakeApplePlatform()
        let ctrl = DropdropBridgeController(core: FakeCoreNode(), platform: platform)

        let readRaw = ctrl.handleRequest(#"{"id":"5","method":"readClipboard"}"#) { _ in }
        let readObj = try #require(JSONSerialization.jsonObject(with: Data(readRaw.utf8)) as? [String: Any])
        let readData = try #require(readObj["data"] as? [String: Any])
        #expect(readData["text"] as? String == "apple-clip-v2")

        let writeRaw = ctrl.handleRequest(#"{"id":"6","method":"writeClipboard","params":{"text":"from-windows"}}"#) { _ in }
        let writeObj = try #require(JSONSerialization.jsonObject(with: Data(writeRaw.utf8)) as? [String: Any])
        #expect(writeObj["ok"] as? Bool == true)
        #expect(platform.clipboardText == "from-windows")
    }
}
