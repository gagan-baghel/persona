package persona.buildlogic

import java.io.File
import java.nio.file.Files
import org.gradle.api.GradleException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

// Every host's answers are checked on any host: the Windows ones take `windows = true` (#32355).
class NativeHostTest {
    @Test fun eachHostGetsItsNdkPrebuiltDirectory() {
        assertEquals("darwin-x86_64", NativeHost.ndkTag("Mac OS X"))
        assertEquals("linux-x86_64", NativeHost.ndkTag("Linux"))
        assertEquals("windows-x86_64", NativeHost.ndkTag("Windows 11"))
        assertThrows(GradleException::class.java) { NativeHost.ndkTag("FreeBSD") }
    }

    @Test fun ndkToolsKeepTheirNamesOffWindows() {
        val tools = arrayOf("bin/aarch64-linux-android30-clang", "bin/llvm-ar", "bin/clang", "bin/clang++")
        assertEquals(tools.toList(), NativeHost.ndkToolFiles(*tools, windows = false))
        assertEquals("llvm-readelf", NativeHost.executable("llvm-readelf", windows = false))
    }

    @Test fun windowsNdkToolsAreExecutablesAndTheTargetWrappersCmdScripts() {
        assertEquals(
            listOf("bin/aarch64-linux-android30-clang.cmd", "bin/x86_64-linux-android30-clang++.cmd", "bin/llvm-ar.exe",
                "bin/clang.exe", "bin/clang++.exe", "bin/ld.lld.exe"),
            NativeHost.ndkToolFiles("bin/aarch64-linux-android30-clang", "bin/x86_64-linux-android30-clang++",
                "bin/llvm-ar", "bin/clang", "bin/clang++", "bin/ld.lld", windows = true),
        )
        assertEquals("llvm-readelf.exe", NativeHost.executable("llvm-readelf", windows = true))
    }

    @Test fun macOsAndLinuxRunPlainBash() {
        assertEquals("bash", NativeHost.bash({ error("no environment is read off Windows") }, windows = false))
    }

    @Test fun windowsFindsGitBashBesideGitOnPath() {
        withDirectory { root ->
            val git = File(root, "Git").apply { file("cmd/git.exe"); file("bin/bash.exe") }
            val path = listOf(File(root, "elsewhere").path, File(git, "cmd").path).joinToString(File.pathSeparator)
            assertEquals(File(git, "bin/bash.exe").absolutePath, NativeHost.bash(mapOf("PATH" to path)::get, windows = true))
            // A git.exe in mingw64\bin\ belongs to the same install.
            val nested = mapOf("PATH" to git.file("mingw64/bin/git.exe").parent)
            assertEquals(File(git, "bin/bash.exe").absolutePath, NativeHost.bash(nested::get, windows = true))
        }
    }

    @Test fun windowsFallsBackToTheDefaultInstallAndHonoursPersonaBash() {
        withDirectory { root ->
            val programFiles = File(root, "Program Files").apply { file("Git/bin/bash.exe") }
            val environment = mapOf("PATH" to "", "ProgramFiles" to programFiles.path)
            assertEquals(File(programFiles, "Git/bin/bash.exe").absolutePath, NativeHost.bash(environment::get, windows = true))
            val chosen = root.file("tools/bash.exe")
            assertEquals(chosen.path, NativeHost.bash((environment + ("PERSONA_BASH" to chosen.path))::get, windows = true))
            assertThrows(GradleException::class.java) {
                NativeHost.bash((environment + ("PERSONA_BASH" to File(root, "missing.exe").path))::get, windows = true)
            }
        }
    }

    @Test fun windowsWithoutGitBashSaysWhatToInstall() {
        withDirectory { root ->
            val error = assertThrows(GradleException::class.java) {
                NativeHost.bash(mapOf("PATH" to root.path, "ProgramFiles" to root.path)::get, windows = true)
            }
            assertTrue(error.message!!.contains("install Git for Windows"))
        }
    }

    private fun File.file(relative: String): File = File(this, relative).apply {
        parentFile.mkdirs()
        createNewFile()
    }

    private fun withDirectory(block: (File) -> Unit) {
        val root = Files.createTempDirectory("native-host").toFile()
        try {
            block(root)
        } finally {
            root.deleteRecursively()
        }
    }
}
