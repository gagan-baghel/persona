package persona.platform.phonetools.control

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class OtpExtractorAndConsumeTest {

    @Test
    fun extractsChineseAndEnglishOtpsAndRedactsCode() {
        val smsZh = NotificationEntry(
            id = "n1",
            packageName = "com.android.mms",
            title = "Meituan",
            text = "【美团】您的验证码为 482913，5分钟内有效", // i18n-ignore: test SMS OTP text
            postedAtMs = 1_000L,
        )
        val extractedZh = OtpExtractor.extract(smsZh)
        assertNotNull(extractedZh)
        assertEquals("482913", extractedZh!!.code)
        assertFalse(extractedZh.redactedPreview.contains("482913"))
        assertTrue(extractedZh.redactedPreview.contains("[otp-redacted]"))

        val smsZhShort = NotificationEntry(
            id = "n2",
            packageName = "com.android.mms",
            title = "Delivery",
            text = "您的短信码是 9182，请勿泄露", // i18n-ignore: test SMS OTP text
            postedAtMs = 2_000L,
        )
        assertEquals("9182", OtpExtractor.extract(smsZhShort)?.code)

        val smsEn = NotificationEntry(
            id = "n3",
            packageName = "com.google.android.apps.messaging",
            title = "Acme",
            text = "Your verification code is 730194. Do not share it.",
            postedAtMs = 3_000L,
        )
        val extractedEn = OtpExtractor.extract(smsEn)
        assertNotNull(extractedEn)
        assertEquals("730194", extractedEn!!.code)
        assertFalse(extractedEn.redactedPreview.contains("730194"))
    }

    @Test
    fun ignoresCurrencyAmountsAndCalendarYears() {
        val paymentSms = NotificationEntry(
            id = "money-1",
            packageName = "com.android.mms",
            title = "Bank",
            text = "验证码提示：您2026年消费2000元，动态码 519204", // i18n-ignore: test SMS currency filter
            postedAtMs = 5_000L,
        )
        val extracted = OtpExtractor.extract(paymentSms)
        assertNotNull(extracted)
        assertEquals("519204", extracted!!.code)

        val currencyOnly = NotificationEntry(
            id = "money-2",
            packageName = "com.android.mms",
            title = "Bank",
            text = "验证码相关提醒：金额 2000元 于 2026 年入账", // i18n-ignore: test SMS currency filter
            postedAtMs = 6_000L,
        )
        assertNull(OtpExtractor.extract(currencyOnly))
    }

    @Test
    fun notificationBufferSupportsOneTimeConsumptionAndExpiry() {
        var now = 10_000L
        val buffer = NotificationBuffer(clock = { now })
        buffer.record(
            NotificationEntry(
                id = "otp-1",
                packageName = "com.android.mms",
                title = "ShopApp",
                text = "Your verification code: 654321",
                postedAtMs = 9_500L,
            ),
        )

        // Peek via findLatestOtp does NOT consume.
        val peeked = buffer.findLatestOtp(windowMs = 60_000L)
        assertNotNull(peeked)
        assertEquals("654321", peeked!!.code)
        assertFalse(peeked.toMeta().redactedPreview.orEmpty().contains("654321"))

        // First consume succeeds and returns the code.
        val consumed = buffer.consumeOtp(windowMs = 60_000L, otpId = "otp-1", consume = true)
        assertNotNull(consumed)
        assertEquals("654321", consumed!!.code)

        // Second consume or peek returns null because otp-1 is spent.
        assertNull(buffer.consumeOtp(windowMs = 60_000L, otpId = "otp-1", consume = true))
        assertNull(buffer.findLatestOtp(windowMs = 60_000L))

        // Record a fresh code and advance clock past window.
        buffer.record(
            NotificationEntry(
                id = "otp-2",
                packageName = "com.android.mms",
                title = "ShopApp",
                text = "Login code is 112233",
                postedAtMs = 10_000L,
            ),
        )
        now = 250_000L
        assertNull(buffer.findLatestOtp(windowMs = 180_000L))
    }

    @Test
    fun senderNeverCarriesTheCodeWhenItSitsInTheTitle() {
        val titleIsCode = OtpExtractor.extract(
            NotificationEntry(
                id = "t1",
                packageName = "com.example.sms",
                title = "583920",
                text = "is your verification code",
                postedAtMs = 1_000L,
            ),
        )!!
        assertEquals("583920", titleIsCode.code)
        assertEquals("a title that is only the code falls back to the package", "com.example.sms", titleIsCode.senderOrTitle)
        val meta = titleIsCode.toMeta()
        assertEquals("com.example.sms", meta.sender)
        assertFalse("otp_meta must never carry the code", meta.toJson().toString().contains("583920"))

        val wholeMessageInTitle = OtpExtractor.extract(
            NotificationEntry(
                id = "t2",
                packageName = "com.example.sms",
                title = "Acme: your login code is 471205",
                text = "",
                postedAtMs = 2_000L,
            ),
        )!!
        assertEquals("471205", wholeMessageInTitle.code)
        assertEquals("Acme: your login code is [otp-redacted]", wholeMessageInTitle.senderOrTitle)
        assertFalse(wholeMessageInTitle.toMeta().toJson().toString().contains("471205"))

        val plainTitle = OtpExtractor.extract(
            NotificationEntry(
                id = "t3",
                packageName = "com.example.sms",
                title = "Acme",
                text = "Your verification code is 730194",
                postedAtMs = 3_000L,
            ),
        )!!
        assertEquals("an ordinary title is kept", "Acme", plainTitle.toMeta().sender)
    }

    @Test
    fun reRecordingAConsumedIdWithANewCodeMakesItReadableAgain() {
        var now = 10_000L
        val buffer = NotificationBuffer(clock = { now })
        buffer.record(NotificationEntry("sbn-1", "com.example.sms", "Acme", "Your verification code is 111222", postedAtMs = 9_000L))
        assertEquals("111222", buffer.consumeOtp(otpId = "sbn-1")?.code)
        assertNull(buffer.consumeOtp(otpId = "sbn-1"))

        // A duplicate callback for the very same notification keeps it consumed.
        buffer.record(NotificationEntry("sbn-1", "com.example.sms", "Acme", "Your verification code is 111222", postedAtMs = 9_000L))
        assertNull(buffer.findLatestOtp())
        assertNull(buffer.consumeOtp(otpId = "sbn-1"))

        // The app re-posts a fresh code under the same notification id.
        now = 40_000L
        buffer.record(NotificationEntry("sbn-1", "com.example.sms", "Acme", "Your verification code is 333444", postedAtMs = 39_000L))
        assertEquals(1, buffer.size())
        assertEquals("333444", buffer.findLatestOtp()?.code)
        assertEquals("333444", buffer.consumeOtp(otpId = "sbn-1")?.code)
        assertNull("the new code is one-time too", buffer.consumeOtp(otpId = "sbn-1"))
    }

    @Test
    fun markConsumedSpendsAPeekedCodeOnce() {
        val buffer = NotificationBuffer(clock = { 5_000L })
        buffer.record(NotificationEntry("m1", "com.example.sms", "Acme", "Your verification code is 908172", postedAtMs = 4_000L))
        val peeked = buffer.consumeOtp(otpId = "m1", consume = false)!!
        assertEquals("908172", peeked.code)
        assertTrue(buffer.markConsumed(peeked.otpId))
        assertFalse("already consumed", buffer.markConsumed(peeked.otpId))
        assertNull(buffer.findLatestOtp())
    }

    @Test
    fun fillConsumesTheCodeOnlyAfterTheFieldAcceptedIt() = runTest {
        val buffer = NotificationBuffer(clock = { 5_000L })
        buffer.record(NotificationEntry("f1", "com.example.sms", "264810", "is your verification code", postedAtMs = 4_000L))

        val rejected = mutableListOf<String>()
        val failed = fillOtpThenConsume(buffer, otpId = null, appHint = null, sinceMs = 0L) { code ->
            val _ = rejected.add(code)
            false
        }
        assertTrue(failed is ActionOutcome.Failed)
        assertEquals(listOf("264810"), rejected)
        assertEquals("a rejected fill leaves the code for a retry", "264810", buffer.findLatestOtp()?.code)

        val filled = mutableListOf<String>()
        val ok = fillOtpThenConsume(buffer, otpId = "f1", appHint = null, sinceMs = 0L) { code ->
            val _ = filled.add(code)
            true
        }
        assertTrue(ok is ActionOutcome.Ok)
        assertEquals(listOf("264810"), filled)
        assertFalse("the detail never echoes the code", (ok as ActionOutcome.Ok).detail.contains("264810"))
        assertNull("a successful fill spends the code", buffer.findLatestOtp())

        val none = fillOtpThenConsume(buffer, otpId = null, appHint = null, sinceMs = 0L) { true }
        assertTrue(none is ActionOutcome.Failed)
    }
}
