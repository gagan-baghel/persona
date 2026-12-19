// A standalone Gradle build: android/settings.gradle.kts does not include it, so the Android app's builds and CI are unaffected.
plugins {
    alias(libs.plugins.android.application) apply false
    alias(libs.plugins.compose.compiler) apply false
}
