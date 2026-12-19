package persona.buildlogic

import com.android.build.api.dsl.AndroidSourceSet
import org.gradle.api.Project
import org.gradle.api.artifacts.VersionCatalogsExtension
import org.gradle.kotlin.dsl.getByType

/**
 * Gives a module's unit tests the Robolectric shadows every Android module shares (`build-logic/robolectric-shadows`):
 * the shadows' sources, and `persona/robolectric.properties`, which registers them for every test in a `persona.*`
 * package (Robolectric adds up the shadows of every package level, so a module's own registrations still apply).
 *
 * They keep the framework's own code behaving as on a device when the tests run on a host that differs from it, such as
 * `AtomicFile` on Windows (#32501). The Robolectric APIs they compile against are compile-only: a module whose tests run
 * Robolectric has them at runtime already, and in a module whose tests do not, nothing ever loads a shadow.
 */
fun Project.addRobolectricShadows(test: AndroidSourceSet) {
    val shadows = rootProject.file("build-logic/robolectric-shadows")
    test.kotlin.srcDir(shadows.resolve("kotlin"))
    test.resources.srcDir(shadows.resolve("resources"))
    val version = extensions.getByType<VersionCatalogsExtension>().named("libs").findVersion("robolectric").get().requiredVersion
    dependencies.add("testCompileOnly", "org.robolectric:annotations:$version")
    dependencies.add("testCompileOnly", "org.robolectric:utils-reflector:$version")
}
