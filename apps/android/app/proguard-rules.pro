-keep class mobile.** { *; }
-keep class go.** { *; }
-keepclassmembers class com.dropdrop.app.MainActivity$JsBridge {
    @android.webkit.JavascriptInterface <methods>;
}
