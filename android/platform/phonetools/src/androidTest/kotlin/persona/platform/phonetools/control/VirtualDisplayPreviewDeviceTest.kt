package persona.platform.phonetools.control

import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.os.ParcelFileDescriptor
import android.os.Process
import android.view.View
import android.widget.TextView
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeoutOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test
import org.junit.runner.RunWith
import persona.platform.phonetools.control.shell.PhoneControlShellService
import persona.platform.phonetools.control.shell.PrivilegedShellBackend
import persona.platform.phonetools.control.shell.PrivilegedShellRegistry
import persona.platform.phonetools.control.shell.ShellHandoff
import java.io.FileInputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/**
 * On-device verification for PR-3 background VirtualDisplay mini-screen preview overlay and
 * foreground handoff. Skipped unless explicitly invoked with `-e vscreen_device_verify true`
 * on a dedicated test device.
 */
@RunWith(AndroidJUnit4::class)
class VirtualDisplayPreviewDeviceTest {

    @Test
    fun verifyLiveVirtualDisplayPreviewCollapseTakeoverAndStopCleanup() {
        val args = InstrumentationRegistry.getArguments()
        assumeTrue(
            "Pass -e vscreen_device_verify true to run physical-device VirtualDisplay verification",
            args.getString("vscreen_device_verify") == "true",
        )
        val outDir = args.getString("out_dir") ?: "/data/local/tmp/vscreen_p3"
        val targetPkg = args.getString("target_pkg") ?: "com.android.settings"

        val instrumentation = InstrumentationRegistry.getInstrumentation()
        val uiAutomation = instrumentation.uiAutomation
        val context = ApplicationProvider.getApplicationContext<Context>()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

        fun sh(cmd: String): String {
            val fds = uiAutomation.executeShellCommandRw("sh")
            val stdoutFd = fds[0]
            val stdinFd = fds[1]
            ParcelFileDescriptor.AutoCloseOutputStream(stdinFd).use { out ->
                out.write("$cmd\nexit\n".toByteArray(Charsets.UTF_8))
                out.flush()
            }
            return FileInputStream(stdoutFd.fileDescriptor).bufferedReader().use { it.readText() }.also {
                stdoutFd.close()
            }
        }

        fun capture(shotName: String, dumpName: String? = null) {
            Thread.sleep(650L)
            val _ = sh("mkdir -p $outDir && screencap -p $outDir/$shotName")
            if (dumpName != null) {
                val _ = sh(
                    """
                    {
                      echo "=== DUMPSYS DISPLAY (persona-bg-vd) ==="
                      dumpsys display | grep -E "persona-bg-vd|mDisplayId|DisplayDeviceInfo" | head -n 40
                      echo "=== DUMPSYS WINDOW (PersonaVirtualDisplayPreviewOverlay) ==="
                      dumpsys window windows | grep -E "Window #|PersonaVirtualDisplayPreviewOverlay|PersonaTaskStatusOverlay|mCurrentFocus" | head -n 40
                      echo "=== PREVIEW WINDOW DETAILS ==="
                      dumpsys window windows | grep -A 35 "PersonaVirtualDisplayPreviewOverlay}:" | head -n 40
                    } > $outDir/$dumpName
                    """.trimIndent(),
                )
            }
        }

        val manager = PrivilegedShellRegistry.get(context)
        var virtualDisplay: PhoneControlVirtualDisplay? = null
        var overlay: VirtualDisplayPreviewOverlay? = null
        try {
            val _ = sh("mkdir -p $outDir && appops set ${context.packageName} SYSTEM_ALERT_WINDOW allow")
            val _ = sh("am force-stop $targetPkg || true")
            val _ = sh("am start -a android.intent.action.MAIN -c android.intent.category.HOME >/dev/null 2>&1 || true")
            Thread.sleep(800L)

            PrivacySafePauseStore.setPaused(context, false)
            PhoneControlGateState.update(master = true, otp = false)
            PhoneControlGateState.updatePrivilegedShell(true)
            manager.setActive(true)

            val apkPath = context.applicationInfo.sourceDir
            val certPin = computeSigningPin(context)
            assertNotNull("signing pin must be readable", certPin)
            val nonce = manager.hub.issueLaunchNonce(PrivilegedShellBackend.BuiltinLoopbackTcpAdb)
            val helperCmd =
                "(printf '%s\\n' '$nonce' | CLASSPATH='$apkPath' setsid app_process /system/bin " +
                    "--nice-name='${ShellHandoff.processName(context.packageName)}' " +
                    "${ShellHandoff.HELPER_CLASS} '${context.packageName}' ${Process.myUid()} '$certPin' " +
                    ">$outDir/helper.log 2>&1 &)"
            val _ = sh(helperCmd)

            val attached = runBlocking {
                withTimeoutOrNull(10_000L) {
                    manager.hub.active.first { it != null }
                }
            }
            assertNotNull("uid-2000 shell helper must attach via PhoneControlHandoffProvider", attached)
            val shell = attached!!.shell
            val idPair = shell.identity()
            assertEquals("helper must run as uid 2000", ShellHandoff.SHELL_UID, idPair[0])
            val caps = PhoneControlShellService.parseCapabilities(shell.capabilities())
            assertTrue("shell must advertise task_handoff", PhoneControlShellService.CAPABILITY_TASK_HANDOFF in caps)

            val vd = PhoneControlVirtualDisplay(
                context = context,
                shellProvider = { shell },
                masterEnabledProvider = { true },
                privilegedShellActiveProvider = { true },
                safePausedProvider = { false },
                accessibilityReadyProvider = { true },
            )
            virtualDisplay = vd

            val vdId = vd.ensureCreated()
            assertNotNull("background VirtualDisplay must be created", vdId)
            val startCode = shell.startApp(vdId!!, targetPkg)
            assertEquals("target app must launch on background VirtualDisplay", PhoneControlShellService.START_OK, startCode)
            vd.setPreviewEnabled(true)

            val tookOver = AtomicBoolean(false)
            val stopped = AtomicBoolean(false)
            val preview = VirtualDisplayPreviewOverlay(
                context = context,
                actions = object : VirtualDisplayPreviewActions {
                    override fun onTakeOver() {
                        val moved = vd.moveTopTaskToDefaultDisplay()
                        tookOver.set(moved)
                        vd.release()
                        overlay?.hide()
                    }

                    override fun onStop() {
                        stopped.set(true)
                        vd.release()
                        overlay?.hide()
                    }
                },
                accessibilityHost = { null },
                canDrawOverlays = { true },
            )
            overlay = preview

            val frameJob = scope.launch {
                combine(vd.previewFrames, vd.previewProtected) { bmp, prot -> bmp to prot }.collect { (bmp, prot) ->
                    preview.updateFrame(bmp, prot)
                }
            }

            val summary = OverlayTaskSummary(
                taskId = "device-verify-1",
                status = "running",
                step = 2,
                summary = "Checking alarms in background",
                active = true,
            )
            assertTrue(preview.update(summary, usingVirtualDisplay = true, gateAllowed = true))

            // Wait for a live rendered frame from the background VirtualDisplay.
            val gotFrame = runBlocking {
                withTimeoutOrNull(12_000L) {
                    vd.previewFrames.first { it != null }
                }
            }
            assertNotNull("background VirtualDisplay must produce live preview frame", gotFrame)
            Thread.sleep(900L)

            // 1. Capture live expanded preview card on main display alongside active VirtualDisplay.
            capture("02-vscreen-preview-expanded.png", "02-vscreen-active-dumpsys.txt")
            val activeDisplays = sh("dumpsys display | grep persona-bg-vd || true")
            val activeWindows = sh("dumpsys window windows | grep -A 35 'PersonaVirtualDisplayPreviewOverlay}:' || true")
            assertTrue("dumpsys display must show persona-bg-vd while active", activeDisplays.contains("persona-bg-vd"))
            assertTrue("dumpsys window must show PersonaVirtualDisplayPreviewOverlay", activeWindows.contains(VirtualDisplayPreviewOverlay.WINDOW_TITLE))
            assertTrue("preview overlay window must be visible on screen", activeWindows.contains("isVisible=true"))

            // 2. Collapse into compact edge pill and capture.
            runOnMainSync(instrumentation) {
                val header = preview.currentView?.findViewWithTag<View>(VirtualDisplayPreviewOverlay.TAG_HEADER)
                assertNotNull(header)
                val _ = header!!.performClick()
            }
            assertTrue("overlay must collapse to compact edge pill", preview.isCollapsed)
            capture("03-vscreen-preview-collapsed.png")

            // Expand back and click Take over -> hands off task to Display.DEFAULT_DISPLAY & tears down VD + overlay.
            runOnMainSync(instrumentation) {
                val header = preview.currentView?.findViewWithTag<View>(VirtualDisplayPreviewOverlay.TAG_HEADER)
                val _ = header!!.performClick()
            }
            Thread.sleep(400L)
            runOnMainSync(instrumentation) {
                val btn = preview.currentView?.findViewWithTag<TextView>(VirtualDisplayPreviewOverlay.TAG_TAKE_OVER)
                assertNotNull(btn)
                val _ = btn!!.performClick()
            }
            Thread.sleep(1_400L)
            assertTrue("Take over must move background task to main display", tookOver.get())
            assertFalse("VirtualDisplay must be released after Take over", vd.isActive)
            assertFalse("preview overlay must close after Take over", preview.isShowing)
            capture("04-after-takeover-main.png", "04-after-takeover-dumpsys.txt")
            assertFalse(
                "0 VirtualDisplay leaks after Take over",
                sh("dumpsys display | grep persona-bg-vd || true").contains("persona-bg-vd"),
            )
            assertFalse(
                "0 preview window leaks after Take over",
                sh("dumpsys window windows | grep PersonaVirtualDisplayPreviewOverlay || true").contains(VirtualDisplayPreviewOverlay.WINDOW_TITLE),
            )

            // 3. Re-launch on a second VirtualDisplay and verify Stop button deterministically tears down both.
            val _ = sh("am force-stop $targetPkg || true")
            val _ = sh("am start -a android.intent.action.MAIN -c android.intent.category.HOME >/dev/null 2>&1 || true")
            Thread.sleep(600L)
            val vdId2 = vd.ensureCreated()
            assertNotNull("second VirtualDisplay must be created", vdId2)
            assertEquals(PhoneControlShellService.START_OK, shell.startApp(vdId2!!, targetPkg))
            vd.setPreviewEnabled(true)
            assertTrue(preview.update(summary.copy(taskId = "device-verify-2", step = 3), usingVirtualDisplay = true, gateAllowed = true))
            Thread.sleep(900L)

            runOnMainSync(instrumentation) {
                val stopBtn = preview.currentView?.findViewWithTag<TextView>(VirtualDisplayPreviewOverlay.TAG_STOP)
                assertNotNull(stopBtn)
                val _ = stopBtn!!.performClick()
            }
            Thread.sleep(900L)
            assertTrue("Stop action must fire", stopped.get())
            assertFalse("VirtualDisplay must be released after Stop", vd.isActive)
            assertFalse("preview overlay must close after Stop", preview.isShowing)
            capture("05-after-stop-home.png", "05-after-stop-dumpsys.txt")
            assertFalse(
                "0 VirtualDisplay leaks after Stop",
                sh("dumpsys display | grep persona-bg-vd || true").contains("persona-bg-vd"),
            )
            assertFalse(
                "0 preview window leaks after Stop",
                sh("dumpsys window windows | grep PersonaVirtualDisplayPreviewOverlay || true").contains(VirtualDisplayPreviewOverlay.WINDOW_TITLE),
            )

            frameJob.cancel()
        } finally {
            overlay?.close()
            virtualDisplay?.release()
            manager.releaseAllDisplays()
            manager.hub.forget()
            manager.setActive(false)
            PhoneControlGateState.resetForShutdown()
            scope.cancel()
        }
    }

    private fun runOnMainSync(
        instrumentation: android.app.Instrumentation,
        block: () -> Unit,
    ) {
        val latch = CountDownLatch(1)
        var error: Throwable? = null
        instrumentation.runOnMainSync {
            try {
                block()
            } catch (t: Throwable) {
                error = t
            } finally {
                latch.countDown()
            }
        }
        assertTrue(latch.await(5, TimeUnit.SECONDS))
        error?.let { throw it }
    }

    @Suppress("DEPRECATION")
    private fun computeSigningPin(context: Context): String? {
        val pm = context.packageManager
        val pkgInfo = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            pm.getPackageInfo(context.packageName, PackageManager.GET_SIGNING_CERTIFICATES)
        } else {
            pm.getPackageInfo(context.packageName, PackageManager.GET_SIGNATURES)
        }
        val certs = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            val info = pkgInfo.signingInfo
            val sigs = if (info?.hasMultipleSigners() == true) info.apkContentsSigners else info?.signingCertificateHistory
            sigs?.map { it.toByteArray() }
        } else {
            pkgInfo.signatures?.map { it.toByteArray() }
        }
        return ShellHandoff.certPin(certs)
    }
}
