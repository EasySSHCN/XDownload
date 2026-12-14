import org.jetbrains.kotlin.gradle.dsl.JvmTarget

// Go 引擎产物（app/src/main/jniLibs/arm64-v8a/），由 go build GOOS=android GOARCH=arm64 生成
val ENGINE_LIB_NAME = "libxdengine.so"

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "cn.xdownload.mobile"
    // compileSdk 35：androidx.activity 1.10.1 的 AAR 元数据要求 ≥35（compileSdk 仅决定可见 API，
    // 与 targetSdk=34 / minSdk=26 的运行时行为无关）
    compileSdk = 35

    defaultConfig {
        applicationId = "cn.xdownload.mobile"
        minSdk = 26
        targetSdk = 34
        // MOBUI-20261210（手机版 UI · M3 壳端配套）：versionCode 沿用 MAJOR*1000000+MINOR*10000+PATCH*100 编码
        // （1.3.2 = 1030200 → 1.4.9 = 1040900，版本线与桌面产品统一），保证覆盖安装单调递增
        versionCode = 1041900
        versionName = "1.4.19"
        // 引擎仅构建 android/arm64（Go 产物 libxdengine.so）
        ndk {
            abiFilters += listOf("arm64-v8a")
        }
    }

    buildTypes {
        getByName("debug") {
            isMinifyEnabled = false
            isJniDebuggable = false
        }
        getByName("release") {
            // 第一阶段：不 shrink（WebView/JS 桥接与引擎页面无需 R8 风险）
            isMinifyEnabled = false
            isShrinkResources = false
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
        }
    }

    packaging {
        jniLibs {
            // 引擎 .so 需要 exec：必须解压到 applicationInfo.nativeLibraryDir。
            // AGP 默认 useLegacyPackaging=false（.so 留在 APK 内直接 mmap，不可 exec）。
            useLegacyPackaging = true
            // Go 引擎已以 -s -w 构建；禁止 AGP 再用 NDK strip 触碰它（保证 APK 内二进制与 Go 产物逐字节一致）
            keepDebugSymbols += "**/$ENGINE_LIB_NAME"
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        buildConfig = true
    }
}

kotlin {
    compilerOptions {
        jvmTarget = JvmTarget.JVM_17
    }
}

dependencies {
    implementation("androidx.appcompat:appcompat:1.7.1")
    implementation("androidx.activity:activity-ktx:1.10.1")
    implementation("androidx.webkit:webkit:1.14.0")
    // P2-20261211：壳侧纯函数（SafPathMapper）JVM 单测。junit 4.13.2 已在本机 gradle 缓存内，
    // 离线可解析；仅 testImplementation，不进 APK。
    testImplementation("junit:junit:4.13.2")
}
