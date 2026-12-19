package persona.buildlogic

import java.io.ByteArrayOutputStream
import java.io.File
import java.nio.file.Files
import javax.inject.Inject
import org.gradle.api.GradleException
import org.gradle.api.file.RegularFileProperty
import org.gradle.api.provider.ValueSource
import org.gradle.api.provider.ValueSourceParameters
import org.gradle.process.ExecOperations

/**
 * What the native Android builds (the Rust core and Terminal VT) need to know about the computer they run on (#32355).
 * macOS and Linux run the build scripts with plain `bash` and the NDK's tools by their plain names, as before. Windows
 * runs the same scripts in Git Bash with the NDK's windows-x86_64 tools: `docs/android/android.md`, "Windows host".
 */
object NativeHost {
    val isWindows: Boolean = System.getProperty("os.name").startsWith("Windows")

    /** The NDK's `toolchains/llvm/prebuilt/<tag>` directory for this host. NDK 29 ships darwin-x86_64 for every Mac. */
    fun ndkTag(osName: String = System.getProperty("os.name")): String = when {
        osName.startsWith("Mac") -> "darwin-x86_64"
        osName.startsWith("Linux") -> "linux-x86_64"
        osName.startsWith("Windows") -> "windows-x86_64"
        else -> throw GradleException("Unsupported Android NDK host '$osName' (expected macOS, Linux or Windows)")
    }

    /** A program's file name on this host: `llvm-readelf.exe` on Windows. */
    fun executable(name: String, windows: Boolean = isWindows): String = if (windows) "$name.exe" else name

    /**
     * NDK tool paths (`bin/llvm-ar`, `bin/aarch64-linux-android30-clang`) as this host's NDK names them: on Windows the
     * programs end in `.exe` and the per-target clang wrappers are `.cmd` scripts.
     */
    fun ndkToolFiles(vararg paths: String, windows: Boolean = isWindows): List<String> = paths.map { path ->
        when {
            !windows -> path
            Regex("-android\\d+-clang(\\+\\+)?$").containsMatchIn(path) -> "$path.cmd"
            else -> "$path.exe"
        }
    }

    /**
     * The bash that runs the native build scripts. On Windows a bare `bash` starts WSL's launcher, because Windows looks
     * in its system directory before PATH, so it is Git for Windows' `bin\bash.exe` (it sets up the MSYS tools the
     * scripts use): `PERSONA_BASH` when set, else the one installed with the `git.exe` on PATH, else the default
     * install directory. Read when a task runs, never as a task input: the path differs between computers.
     */
    fun bash(environment: (String) -> String? = System::getenv, windows: Boolean = isWindows): String {
        if (!windows) return "bash"
        environment("PERSONA_BASH")?.takeIf(String::isNotBlank)?.let { configured ->
            if (!File(configured).isFile) throw GradleException("PERSONA_BASH is '$configured', which is not a file")
            return configured
        }
        val beside = environment("PATH").orEmpty().split(File.pathSeparatorChar).filter(String::isNotBlank)
            .map { File(it, "git.exe") }.firstOrNull(File::isFile)
            // Git for Windows keeps git.exe in cmd\, bin\ or mingw64\bin\ and bash.exe in bin\ of the same install.
            ?.let { git -> generateSequence(git.parentFile) { it.parentFile }.take(3).map { File(it, "bin/bash.exe") } }
            .orEmpty()
        val installed = listOfNotNull(environment("ProgramW6432"), environment("ProgramFiles"))
            .map { File(it, "Git/bin/bash.exe") }
        return (beside + installed).firstOrNull(File::isFile)?.absolutePath ?: throw GradleException(
            "The Android native builds need Git Bash on Windows: install Git for Windows, or set PERSONA_BASH to its " +
                "bin\\bash.exe (docs/android/android.md, \"Windows host\")",
        )
    }
}

/**
 * The Rust toolchain that compiles code for this computer (cargo build scripts, proc macros, the host JNI library) when
 * it is not the pinned channel itself; absent means the channel. Only Windows has one: when the channel's default MSVC
 * host cannot link a program, because Visual Studio's C++ build tools are missing, it is the self-contained GNU host
 * of the same version (`1.98.0-x86_64-pc-windows-gnu`), which brings its own linker. Android code is linked by the NDK
 * either way. Fails, naming what to install, when neither can be used.
 */
abstract class RustHostToolchain : ValueSource<String, RustHostToolchain.Parameters> {
    interface Parameters : ValueSourceParameters {
        /** The workspace's rust-toolchain.toml; its `channel` is the pinned version. */
        val toolchainFile: RegularFileProperty
    }

    @get:Inject abstract val execOperations: ExecOperations

    override fun obtain(): String? {
        if (!NativeHost.isWindows) return null
        val toml = parameters.toolchainFile.get().asFile
        val channel = Regex("""(?m)^channel\s*=\s*"([^"]+)"""").find(toml.readText())?.groupValues?.get(1)
            ?: throw GradleException("$toml names no channel")
        val host = run("rustc", "+$channel", "-vV")?.let { Regex("""(?m)^host:\s*(\S+)""").find(it)?.groupValues?.get(1) }
            ?: throw GradleException("Rust $channel is not installed: rustup toolchain install $channel --profile minimal")
        if (!host.endsWith("-pc-windows-msvc") || links(channel)) return null
        val gnu = "$channel-" + host.removeSuffix("-msvc") + "-gnu"
        if (run("rustc", "+$gnu", "-vV") == null) {
            throw GradleException(
                "Rust $channel ($host) cannot link without Visual Studio's C++ build tools. Install them, or the " +
                    "self-contained GNU host: rustup toolchain install $gnu --profile minimal",
            )
        }
        return gnu
    }

    /** Whether the channel's host toolchain links an empty program, as cargo must for every build script. */
    private fun links(channel: String): Boolean {
        val directory = Files.createTempDirectory("persona-rust-link").toFile()
        try {
            val source = File(directory, "probe.rs").apply { writeText("fn main() {}\n") }
            return run("rustc", "+$channel", "-o", File(directory, "probe.exe").absolutePath, source.absolutePath) != null
        } finally {
            directory.deleteRecursively()
        }
    }

    /** The command's standard output, or null when it cannot be started or fails. */
    private fun run(vararg command: String): String? {
        val output = ByteArrayOutputStream()
        val result = try {
            execOperations.exec {
                commandLine(*command)
                standardOutput = output
                errorOutput = ByteArrayOutputStream()
                isIgnoreExitValue = true
            }
        } catch (notStarted: Exception) {
            return null
        }
        return if (result.exitValue == 0) output.toString(Charsets.UTF_8) else null
    }
}
