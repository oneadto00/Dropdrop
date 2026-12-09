import Foundation
import WebKit

#if canImport(SwiftUI)
import SwiftUI
#endif

#if os(iOS)
import UIKit
#elseif os(macOS)
import AppKit
#endif

/// Coordinator connecting WKWebView `window.webkit.messageHandlers.dropdrop`
/// to `DropdropBridgeController` on a background queue and resolving callbacks on MainActor.
public final class DropdropWebCoordinator: NSObject, WKScriptMessageHandler {
    private let controller: DropdropBridgeController
    private let workerQueue = DispatchQueue(label: "com.dropdrop.apple.bridge", qos: .userInitiated)
    public weak var webView: WKWebView?

    public init(controller: DropdropBridgeController) {
        self.controller = controller
    }

    public func userContentController(
        _ userContentController: WKUserContentController,
        didReceive message: WKScriptMessage
    ) {
        guard message.name == "dropdrop", let raw = message.body as? String else {
            return
        }
        let targetWebView = self.webView
        let ctrl = self.controller
        workerQueue.async {
            let responseJSON = ctrl.handleRequest(raw) { eventJSON in
                DispatchQueue.main.async {
                    Self.evaluateCallback(webView: targetWebView, fn: "__dropdropEvent", payload: eventJSON)
                }
            }
            DispatchQueue.main.async {
                Self.evaluateCallback(webView: targetWebView, fn: "__dropdropResolve", payload: responseJSON)
            }
        }
    }

    @MainActor
    private static func evaluateCallback(webView: WKWebView?, fn: String, payload: String) {
        guard
            let webView,
            let quotedData = try? JSONSerialization.data(withJSONObject: [payload]),
            let quotedArray = String(data: quotedData, encoding: .utf8)
        else {
            return
        }
        let js = "window.\(fn) && window.\(fn)(\(quotedArray)[0]);"
        webView.evaluateJavaScript(js, completionHandler: nil)
    }

    public static func makeConfiguredWebView(coordinator: DropdropWebCoordinator) -> WKWebView {
        let userContent = WKUserContentController()
        userContent.add(coordinator, name: "dropdrop")

        let cfg = WKWebViewConfiguration()
        cfg.userContentController = userContent
        cfg.websiteDataStore = .nonPersistent() // Zero browser cache / zero cookies.

        let webView = WKWebView(frame: .zero, configuration: cfg)
        coordinator.webView = webView

        if let indexURL = DropdropBridgeController.bundledWebIndexURL() {
            webView.loadFileURL(indexURL, allowingReadAccessTo: indexURL.deletingLastPathComponent())
        }
        return webView
    }
}

#if os(iOS)
public final class IOSPlatformKeepAwake: @unchecked Sendable {
    public static func set(_ active: Bool) {
        DispatchQueue.main.async {
            UIApplication.shared.isIdleTimerDisabled = active
        }
    }
}

public enum AppleSystemClipboard {
    @MainActor
    public static func read() -> String {
        UIPasteboard.general.string ?? ""
    }

    @MainActor
    public static func write(_ text: String) {
        UIPasteboard.general.string = text
    }
}
#elseif os(macOS)
public enum AppleSystemClipboard {
    @MainActor
    public static func read() -> String {
        NSPasteboard.general.string(forType: .string) ?? ""
    }

    @MainActor
    public static func write(_ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
    }
}
#endif
