pluginManagement {
    repositories {
        google()
        // Google's copy of Maven Central, which itself turns the machines of
        // GitHub away when there are many of them.
        maven("https://maven-central.storage-download.googleapis.com/maven2/")
        mavenCentral()
        gradlePluginPortal()
    }
}
dependencyResolutionManagement {
    repositories {
        google()
        maven("https://maven-central.storage-download.googleapis.com/maven2/")
        mavenCentral()
    }
}
rootProject.name = "network-mesh"
include(":app")
