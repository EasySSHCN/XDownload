// XDownload Android 壳（Kotlin WebView）—— 根构建脚本。
// 版本选型与 B:\tmp\tauri-android-smoke（本机已验证可构建）一致：
// Gradle 9.9.2 + AGP 9.5.2 + Kotlin 2.2.10，均已在 ~/.gradle 缓存，零下载。
buildscript {
    repositories {
        google()
        mavenCentral()
    }
    dependencies {
        classpath("com.android.tools.build:gradle:9.5.2")
        classpath("org.jetbrains.kotlin:kotlin-gradle-plugin:2.2.10")
    }
}

tasks.register("clean").configure {
    delete("build")
}
