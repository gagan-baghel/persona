package persona.platform.phonetools

import android.Manifest
import android.app.Application
import android.content.Context
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.content.pm.ResolveInfo
import android.net.Uri
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.api.PhoneToolCall
import persona.core.contracts.api.PhoneToolResult

/**
 * phone_messages_compose on Android (#4050): the messages app opens with the draft and the user sends it there. Persona
 * never sends, never reads messages, asks for no SMS permission, and shows no card of its own, as on iOS.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class MessagesToolTest {
    private val context: Context get() = ApplicationProvider.getApplicationContext()
    private val application: Application get() = ApplicationProvider.getApplicationContext()

    private fun text(result: PhoneToolResult) = result.content.single().jsonObject.getValue("text").jsonPrimitive.content
    private fun body(result: PhoneToolResult): JsonObject = Json.parseToJsonElement(text(result)).jsonObject

    private fun args(vararg recipients: String, body: String = "Running ten minutes late") = buildJsonObject {
        put("recipients", JsonArray(recipients.map(::JsonPrimitive)))
        put("body", body)
    }

    private fun installMessagesApp(uri: String) {
        val app = ResolveInfo().apply { activityInfo = ActivityInfo().apply { packageName = "com.example.messages"; name = "Compose" } }
        shadowOf(context.packageManager).addResolveInfoForIntent(Intent(Intent.ACTION_SENDTO, Uri.parse(uri)), app)
    }

    private fun registry(
        foreground: () -> Boolean = { true },
        sources: () -> Set<PhoneSource> = { setOf(PhoneSource.Messages) },
    ) = PhoneToolRegistry(sources, { true }, foreground, { _, _ -> true },
        { error("the messages app is the decision: Persona shows no card") }, AndroidPhoneTools(context, foreground)::execute)

    @Test fun theDraftOpensInTheMessagesAppAndOnlyTheUserSendsIt() = runBlocking {
        installMessagesApp(TWO_RECIPIENTS_URI)
        val result = registry().call(PhoneToolCall("compose", "phone_messages_compose",
            args(" +1 (555) 010-0199 ", "555 0100", body = "  On my way\nsee you soon ")))

        assertFalse(text(result), result.isError)
        val intent = requireNotNull(shadowOf(application).nextStartedActivity)
        assertEquals(Intent.ACTION_SENDTO, intent.action)
        assertEquals(Uri.parse(TWO_RECIPIENTS_URI), intent.data)
        // The text exactly as given: iOS trims only to check it is not blank.
        assertEquals("  On my way\nsee you soon ", intent.getStringExtra("sms_body"))
        assertTrue("an application-context handoff needs NEW_TASK", intent.flags and Intent.FLAG_ACTIVITY_NEW_TASK != 0)
        val body = body(result)
        assertTrue(body.getValue("handed_to_android").jsonPrimitive.boolean)
        assertEquals(listOf("+1 (555) 010-0199", "555 0100"), body.getValue("recipients").jsonArray.map { it.jsonPrimitive.content })
        val note = body.getValue("note").jsonPrimitive.content
        assertTrue(note, note.contains("only if the user taps Send") && note.contains("cannot tell whether it was sent"))
        assertFalse("Android cannot know the outcome, so it never claims one", body.containsKey("result"))
        assertNull(shadowOf(application).nextStartedActivity)
    }

    @Test fun argumentsAreCheckedAsOnIosBeforeAnythingOpens() = runBlocking {
        installMessagesApp(TWO_RECIPIENTS_URI)
        val registry = registry()
        fun failure(args: JsonObject) = runBlocking {
            val result = registry.call(PhoneToolCall("bad-${args.hashCode()}", "phone_messages_compose", args))
            assertTrue(text(result), result.isError)
            text(result)
        }
        assertEquals("参数错误 / Invalid argument: recipients must be a list of phone numbers or email addresses",
            failure(buildJsonObject { put("recipients", "+15550100199"); put("body", "hi") }))
        assertTrue(failure(args(" ", body = "hi")).endsWith("pass 1–20 recipients"))
        assertTrue(failure(args(*Array(21) { "555010${it % 10}" }, body = "hi")).endsWith("pass 1–20 recipients"))
        assertTrue(failure(args("Alex", body = "hi")).endsWith("\"Alex\" is not a phone number or email address"))
        assertTrue(failure(args("12", body = "hi")).endsWith("\"12\" is not a phone number or email address"))
        assertTrue(failure(args("+15550100199", body = " \n ")).endsWith("body is required"))
        assertTrue(failure(buildJsonObject { put("recipients", JsonArray(listOf(JsonPrimitive("+15550100199")))) })
            .endsWith("body is required"))
        assertNull("no messages intent may be launched", shadowOf(application).nextStartedActivity)
    }

    @Test fun numbersSentAsJsonNumbersAreReadAsTheyPrint() {
        val draft = MessageDraft.parse(buildJsonObject {
            put("recipients", JsonArray(listOf(JsonPrimitive(5550100L), JsonPrimitive("  "))))
            put("body", "hi")
        })
        assertEquals(listOf("5550100"), draft.recipients)
        assertEquals(Uri.parse("smsto:5550100"), draft.uri())
    }

    @Test fun anEmailAddressOrNoMessagesAppOpensNothingAndSaysWhy() = runBlocking {
        val registry = registry()
        val email = registry.call(PhoneToolCall("email", "phone_messages_compose", args("+15550100199", "sam@example.com")))
        assertTrue(email.isError)
        assertTrue(text(email), text(email).contains("\"sam@example.com\" is an email address") && text(email).contains("Nothing was opened"))
        val none = registry.call(PhoneToolCall("none", "phone_messages_compose", args("+15550100199")))
        assertTrue(none.isError)
        assertTrue(text(none), text(none).contains("could not open a messages app") && text(none).contains("nothing was sent"))
        assertFalse(text(none), text(none).contains("不确定") || text(none).contains("uncertain", ignoreCase = true))
        assertNull(shadowOf(application).nextStartedActivity)
    }

    @Test fun theMessagesSwitchIsOffByDefaultAndPersonaMustBeOnScreen() = runBlocking {
        installMessagesApp("smsto:+15550100199")
        var foreground = false
        var sources = emptySet<PhoneSource>()
        val registry = registry({ foreground }, { sources })
        assertTrue(registry.enabledSpecs().isEmpty())
        val off = registry.call(PhoneToolCall("off", "phone_messages_compose", args("+15550100199")))
        assertTrue(text(off), text(off).contains("messages data source is turned off"))
        sources = setOf(PhoneSource.Messages)
        assertEquals(listOf("phone_messages_compose"), registry.enabledSpecs().map { it.name })
        val background = registry.call(PhoneToolCall("background", "phone_messages_compose", args("+15550100199")))
        assertTrue(text(background), text(background).contains("open on screen"))
        assertNull(shadowOf(application).nextStartedActivity)
        foreground = true
        // The hub may mark it autonomous (it is in phoneConfirmedTools); with no card there is nothing to skip.
        val opened = registry.call(PhoneToolCall("on", "phone_messages_compose", args("+15550100199"), autonomous = true))
        assertFalse(text(opened), opened.isError)
        assertEquals(Intent.ACTION_SENDTO, shadowOf(application).nextStartedActivity?.action)
    }

    @Test fun noSmsPermissionIsAskedOrDeclared() {
        assertTrue(PhonePermissions(context).permissions(PhoneSource.Messages).isEmpty())
        assertEquals(PhoneAccess.NotNeeded, PhonePermissions(context).status(PhoneSource.Messages))
        val requested = context.packageManager.getPackageInfo(context.packageName, PackageManager.GET_PERMISSIONS)
            .requestedPermissions?.toList().orEmpty()
        for (permission in listOf(Manifest.permission.SEND_SMS, Manifest.permission.READ_SMS, Manifest.permission.RECEIVE_SMS)) {
            assertFalse(permission, permission in requested)
        }
        assertFalse("phone_messages_compose" in PhoneToolCatalog.confirmedWriteNames)
    }

    private companion object {
        const val TWO_RECIPIENTS_URI = "smsto:+1%20(555)%20010-0199;555%200100"
    }
}
