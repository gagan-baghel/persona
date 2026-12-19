package persona.robolectric

import java.io.File
import org.robolectric.annotation.Implementation
import org.robolectric.annotation.Implements
import org.robolectric.annotation.RealObject
import org.robolectric.util.reflector.Direct
import org.robolectric.util.reflector.ForType
import org.robolectric.util.reflector.Reflector.reflector

/**
 * androidx `FileProvider`'s root check, made to compare paths the way it does on a device when the tests run on a host
 * whose separator is not `/` (Windows, #32440).
 *
 * `FileProvider.SimplePathStrategy.belongsToRoot` counts a file as inside a configured root when its path starts with
 * the root followed by `/`. On a device every path uses `/`, but under Robolectric the provider sees the host's
 * `java.io.File` paths, which use `\` on Windows: no file is ever inside its root, so `getUriForFile` fails ("Failed to
 * find configured root") and so does every read or delete through the provider ("Resolved path jumped beyond configured
 * root").
 *
 * The shadow still runs androidx's own check. Where the host separator is `/` (Linux and macOS, so CI) it hands the
 * paths over unchanged; elsewhere it first writes the host separator as `/` in both, which on Windows does not change
 * which file a path names. Every Android module's tests are registered for it in
 * `build-logic/robolectric-shadows/resources/persona/robolectric.properties`: the tests of several modules share files
 * through a `FileProvider` (#33144).
 */
@Implements(className = "androidx.core.content.FileProvider\$SimplePathStrategy", isInAndroidSdk = false)
class ShadowFileProviderPathStrategy {
    @RealObject private lateinit var real: Any

    @Implementation
    fun belongsToRoot(filePath: String, rootPath: String): Boolean =
        reflector(PathStrategyReflector::class.java, real).belongsToRoot(filePath.slashed(), rootPath.slashed())

    @ForType(className = "androidx.core.content.FileProvider\$SimplePathStrategy")
    internal interface PathStrategyReflector {
        @Direct fun belongsToRoot(filePath: String, rootPath: String): Boolean
    }

    private fun String.slashed() = if (File.separatorChar == '/') this else replace(File.separatorChar, '/')
}
