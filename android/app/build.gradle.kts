plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "io.github.blackkostia.networkmesh"
    compileSdk = 36

    defaultConfig {
        applicationId = "io.github.blackkostia.networkmesh"
        minSdk = 26
        targetSdk = 36
        // The same as for computers. The check of updates needs a newer one.
        val version = providers.gradleProperty("appVersion").orNull
            ?: Regex("\"productVersion\": \"([0-9.]+)\"").find(rootDir.parentFile.resolve("wails.json").readText())!!.groupValues[1]
        val (major, minor, patch) = version.split('.').map { it.toInt() }
        versionCode = major * 1_000_000 + minor * 1000 + patch
        versionName = version
    }
    buildTypes {
        // A release comes out unsigned, release.sh signs it.
        debug { applicationIdSuffix = ".test" }
    }
    buildFeatures { buildConfig = true }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    splits {
        abi {
            isEnable = true
            reset()
            include("arm64-v8a", "armeabi-v7a", "x86_64")
            isUniversalApk = false
        }
    }
}

kotlin { compilerOptions { jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17) } }

dependencies {
    implementation("com.journeyapps:zxing-android-embedded:4.3.0")
    implementation("androidx.activity:activity-ktx:1.10.1")
}
