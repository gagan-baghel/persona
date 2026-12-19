plugins {
    id("persona.android.library")
}

android {
    namespace = "persona.core.demo"
    defaultConfig {
        aarMetadata {
            minCompileSdk = 35
        }
    }
    sourceSets.getByName("test").resources.srcDir("src/main/assets")
}

dependencies {
    api(project(":core:contracts"))
    implementation(project(":core:hub"))
    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
}
