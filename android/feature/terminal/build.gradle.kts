import persona.buildlogic.NativeLibraryPath

plugins {
    id("persona.android.library")
    id("persona.compose")
    id("persona.hilt")
}

// Diagnostics can be enabled for a local debug build with -Ppersona.terminalVtShadow=true.
val terminalVtShadow = providers.gradleProperty("persona.terminalVtShadow").map(String::toBoolean).getOrElse(false)

android {
    namespace = "persona.feature.terminal"
    buildFeatures { buildConfig = true }
    defaultConfig { buildConfigField("boolean", "TERMINAL_VT_SHADOW", "false") }
    buildTypes.named("debug") { buildConfigField("boolean", "TERMINAL_VT_SHADOW", terminalVtShadow.toString()) }
    // Its pages in pictures in each language (Robolectric's native graphics, docs/protocol/i18n.md).
    testOptions { unitTests { isIncludeAndroidResources = true } }
}

val hostTerminalVt by configurations.creating {
    isCanBeConsumed = false
    isTransitive = false
}

dependencies {
    implementation(project(":core:contracts"))
    implementation(project(":core:domain"))
    implementation(project(":core:terminal"))
    implementation(project(":core:terminal-vt-android"))
    implementation(project(":core:designsystem"))
    implementation(project(":core:navigation"))
    implementation(project(":core:moduleapi"))
    implementation(libs.compose.ui)
    implementation(libs.compose.material3)
    implementation(libs.androidx.lifecycle.compose)
    implementation(libs.androidx.activity)
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:${libs.versions.lifecycle.get()}")
    implementation(libs.androidx.navigation3.runtime)
    implementation(libs.coroutines.android)
    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
    testImplementation(platform(libs.compose.bom))
    testImplementation("androidx.compose.ui:ui-test-junit4")
    testImplementation("androidx.compose.ui:ui-test-manifest")
    testImplementation("org.robolectric:robolectric:4.17")
    testImplementation("androidx.test.ext:junit:1.3.0")
    hostTerminalVt(project(path = ":core:terminal-vt", configuration = "hostTerminalVtElements"))
}

tasks.withType<Test>().configureEach {
    jvmArgumentProviders.add(NativeLibraryPath(hostTerminalVt))
}
