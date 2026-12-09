import Foundation
import SwiftUI
import WebKit
import DropdropAppleShell
import DropdropCore

#if os(macOS)
import AppKit
#elseif os(iOS)
import UIKit
#endif

private final class ResultBox<T>: @unchecked Sendable {
    var value: T
    init(_ value: T) { self.value = value }
}

private final class EventBridgeBox: NSObject, MobileEventListenerProtocol, @unchecked Sendable {
    private let callback: @Sendable (String) -> Void

    init(callback: @escaping @Sendable (String) -> Void) {
        self.callback = callback
    }

    func onEvent(_ eventJSON: String?) {
        if let eventJSON {
            callback(eventJSON)
        }
    }
}

private final class GoMobileCoreNode: CoreNodeAdapting, @unchecked Sendable {
    private let node: MobileNode

    init(deviceOS: String, spoolDir: String) throws {
        var err: NSError?
        guard let created = MobileNewNode(deviceOS, spoolDir, &err) else {
            throw err ?? NSError(domain: "Dropdrop", code: -1)
        }
        self.node = created
    }

    func dispatchJSON(_ requestJSON: String, onEvent: @escaping @Sendable (String) -> Void) -> String {
        let listener = EventBridgeBox(callback: onEvent)
        return node.dispatchJSON(requestJSON, listener: listener)
    }

    func stop() {
        try? node.stop()
    }
}

private final class AppleNativePlatform: ApplePlatformAdapting, @unchecked Sendable {
    func pickFiles() -> [ApplePickedFile] {
        #if os(macOS)
        let box = ResultBox<[ApplePickedFile]>([])
        let sem = DispatchSemaphore(value: 0)
        DispatchQueue.main.async {
            MainActor.assumeIsolated {
                let panel = NSOpenPanel()
                panel.canChooseFiles = true
                panel.canChooseDirectories = false
                panel.allowsMultipleSelection = true
                if panel.runModal() == .OK {
                    var picked: [ApplePickedFile] = []
                    for url in panel.urls {
                        let size = (try? url.resourceValues(forKeys: [.fileSizeKey]).fileSize).map(Int64.init) ?? 0
                        picked.append(ApplePickedFile(path: url.path, name: url.lastPathComponent, size: size))
                    }
                    box.value = picked
                }
            }
            sem.signal()
        }
        sem.wait()
        return box.value
        #else
        return []
        #endif
    }

    func scanQR() -> AppleQRScanResult {
        .unsupported
    }

    func readClipboard() -> String {
        let box = ResultBox("")
        let sem = DispatchSemaphore(value: 0)
        DispatchQueue.main.async {
            MainActor.assumeIsolated {
                box.value = AppleSystemClipboard.read()
            }
            sem.signal()
        }
        sem.wait()
        return box.value
    }

    func writeClipboard(_ text: String) {
        let sem = DispatchSemaphore(value: 0)
        DispatchQueue.main.async {
            MainActor.assumeIsolated {
                AppleSystemClipboard.write(text)
            }
            sem.signal()
        }
        sem.wait()
    }

    func defaultReceiveDir() -> String {
        #if os(macOS)
        let base = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        #else
        let base = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        #endif
        let dir = base.appendingPathComponent("Dropdrop", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.path
    }

    func setHostKeepAwake(_ active: Bool) {
        #if os(iOS)
        IOSPlatformKeepAwake.set(active)
        #endif
    }
}

#if os(macOS)
private struct WebViewContainer: NSViewRepresentable {
    let coordinator: DropdropWebCoordinator

    func makeNSView(context: Context) -> WKWebView {
        DropdropWebCoordinator.makeConfiguredWebView(coordinator: coordinator)
    }

    func updateNSView(_ nsView: WKWebView, context: Context) {}
}
#elseif os(iOS)
private struct WebViewContainer: UIViewRepresentable {
    let coordinator: DropdropWebCoordinator

    func makeUIView(context: Context) -> WKWebView {
        DropdropWebCoordinator.makeConfiguredWebView(coordinator: coordinator)
    }

    func updateUIView(_ uiView: WKWebView, context: Context) {}
}
#endif

@main
struct DropdropApp: App {
    private let controller: DropdropBridgeController
    private let coordinator: DropdropWebCoordinator

    init() {
        #if os(macOS)
        let osName = "macos"
        #else
        let osName = "ios"
        #endif
        let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        let spoolDir = caches.appendingPathComponent("dropdrop-spool", isDirectory: true).path
        let core = try! GoMobileCoreNode(deviceOS: osName, spoolDir: spoolDir)
        let ctrl = DropdropBridgeController(core: core, platform: AppleNativePlatform())
        self.controller = ctrl
        self.coordinator = DropdropWebCoordinator(controller: ctrl)
    }

    var body: some Scene {
        WindowGroup {
            WebViewContainer(coordinator: coordinator)
                .ignoresSafeArea()
                #if os(macOS)
                .frame(minWidth: 380, minHeight: 560)
                #endif
        }
    }
}
