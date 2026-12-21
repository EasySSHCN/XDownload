// XDownload 手机端 v2（P1 / W-09）独立 Gradle 工程。
// 仅引用本机已缓存的 Gradle 9.9.2 / AGP 9.5.2 / Kotlin 2.2.21 依赖；android-shell/ 保持原样。
pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
    }
}

rootProject.name = "XDownloadMobile"
include(":app")
