// XDownload 手机端 v2 根构建脚本。
// 版本选型与 android-shell/ 一致并复用本机 Gradle 缓存：
//   Gradle 9.9.2 / AGP 9.5.2 / Kotlin 2.2.21（Compose 编译器插件同版本 2.2.21）。
buildscript {
    repositories {
        google()
        mavenCentral()
    }
    dependencies {
        classpath("com.android.tools.build:gradle:9.5.2")
        classpath("org.jetbrains.kotlin:kotlin-gradle-plugin:2.2.21")
        classpath("org.jetbrains.kotlin:compose-compiler-gradle-plugin:2.2.21")
    }
}

tasks.register("clean").configure {
    delete("build")
}
