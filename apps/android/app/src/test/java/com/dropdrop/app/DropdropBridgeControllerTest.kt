package com.dropdrop.app

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DropdropBridgeControllerTest {

    private class FakeCoreNode : CoreNodeAdapter {
        var lastRequest: String? = null
        var stopped = false

        override fun dispatchJson(reqJson: String, onEvent: (String) -> Unit): String {
            lastRequest = reqJson
            val req = JSONObject(reqJson)
            val id = req.optString("id")
            return when (req.optString("method")) {
                "startHost" -> JSONObject()
                    .put("id", id)
                    .put("ok", true)
                    .put("data", JSONObject().put("role", "host").put("hostAddr", "192.168.1.22:55110"))
                    .toString()
                "stop" -> JSONObject()
                    .put("id", id)
                    .put("ok", true)
                    .put("data", JSONObject().put("role", "idle"))
                    .toString()
                "receiveByCode" -> {
                    val destDir = req.getJSONObject("params").getString("destDir")
                    JSONObject()
                        .put("id", id)
                        .put("ok", true)
                        .put("data", JSONObject().put("destDirEcho", destDir))
                        .toString()
                }
                else -> JSONObject().put("id", id).put("ok", true).put("data", JSONObject()).toString()
            }
        }

        override fun stop() {
            stopped = true
        }
    }

    private class FakePlatform : AndroidPlatformAdapter {
        var startedAddr: String? = null
        var stopCount = 0
        var picked: List<PickedFileItem> = emptyList()
        var scanResult: QrScanResult = QrScanResult.Cancelled
        var clipboardText: String = "android-clip-v2"

        override fun pickFilesBlocking(): List<PickedFileItem> = picked
        override fun scanQrBlocking(): QrScanResult = scanResult
        override fun readClipboardBlocking(): String = clipboardText
        override fun writeClipboardBlocking(text: String) {
            clipboardText = text
        }
        override fun defaultReceiveDir(): String = "/storage/emulated/0/Download/Dropdrop"
        override fun onHostStarted(hostAddr: String) {
            startedAddr = hostAddr
        }
        override fun onHostStopped() {
            stopCount++
        }
    }

    @Test
    fun startHostAndStopTriggerForegroundServiceLifecycle() {
        val core = FakeCoreNode()
        val platform = FakePlatform()
        val ctrl = DropdropBridgeController(core, platform)

        val startResp = JSONObject(ctrl.handleRequest("""{"id":"1","method":"startHost"}""") {})
        assertTrue(startResp.getBoolean("ok"))
        assertEquals("192.168.1.22:55110", platform.startedAddr)

        val stopResp = JSONObject(ctrl.handleRequest("""{"id":"2","method":"stop"}""") {})
        assertTrue(stopResp.getBoolean("ok"))
        assertEquals(1, platform.stopCount)
    }

    @Test
    fun pickFilesReturnsUnifiedContractPayload() {
        val core = FakeCoreNode()
        val platform = FakePlatform().apply {
            picked = listOf(PickedFileItem("/cache/a.bin", "a.bin", 4096L))
        }
        val ctrl = DropdropBridgeController(core, platform)

        val resp = JSONObject(ctrl.handleRequest("""{"id":"3","method":"pickFiles"}""") {})
        assertTrue(resp.getBoolean("ok"))
        val files = resp.getJSONObject("data").getJSONArray("files")
        assertEquals(1, files.length())
        assertEquals("a.bin", files.getJSONObject(0).getString("name"))
        assertEquals(4096L, files.getJSONObject(0).getLong("size"))
    }

    @Test
    fun receiveByCodeAutomaticallyInjectsDefaultAndroidDestDir() {
        val core = FakeCoreNode()
        val platform = FakePlatform()
        val ctrl = DropdropBridgeController(core, platform)

        val resp = JSONObject(
            ctrl.handleRequest("""{"id":"4","method":"receiveByCode","params":{"code":"123456"}}""") {}
        )
        assertTrue(resp.getBoolean("ok"))
        assertEquals(
            "/storage/emulated/0/Download/Dropdrop",
            resp.getJSONObject("data").getString("destDirEcho")
        )
    }

    @Test
    fun malformedJsonReturnsStandardBadRequestError() {
        val ctrl = DropdropBridgeController(FakeCoreNode(), FakePlatform())
        val resp = JSONObject(ctrl.handleRequest("{invalid-json") {})
        assertFalse(resp.getBoolean("ok"))
        assertEquals("BAD_REQUEST", resp.getJSONObject("error").getString("code"))
    }

    @Test
    fun clipboardReadAndWriteBridgeMatchContract() {
        val platform = FakePlatform()
        val ctrl = DropdropBridgeController(FakeCoreNode(), platform)

        val readResp = JSONObject(ctrl.handleRequest("""{"id":"5","method":"readClipboard"}""") {})
        assertTrue(readResp.getBoolean("ok"))
        assertEquals("android-clip-v2", readResp.getJSONObject("data").getString("text"))

        val writeResp = JSONObject(
            ctrl.handleRequest("""{"id":"6","method":"writeClipboard","params":{"text":"from-ios"}}""") {}
        )
        assertTrue(writeResp.getBoolean("ok"))
        assertEquals("from-ios", platform.clipboardText)
    }
}
