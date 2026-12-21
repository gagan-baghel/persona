// Weekly review as a module (#19128, docs/assistant/weekly-review.md): registered through :core:moduleapi
// in the app's Modules.kt, and no core module depends on it.
plugins {
    id("persona.android.library")
    id("persona.compose")
    id("org.jetbrains.kotlin.plugin.serialization")
}

android {
    namespace = "persona.module.weeklyreview"
    // Localized strings and Compose screens are tested and captured under Robolectric.
    testOptions {
        unitTests {
            isIncludeAndroidResources = true
            all { test ->
                System.getProperty("persona.shots")?.let { test.systemProperty("persona.shots", it) }
            }
        }
    }
}

dependencies {
    implementation(project(":core:moduleapi"))
    implementation(project(":core:contracts"))
    implementation(project(":core:designsystem"))
    implementation(project(":core:navigation"))
    implementation(project(":core:hub"))
    implementation(libs.compose.ui)
    implementation(libs.compose.material3)
    implementation(libs.androidx.core)
    implementation(libs.androidx.activity)
    implementation(libs.androidx.lifecycle.compose)
    implementation(libs.androidx.navigation3.runtime)
    implementation(libs.coroutines.android)
    implementation(libs.serialization.json)
    implementation(libs.okhttp)
    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
    testImplementation("com.squareup.okhttp3:mockwebserver:${libs.versions.okhttp.get()}")
    testImplementation(platform(libs.compose.bom))
    testImplementation("androidx.compose.ui:ui-test-junit4")
    testImplementation("androidx.compose.ui:ui-test-manifest")
    testImplementation("org.robolectric:robolectric:4.17")
    testImplementation("androidx.test.ext:junit:1.3.0")
}
