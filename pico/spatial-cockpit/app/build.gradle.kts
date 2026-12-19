plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.compose.compiler)
}

// Registered app identities come from private config, never from the repository.
val cockpitAppId = providers.gradleProperty("personaSpatialCockpitApplicationId")
    .getOrElse("com.example.persona.spatialcockpit")
// Only the address is built in; the hub token is never part of the APK (see README, "Connecting to a Persona hub").
val cockpitHubUrl = providers.gradleProperty("personaSpatialCockpitHubUrl").getOrElse("")
require(!cockpitHubUrl.contains('"') && !cockpitHubUrl.contains('\\')) { "personaSpatialCockpitHubUrl must be a plain URL" }

val jvmVersion = libs.versions.jvm.get()

android {
    namespace = "persona.spatialcockpit"
    compileSdk = libs.versions.compileSdk.get().toInt()

    defaultConfig {
        applicationId = cockpitAppId
        minSdk = libs.versions.minSdk.get().toInt()
        // Stay on 35 so PICO OS 6 behaviour changes are not opted in (same as android/spacepro).
        targetSdk = libs.versions.targetSdk.get().toInt()
        versionCode = 1
        versionName = "0.1.0"
        buildConfigField("String", "PERSONA_HUB_URL", "\"$cockpitHubUrl\"")
        ndk {
            abiFilters += "arm64-v8a"
        }
        vectorDrawables {
            useSupportLibrary = true
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.toVersion(jvmVersion)
        targetCompatibility = JavaVersion.toVersion(jvmVersion)
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    testOptions {
        // JVM tests read the res/ and manifest files directly (CockpitStringsTest, ManifestThemeTest).
        unitTests.all { it.systemProperty("cockpit.mainDir", file("src/main").absolutePath) }
    }

    packaging {
        jniLibs {
            // Uncompressed aligned .so storage keeps 16 KB ELF page alignment on Android 15/16.
            useLegacyPackaging = false
        }
    }
}

dependencies {
    implementation(platform(libs.pico.spatial.bom))
    implementation(libs.pico.spatial.foundation)
    implementation(libs.pico.spatial.core)
    implementation(libs.pico.spatial.ui.platform)
    implementation(libs.pico.spatial.ui.foundation)
    implementation(libs.pico.spatial.ui.design)
    implementation(libs.pico.spatial.sense)
    implementation(libs.pico.spatial.tracking)

    implementation(libs.androidx.core)
    implementation(libs.coroutines.core)
    implementation(libs.coroutines.android)

    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
}

// Required by PICO Spatial BOM 6.3.4 so upstream Jetpack Compose UI artifacts do not collide with Spatial UI.
configurations.all {
    resolutionStrategy {
        exclude("androidx.compose.ui", "ui")
        exclude("androidx.compose.ui", "ui-graphics")
        exclude("androidx.compose.ui", "ui-text")
        exclude("androidx.compose.foundation", "foundation")
    }
}
