package com.dropdrop.app

import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.net.Uri
import android.os.Bundle
import android.os.Environment
import android.provider.OpenableColumns
import android.webkit.JavascriptInterface
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts
import androidx.webkit.WebViewAssetLoader
import org.json.JSONObject
import java.io.File
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors

class MainActivity : ComponentActivity(), AndroidPlatformAdapter {

    private lateinit var webView: WebView
    private lateinit var controller: DropdropBridgeController
    private val ioExecutor = Executors.newCachedThreadPool()

    @Volatile
    private var pickLatch: CountDownLatch? = null

    @Volatile
    private var lastPickedUris: List<Uri> = emptyList()

    private val openDocsLauncher =
        registerForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
            lastPickedUris = uris ?: emptyList()
            pickLatch?.countDown()
        }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        val spoolDir = File(cacheDir, "dropdrop-spool").absolutePath
        controller = DropdropBridgeController(
            core = GoMobileCoreNodeAdapter(spoolDir),
            platform = this
        )

        val assetLoader = WebViewAssetLoader.Builder()
            .addPathHandler("/assets/", WebViewAssetLoader.AssetsPathHandler(this))
            .build()

        webView = WebView(this).apply {
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = false
            settings.allowFileAccess = false
            settings.setSupportZoom(false)
            webViewClient = object : WebViewClient() {
                override fun shouldInterceptRequest(
                    view: WebView,
                    request: WebResourceRequest
                ): WebResourceResponse? = assetLoader.shouldInterceptRequest(request.url)
            }
            addJavascriptInterface(JsBridge(), "DropdropAndroid")
        }

        setContentView(webView)
        webView.loadUrl("https://appassets.androidplatform.net/assets/web/index.html")
    }

    override fun onDestroy() {
        controller.shutdown()
        ioExecutor.shutdownNow()
        super.onDestroy()
    }

    inner class JsBridge {
        @JavascriptInterface
        fun postMessage(reqJson: String) {
            ioExecutor.execute {
                val responseJson = controller.handleRequest(reqJson) { eventJson ->
                    runOnUiThread {
                        webView.evaluateJavascript(
                            "window.__dropdropEvent && window.__dropdropEvent(${JSONObject.quote(eventJson)})",
                            null
                        )
                    }
                }
                runOnUiThread {
                    webView.evaluateJavascript(
                        "window.__dropdropResolve && window.__dropdropResolve(${JSONObject.quote(responseJson)})",
                        null
                    )
                }
            }
        }
    }

    override fun pickFilesBlocking(): List<PickedFileItem> {
        val latch = CountDownLatch(1)
        pickLatch = latch
        lastPickedUris = emptyList()
        runOnUiThread { openDocsLauncher.launch(arrayOf("*/*")) }
        latch.await()

        val stagingDir = File(cacheDir, "pick-staging").apply {
            deleteRecursively()
            mkdirs()
        }

        val items = mutableListOf<PickedFileItem>()
        for ((index, uri) in lastPickedUris.withIndex()) {
            val displayName = resolveDisplayName(uri) ?: "file-$index"
            val safeName = displayName.replace('/', '_').replace('\\', '_')
            val outFile = File(stagingDir, safeName)
            contentResolver.openInputStream(uri)?.use { input ->
                outFile.outputStream().use { output -> input.copyTo(output) }
            }
            if (outFile.exists()) {
                items.add(PickedFileItem(outFile.absolutePath, safeName, outFile.length()))
            }
        }
        return items
    }

    override fun scanQrBlocking(): QrScanResult = QrScanResult.Unsupported

    override fun readClipboardBlocking(): String {
        val latch = CountDownLatch(1)
        var text = ""
        runOnUiThread {
            val mgr = getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
            val clip = mgr?.primaryClip
            if (clip != null && clip.itemCount > 0) {
                text = clip.getItemAt(0).coerceToText(this)?.toString().orEmpty()
            }
            latch.countDown()
        }
        latch.await()
        return text
    }

    override fun writeClipboardBlocking(text: String) {
        val latch = CountDownLatch(1)
        runOnUiThread {
            val mgr = getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
            mgr?.setPrimaryClip(ClipData.newPlainText("Dropdrop", text))
            latch.countDown()
        }
        latch.await()
    }

    override fun defaultReceiveDir(): String {
        val dir = File(
            getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: filesDir,
            "Dropdrop"
        )
        dir.mkdirs()
        return dir.absolutePath
    }

    override fun onHostStarted(hostAddr: String) {
        DropdropHostService.start(this, hostAddr)
    }

    override fun onHostStopped() {
        DropdropHostService.stop(this)
    }

    private fun resolveDisplayName(uri: Uri): String? {
        contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)
            ?.use { cursor ->
                if (cursor.moveToFirst()) return cursor.getString(0)
            }
        return null
    }
}
