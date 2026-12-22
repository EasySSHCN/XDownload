import groovy.json.JsonSlurper
import org.jetbrains.kotlin.gradle.dsl.JvmTarget

// W-09 第一增量：单 :app 模块（包内按 core/design、core/contract、data、feature/* 分层）。
// P2 收口 inc1：版本号单一来源 = mobile/version.json（构建期读取并校验；改动后 versionName/versionCode 同步）。
// LEAD 2026-12-20 裁定：当前为内部阶段候选（candidate 0.2.2 / stage internal-alpha），
// versionName=2.0.0-dev 为内部开发标识；正式 2.0.0 由 W-17 定版（formalVersion 仅作锁定参照，不写公共 latest/OTA）。
val mobileVersionFile = rootProject.file("../version.json")
require(mobileVersionFile.isFile) { "missing single version source: ${mobileVersionFile.absolutePath}" }
@Suppress("UNCHECKED_CAST")
val mobileVersion = JsonSlurper().parse(mobileVersionFile) as Map<String, Any?>

fun versionText(key: String): String =
    mobileVersion[key]?.toString()?.trim()?.takeIf { it.isNotEmpty() }
        ?: error("mobile/version.json missing required field: $key")

val appVersionName = versionText("versionName")
val appVersionCode = (mobileVersion["versionCode"] as? Number)?.toInt()
    ?: error("mobile/version.json versionCode must be a number")
val appBaseVersion = versionText("app")
val versionStage = versionText("stage")
val versionCandidate = versionText("candidate")
val versionFormal = versionText("formalVersion")
require(appVersionCode > 0) { "mobile/version.json versionCode must be > 0 (got $appVersionCode)" }
require(appVersionName == appBaseVersion || appVersionName.startsWith("$appBaseVersion-")) {
    "mobile/version.json versionName=$appVersionName must equal app=$appBaseVersion or start with \"$appBaseVersion-\""
}
fun buildConfigString(value: String): String = "\"" + value.replace("\\", "\\\\").replace("\"", "\\\"") + "\""

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

android {
    namespace = "cn.xdownload.mobile"
    compileSdk = 35

    defaultConfig {
        applicationId = "cn.xdownload.mobile"
        minSdk = 29
        targetSdk = 35
        versionCode = appVersionCode
        versionName = appVersionName
        buildConfigField("String", "BUILD_VERSION_APP", buildConfigString(appBaseVersion))
        buildConfigField("String", "BUILD_VERSION_STAGE", buildConfigString(versionStage))
        buildConfigField("String", "BUILD_VERSION_CANDIDATE", buildConfigString(versionCandidate))
        buildConfigField("String", "BUILD_VERSION_FORMAL", buildConfigString(versionFormal))
        ndk {
            // Only arm64-v8a carries libxdengine.so / libxdhost.so in this increment.
            abiFilters += listOf("arm64-v8a")
        }
    }

    buildTypes {
        getByName("debug") {
            // 避免 P1 调试包覆盖机上正式 XDownload 1.4.x（applicationId 临时变为 cn.xdownload.mobile.dev）。
            applicationIdSuffix = ".dev"
            isMinifyEnabled = false
        }
        getByName("release") {
            // 无后缀，与正式包一致；P1 不做混淆/裁剪。
            isMinifyEnabled = false
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
        buildConfig = true
        aidl = true
    }

    packaging {
        jniLibs {
            useLegacyPackaging = true
            // Keep the exact Go / NDK clang bytes; no AGP NDK strip.
            keepDebugSymbols += listOf("**/libxdengine.so", "**/libxdhost.so")
        }
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }

    testOptions {
        // JVM 单测走框架无关 seam（HostGateway）；android.util.Log 等仅静态调用，
        // 允许返回默认值而不是抛 "not mocked"（P2 H-04 D1/D2 宿主侧 mock 测试）。
        unitTests.isReturnDefaultValues = true
    }
}

kotlin {
    compilerOptions {
        jvmTarget = JvmTarget.JVM_17
    }
}

dependencies {
    // Compose BOM（本机 Gradle 缓存已含 2024.10.01：ui/foundation 1.7.5、material3 1.3.1）
    implementation(platform("androidx.compose:compose-bom:2024.10.01"))
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-graphics")
    implementation("androidx.compose.ui:ui-tooling-preview")
    implementation("androidx.compose.foundation:foundation")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-extended:1.7.8")

    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.activity:activity-compose:1.9.3")
    implementation("androidx.navigation:navigation-compose:2.8.3")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.8.7")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.8.7")
    implementation("androidx.lifecycle:lifecycle-viewmodel-ktx:2.8.7")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.8.7")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.9.0")

    debugImplementation("androidx.compose.ui:ui-tooling")

    testImplementation("junit:junit:4.13.2")
    // W-13 v2 信封路由单测需要真实 org.json 运行时（Android stub 在 JVM 单测不可执行）；
    // 既有测试不触碰 org.json，行为不受影响。
    testImplementation("org.json:json:20240303")
}
