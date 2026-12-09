package com.dropdrop.app

import org.json.JSONArray
import org.json.JSONObject

data class PickedFileItem(
    val path: String,
    val name: String,
    val size: Long
)

sealed class QrScanResult {
    data class Scanned(val uri: String) : QrScanResult()
    data object Cancelled : QrScanResult()
    data object Unsupported : QrScanResult()
}

interface AndroidPlatformAdapter {
    fun pickFilesBlocking(): List<PickedFileItem>
    fun scanQrBlocking(): QrScanResult
    fun readClipboardBlocking(): String
    fun writeClipboardBlocking(text: String)
    fun defaultReceiveDir(): String
    fun onHostStarted(hostAddr: String)
    fun onHostStopped()
}

/**
 * Unified DropdropBridge RPC controller for the Android WebView shell.
 * Keeps platform responsibilities razor-thin and delegates all protocol/crypto logic to Go Core.
 */
class DropdropBridgeController(
    private val core: CoreNodeAdapter,
    private val platform: AndroidPlatformAdapter
) {
    fun handleRequest(reqJson: String, onEvent: (String) -> Unit): String {
        val req = runCatching { JSONObject(reqJson) }.getOrNull()
            ?: return errorJson("", "BAD_REQUEST", "请求格式无效")

        val id = req.optString("id", "")
        val method = req.optString("method", "")

        return when (method) {
            "pickFiles" -> handlePickFiles(id)
            "readClipboard" -> handleReadClipboard(id)
            "writeClipboard" -> handleWriteClipboard(id, req.optJSONObject("params"))
            "scanQr" -> handleScanQr(id)
            "startHost" -> {
                val raw = core.dispatchJson(reqJson, onEvent)
                runCatching {
                    val parsed = JSONObject(raw)
                    if (parsed.optBoolean("ok")) {
                        val addr = parsed.optJSONObject("data")?.optString("hostAddr").orEmpty()
                        platform.onHostStarted(addr)
                    }
                }
                raw
            }
            "stop" -> {
                val raw = core.dispatchJson(reqJson, onEvent)
                platform.onHostStopped()
                raw
            }
            "receiveByCode", "receiveByQr" -> {
                val params = req.optJSONObject("params") ?: JSONObject()
                if (params.optString("destDir", "").isEmpty()) {
                    params.put("destDir", platform.defaultReceiveDir())
                    req.put("params", params)
                }
                core.dispatchJson(req.toString(), onEvent)
            }
            else -> core.dispatchJson(reqJson, onEvent)
        }
    }

    fun shutdown() {
        core.stop()
        platform.onHostStopped()
    }

    private fun handleReadClipboard(id: String): String {
        return runCatching {
            val text = platform.readClipboardBlocking()
            okJson(id, JSONObject().put("text", text))
        }.getOrElse {
            errorJson(id, "CLIPBOARD_READ_FAILED", "读取系统剪切板失败")
        }
    }

    private fun handleWriteClipboard(id: String, params: JSONObject?): String {
        val text = params?.optString("text")
            ?: return errorJson(id, "BAD_REQUEST", "剪切板写入参数无效")
        return runCatching {
            platform.writeClipboardBlocking(text)
            okJson(id, JSONObject().put("written", true))
        }.getOrElse {
            errorJson(id, "CLIPBOARD_WRITE_FAILED", "写入系统剪切板失败")
        }
    }

    private fun handlePickFiles(id: String): String {
        return runCatching {
            val picked = platform.pickFilesBlocking()
            val arr = JSONArray()
            for (item in picked) {
                arr.put(
                    JSONObject()
                        .put("path", item.path)
                        .put("name", item.name)
                        .put("size", item.size)
                )
            }
            okJson(id, JSONObject().put("files", arr))
        }.getOrElse {
            errorJson(id, "PICK_FAILED", "选择文件失败")
        }
    }

    private fun handleScanQr(id: String): String {
        return when (val result = platform.scanQrBlocking()) {
            is QrScanResult.Scanned -> okJson(id, JSONObject().put("uri", result.uri))
            QrScanResult.Cancelled -> okJson(id, JSONObject().put("cancelled", true))
            QrScanResult.Unsupported -> okJson(id, JSONObject().put("unsupported", true))
        }
    }

    private fun okJson(id: String, data: JSONObject): String =
        JSONObject().put("id", id).put("ok", true).put("data", data).toString()

    private fun errorJson(id: String, code: String, message: String): String =
        JSONObject()
            .put("id", id)
            .put("ok", false)
            .put("error", JSONObject().put("code", code).put("message", message))
            .toString()
}
