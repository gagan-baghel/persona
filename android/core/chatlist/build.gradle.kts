plugins {
    id("persona.android.library")
    id("persona.compose")
}

android {
    namespace = "persona.core.chatlist"
    testOptions { unitTests.isIncludeAndroidResources = true }
}

dependencies {
    api(libs.compose.material3)
    implementation(libs.androidx.lifecycle.compose)
    implementation(libs.coroutines.android)
    testImplementation(libs.junit)
    testImplementation(platform(libs.compose.bom))
    testImplementation("androidx.compose.ui:ui-test-junit4")
    testImplementation("androidx.compose.ui:ui-test-manifest")
    testImplementation("androidx.test.ext:junit:1.3.0")
    testImplementation("org.robolectric:robolectric:4.17")
}
