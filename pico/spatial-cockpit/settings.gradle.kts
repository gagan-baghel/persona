pluginManagement {
    repositories {
        google {
            content {
                includeGroupByRegex("com\\.android.*")
                includeGroupByRegex("androidx\\..*")
                includeGroup("com.google.testing.platform")
            }
        }
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google {
            content {
                includeGroupByRegex("com\\.android.*")
                includeGroupByRegex("androidx\\..*")
                includeGroup("com.google.testing.platform")
            }
        }
        mavenCentral()
        // PICO Spatial SDK artifacts only.
        maven {
            url = uri("https://artifact.bytedance.com/repository/Volcengine")
            content {
                includeGroupByRegex("com\\.pico\\..*")
            }
        }
    }
}

rootProject.name = "PersonaSpatialCockpit"
include(":app")
