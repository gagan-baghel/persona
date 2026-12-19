package persona.platform.phonetools.control

import android.app.Notification
import android.content.ComponentName
import android.content.Context
import android.os.Bundle
import android.provider.Settings
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/**
 * The verification-code listener (A7): what it buffers from a notification, that it buffers nothing unless remote
 * screen control and verification codes are both on, how notification access is detected, and that neither the buffered
 * text nor a code shows up when an entry is printed.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class PhoneControlNotificationListenerTest {
    private val context: Context = ApplicationProvider.getApplicationContext()

    @Before fun reset() = PhoneControlGateState.resetForShutdown()

    @After fun tearDown() {
        PhoneControlGateState.resetForShutdown()
        PhoneControlNotificationListener.setConnectedForTest(false)
    }

    private fun extras(title: String? = null, text: String? = null, bigText: String? = null, subText: String? = null) =
        Bundle().apply {
            title?.let { putCharSequence(Notification.EXTRA_TITLE, it) }
            text?.let { putCharSequence(Notification.EXTRA_TEXT, it) }
            bigText?.let { putCharSequence(Notification.EXTRA_BIG_TEXT, it) }
            subText?.let { putCharSequence(Notification.EXTRA_SUB_TEXT, it) }
        }

    @Test fun buildsAnEntryPreferringTheExpandedText() {
        val entry = PhoneControlNotificationListener.entryOf(
            key = "0|com.example.sms|7|null|10001",
            packageName = "com.example.sms",
            postTime = 1_700_000_000_000L,
            extras = extras(title = "ShopApp", text = "Your code…", bigText = "Your login code is 482913", subText = "SIM 1"),
            ownPackage = context.packageName,
        )!!
        assertEquals("0|com.example.sms|7|null|10001:1700000000000", entry.id)
        assertEquals("com.example.sms", entry.packageName)
        assertEquals("ShopApp", entry.title)
        assertEquals("Your login code is 482913", entry.text)
        assertEquals("SIM 1", entry.subText)
        assertEquals("482913", OtpExtractor.extract(entry)?.code)
    }

    @Test fun skipsPersonaItselfNotificationsWithoutTextAndMissingExtras() {
        fun entry(packageName: String, extras: Bundle?) = PhoneControlNotificationListener.entryOf(
            key = "k",
            packageName = packageName,
            postTime = 1L,
            extras = extras,
            ownPackage = context.packageName,
        )
        assertNull(entry(context.packageName, extras(title = "Persona", text = "Your code is 123456")))
        assertNull(entry("com.example.sms", extras(subText = "only a sub text")))
        assertNull(entry("com.example.sms", null))
    }

    @Test fun usesTheCurrentTimeWhenThePostTimeIsMissing() {
        val entry = PhoneControlNotificationListener.entryOf(
            key = "k",
            packageName = "com.example.sms",
            postTime = 0L,
            extras = extras(text = "Code 7788"),
            ownPackage = context.packageName,
            now = { 42L },
        )!!
        assertEquals(42L, entry.postedAtMs)
        assertEquals("k:42", entry.id)
    }

    @Test fun buffersOnlyWhileControlAndVerificationCodesAreBothOn() {
        val entry = NotificationEntry("sms-1", "com.example.sms", "Bank", "Your verification code is 555123", postedAtMs = 1L)

        PhoneControlGateState.update(master = false, otp = true)
        PhoneControlGateState.recordNotification(entry)
        assertEquals("control off", 0, PhoneControlGateState.notificationBuffer.size())

        PhoneControlGateState.update(master = true, otp = false)
        PhoneControlGateState.recordNotification(entry)
        assertEquals("verification codes off", 0, PhoneControlGateState.notificationBuffer.size())

        PhoneControlGateState.update(master = true, otp = true)
        PhoneControlGateState.recordNotification(entry)
        assertEquals(1, PhoneControlGateState.notificationBuffer.size())

        // Turning verification codes off forgets what was buffered.
        PhoneControlGateState.update(master = true, otp = false)
        assertEquals(0, PhoneControlGateState.notificationBuffer.size())
    }

    @Test fun notificationAccessIsReadFromTheSecureSettingOrTheBoundListener() {
        assertFalse(PhoneControlPermissionsChecker.isNotificationListenerEnabled(context))
        assertFalse(PhoneControlPermissionsChecker.check(context).notificationListener)

        val component = ComponentName(context, PhoneControlNotificationListener::class.java)
        Settings.Secure.putString(context.contentResolver, "enabled_notification_listeners", "com.other/.Listener:${component.flattenToString()}")
        assertTrue(PhoneControlPermissionsChecker.isNotificationListenerEnabled(context))
        assertTrue(PhoneControlPermissionsChecker.check(context).notificationListener)

        Settings.Secure.putString(context.contentResolver, "enabled_notification_listeners", "com.other/.Listener")
        assertFalse(PhoneControlPermissionsChecker.isNotificationListenerEnabled(context))
        PhoneControlNotificationListener.setConnectedForTest(true)
        assertTrue(PhoneControlPermissionsChecker.isNotificationListenerEnabled(context))
    }

    @Test fun printingAnEntryOrACodeNeverShowsTheCode() {
        val entry = NotificationEntry("sms-2", "com.example.sms", "Bank", "Your verification code is 918273", postedAtMs = 5L)
        val otp = OtpExtractor.extract(entry)!!
        assertEquals("918273", otp.code)
        for (printed in listOf(entry.toString(), otp.toString(), "$entry $otp")) {
            assertFalse(printed, printed.contains("918273"))
            assertFalse(printed, printed.contains("verification code"))
        }
    }

    @Test fun consumedCodesListsOnlyTheCodesAlreadyHandedOut() {
        val buffer = NotificationBuffer(clock = { 10_000L })
        buffer.record(NotificationEntry("a", "com.example.sms", "Bank", "Verification code 111222", postedAtMs = 9_000L))
        buffer.record(NotificationEntry("b", "com.example.sms", "Shop", "Verification code 333444", postedAtMs = 9_500L))
        assertEquals(emptySet<String>(), buffer.consumedCodes())
        val _ = buffer.consumeOtp(otpId = "a")
        assertEquals(setOf("111222"), buffer.consumedCodes())
        buffer.clear()
        assertEquals(emptySet<String>(), buffer.consumedCodes())
    }
}
