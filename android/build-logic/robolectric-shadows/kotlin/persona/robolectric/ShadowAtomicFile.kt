package persona.robolectric

import android.util.AtomicFile
import android.util.Log
import java.io.File
import java.io.IOException
import java.nio.file.AtomicMoveNotSupportedException
import java.nio.file.Files
import java.nio.file.StandardCopyOption
import org.robolectric.annotation.Implementation
import org.robolectric.annotation.Implements
import org.robolectric.util.reflector.Direct
import org.robolectric.util.reflector.ForType
import org.robolectric.util.reflector.Reflector.reflector
import org.robolectric.util.reflector.Static

/**
 * The framework's `android.util.AtomicFile`, made to replace its file as it does on a device when the tests run on a
 * Windows host (#32501).
 *
 * `finishWrite` moves the finished `<name>.new` over the file with the private `AtomicFile.rename(File, File)`, which
 * calls `File.renameTo` and only logs "Failed to rename" when that returns false (as do `startWrite` and `openRead` when
 * they restore a legacy backup). On a device, Linux and macOS the rename replaces a file already there; on Windows
 * `File.renameTo` refuses to, so under Robolectric every write after the first was logged and dropped, and the file
 * kept its first contents.
 *
 * Where the host renames over an existing file (separator `/`: Linux, macOS, so CI) the shadow calls the framework's
 * own `rename` unchanged. On Windows it does what that method does on a device: a directory at the target is deleted
 * first, then the file is moved over the target, atomically where the file system can, and a failure is only logged.
 * Every Android module's tests are registered for it in `build-logic/robolectric-shadows/resources/persona/robolectric.properties`.
 */
@Implements(AtomicFile::class)
class ShadowAtomicFile {
    companion object {
        private const val TAG = "AtomicFile"

        /** `rename(2)` replaces an existing target on every host whose separator is `/`; Windows' `MoveFile` does not. */
        private val renameReplaces = File.separatorChar == '/'

        @JvmStatic
        @Implementation
        fun rename(source: File, target: File) {
            if (renameReplaces) return reflector(AtomicFileReflector::class.java).rename(source, target)
            if (target.isDirectory && !target.delete()) Log.e(TAG, "Failed to delete file which is a directory $target")
            try {
                try {
                    Files.move(source.toPath(), target.toPath(), StandardCopyOption.REPLACE_EXISTING,
                        StandardCopyOption.ATOMIC_MOVE)
                } catch (_: AtomicMoveNotSupportedException) {
                    Files.move(source.toPath(), target.toPath(), StandardCopyOption.REPLACE_EXISTING)
                }
            } catch (error: IOException) {
                Log.e(TAG, "Failed to rename $source to $target", error)
            }
        }
    }

    @ForType(AtomicFile::class)
    internal interface AtomicFileReflector {
        @Static @Direct fun rename(source: File, target: File)
    }
}
