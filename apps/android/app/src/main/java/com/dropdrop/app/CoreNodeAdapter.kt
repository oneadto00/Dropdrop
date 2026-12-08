package com.dropdrop.app

import java.lang.reflect.Proxy

/**
 * Thin Kotlin adapter over gomobile's generated `mobile.Node` (`dropdropcore.aar`),
 * allowing JVM unit tests to run cleanly while invoking the real Go binary at runtime.
 */
interface CoreNodeAdapter {
    fun dispatchJson(reqJson: String, onEvent: (String) -> Unit): String
    fun stop()
}

class GoMobileCoreNodeAdapter(spoolDir: String) : CoreNodeAdapter {
    private val mobileClass = Class.forName("mobile.Mobile")
    private val eventListenerInterface = Class.forName("mobile.EventListener")
    private val nodeInstance: Any =
        mobileClass.getMethod("newNode", String::class.java, String::class.java)
            .invoke(null, "android", spoolDir)
            ?: error("Failed to create gomobile Node")

    private val dispatchMethod =
        nodeInstance.javaClass.getMethod("dispatchJSON", String::class.java, eventListenerInterface)
    private val stopMethod = nodeInstance.javaClass.getMethod("stop")

    override fun dispatchJson(reqJson: String, onEvent: (String) -> Unit): String {
        val proxy = Proxy.newProxyInstance(
            eventListenerInterface.classLoader,
            arrayOf(eventListenerInterface)
        ) { _, method, args ->
            if (method.name == "onEvent" && args != null && args.isNotEmpty()) {
                val payload = args[0] as? String
                if (payload != null) onEvent(payload)
            }
            null
        }
        return dispatchMethod.invoke(nodeInstance, reqJson, proxy) as String
    }

    override fun stop() {
        runCatching { stopMethod.invoke(nodeInstance) }
    }
}
