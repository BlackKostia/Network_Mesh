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

// What the page "What's new" shows. It is a script, because the pages may load
// nothing else.
abstract class Changes : DefaultTask() {
    @get:InputFile @get:PathSensitive(PathSensitivity.NONE) abstract val uk: RegularFileProperty
    @get:InputFile @get:PathSensitive(PathSensitivity.NONE) abstract val en: RegularFileProperty
    @get:OutputDirectory abstract val out: DirectoryProperty

    @TaskAction
    fun write() {
        val texts = listOf(uk, en).map { it.get().asFile.readText() }
        out.get().file("ui/changes.js").asFile.apply { parentFile.mkdirs() }
            .writeText("'use strict';\nconst CHANGES = " + groovy.json.JsonOutput.toJson(texts) + ";\n")
    }
}
val changes = tasks.register<Changes>("changes") {
    uk.set(rootDir.parentFile.resolve("CHANGELOG.md"))
    en.set(rootDir.parentFile.resolve("CHANGELOG.en.md"))
}
androidComponents { onVariants { it.sources.assets?.addGeneratedSourceDirectory(changes, Changes::out) } }

kotlin { compilerOptions { jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17) } }

dependencies {
    implementation("com.journeyapps:zxing-android-embedded:4.3.0")
    implementation("androidx.activity:activity-ktx:1.10.1")
}
