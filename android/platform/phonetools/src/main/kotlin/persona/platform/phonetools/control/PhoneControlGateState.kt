package persona.platform.phonetools.control

import java.util.concurrent.atomic.AtomicBoolean

/**
 * Process-wide switches read at the entry of the accessibility and notification callbacks, so a phone with remote
 * screen control off does no work and allocates nothing there.
 */
object PhoneControlGateState {
    private val masterEnabled = AtomicBoolean(false)
    private val otpAllowed = AtomicBoolean(true)
    private val privilegedShellEnabled = AtomicBoolean(false)

    /** Recent notifications for verification codes; memory only, cleared whenever control or OTP reading turns off. */
    val notificationBuffer: NotificationBuffer = NotificationBuffer()

    /** Hides any live remote-control task overlay (for example when Safe Pause triggers). */
    fun hideActiveOverlay() {
        TaskStatusOverlay.hideActive()
    }

    fun isMasterEnabled(): Boolean = masterEnabled.get()

    fun isOtpAllowed(): Boolean = otpAllowed.get()

    fun isOtpIngestionActive(): Boolean = masterEnabled.get() && otpAllowed.get()

    fun isPrivilegedShellEnabled(): Boolean = privilegedShellEnabled.get()

    fun isPrivilegedShellActive(): Boolean = masterEnabled.get() && privilegedShellEnabled.get()

    /** Buffers one notification from [PhoneControlNotificationListener]; dropped unless both switches are on. */
    fun recordNotification(entry: NotificationEntry) {
        if (isOtpIngestionActive()) notificationBuffer.record(entry)
    }

    fun update(master: Boolean, otp: Boolean) {
        if (masterEnabled.getAndSet(master) != master) {
            PhoneControlAccessibilityService.instance.value?.let { service ->
                service.mainExecutor.execute { service.syncEditorFlag() }
            }
        }
        otpAllowed.set(otp)
        if (!master || !otp) {
            notificationBuffer.clear()
        }
    }

    fun updatePrivilegedShell(enabled: Boolean) {
        privilegedShellEnabled.set(enabled)
    }

    fun resetForShutdown() {
        privilegedShellEnabled.set(false)
        update(master = false, otp = true)
    }
}
