package persona.platform.phonetools

import android.app.Application
import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageInfo
import android.media.MediaMetadata
import android.media.session.MediaController
import android.media.session.MediaSession
import android.media.session.MediaSessionManager
import android.media.session.PlaybackState
import android.os.Bundle
import android.provider.MediaStore
import android.provider.Settings
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.api.PhoneToolCall
import persona.core.contracts.api.PhoneToolResult
import persona.platform.phonetools.control.PhoneControlNotificationListener

/**
 * phone_media_control, phone_media_play and phone_media_open on Android (#4050): commands and searches go to the app
 * with the active media session, seen through the notification listener Persona already declares; a Spotify / YouTube
 * search opens the same links as on iOS. No Persona card, as on iOS; results say which app was asked and whether it
 * reported the change.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class MediaToolTest {
    private val context: Context get() = ApplicationProvider.getApplicationContext()
    private val application: Application get() = ApplicationProvider.getApplicationContext()
    private val listener get() = ComponentName(context, PhoneControlNotificationListener::class.java)

    @Before fun noNotificationAccess() {
        PhoneControlNotificationListener.setConnectedForTest(false)
        Settings.Secure.putString(context.contentResolver, "enabled_notification_listeners", "")
    }

    private fun allowNotificationAccess() =
        Settings.Secure.putString(context.contentResolver, "enabled_notification_listeners", listener.flattenToString())

    private fun text(result: PhoneToolResult) = result.content.single().jsonObject.getValue("text").jsonPrimitive.content
    private fun body(result: PhoneToolResult): JsonObject = Json.parseToJsonElement(text(result)).jsonObject
    private fun JsonObject.string(key: String) = getValue(key).jsonPrimitive.content
    private fun args(vararg pairs: Pair<String, String>) = buildJsonObject { pairs.forEach { (key, value) -> put(key, value) } }

    private fun now(state: Int, title: String? = null, artist: String? = null, actions: Long = EVERYTHING) =
        MediaNow(state, actions, title, artist, null)

    /** An app's media session: reads report [upcoming] one by one, then the last one stays. */
    private class FakeApp(override val packageName: String, override val name: String, var current: MediaNow) : MediaApp {
        val upcoming = ArrayDeque<MediaNow>()
        val sent = mutableListOf<String>()
        val searches = mutableListOf<Pair<String, String?>>()
        var reads = 0
        override fun now(): MediaNow { reads++; upcoming.removeFirstOrNull()?.let { current = it }; return current }
        override fun send(action: String) { sent += action }
        override fun playFromSearch(query: String, extras: Bundle) {
            searches += query to extras.getString(MediaStore.EXTRA_MEDIA_FOCUS)
        }
    }

    private fun tool(vararg apps: MediaApp, waits: MutableList<Long> = mutableListOf()) =
        MediaTool(context, { apps.toList() }, { waits += it })

    /** The model's answer for a failure MediaTool throws, as the registry turns it into a result. */
    private suspend fun failure(block: suspend () -> PhoneToolResult): String = try {
        val result = block()
        assertTrue(text(result), result.isError)
        text(result)
    } catch (failure: PhoneToolFailure) {
        text(PhoneToolText.failure(failure, PhoneSource.Media))
    }

    @Test fun controlGoesToThePlayingAppAndSaysWhatItReports() = runBlocking {
        val podcasts = FakeApp("com.example.podcasts", "Podcasts", now(PlaybackState.STATE_PAUSED, "Episode 12"))
        val music = FakeApp("com.example.music", "Music Player", now(PlaybackState.STATE_PLAYING, "Song A", "Band"))
        // Listed as playing, still playing at the first read after the command, paused at the second.
        music.upcoming += listOf(now(PlaybackState.STATE_PLAYING, "Song A", "Band"), now(PlaybackState.STATE_PLAYING, "Song A", "Band"),
            now(PlaybackState.STATE_PAUSED, "Song A", "Band"))
        val waits = mutableListOf<Long>()
        val result = tool(podcasts, music, waits = waits).control(args("action" to "pause"))

        assertFalse(text(result), result.isError)
        assertEquals(listOf("pause"), music.sent)
        assertTrue("the paused app listed first is not the one playing", podcasts.sent.isEmpty())
        val body = body(result)
        assertEquals("pause", body.string("action"))
        assertEquals("paused", body.string("playback"))
        assertEquals("Song A", body.string("title"))
        assertEquals("Band", body.string("subtitle"))
        assertEquals("Music Player", body.string("app"))
        assertEquals("com.example.music", body.string("package"))
        assertTrue(body.getValue("confirmed").jsonPrimitive.boolean)
        assertFalse(body.containsKey("note"))
        // It reported the pause on the second read after the command: one wait in between.
        assertEquals(listOf(MediaTool.SETTLE_STEP_MILLIS), waits)

        // Status sends nothing. With nothing playing now it reads the session Android lists first, and leaves out what
        // that app does not report (no artist), as iOS leaves out empty fields.
        val status = body(tool(podcasts, music).control(args("action" to "status")))
        assertEquals(setOf("action", "playback", "title", "app", "package"), status.keys)
        assertEquals("Podcasts", status.string("app"))
        assertEquals("Episode 12", status.string("title"))
        assertEquals(listOf("pause"), music.sent)
        assertTrue(podcasts.sent.isEmpty())
    }

    @Test fun nextIsConfirmedByANewTrackAndAnIgnoredCommandSaysSo() = runBlocking {
        val music = FakeApp("com.example.music", "Music Player", now(PlaybackState.STATE_PLAYING, "Song A", "Band"))
        music.upcoming += listOf(now(PlaybackState.STATE_PLAYING, "Song A", "Band"),
            now(PlaybackState.STATE_SKIPPING_TO_NEXT, "Song A", "Band"), now(PlaybackState.STATE_PLAYING, "Song B", "Band"))
        val waits = mutableListOf<Long>()
        val next = body(tool(music, waits = waits).control(args("action" to "next")))
        assertEquals("Song B", next.string("title"))
        assertTrue(next.getValue("confirmed").jsonPrimitive.boolean)
        assertEquals(listOf(MediaTool.SETTLE_STEP_MILLIS), waits)

        // Nothing changes: after the whole budget the result says the app had not reported it, never that it happened.
        waits.clear()
        val ignored = body(tool(music, waits = waits).control(args("action" to "previous")))
        assertFalse(ignored.getValue("confirmed").jsonPrimitive.boolean)
        assertEquals("Song B", ignored.string("title"))
        assertTrue(ignored.string("note"), ignored.string("note").contains("had not reported the change after 2 seconds"))
        assertEquals(MediaTool.CONTROL_SETTLE_MILLIS, waits.sum())
        assertEquals(listOf("next", "previous"), music.sent)
    }

    @Test fun withNothingPlayingTheSessionAndroidListsFirstIsTheOneThatPlayedLast() = runBlocking {
        val last = FakeApp("com.example.music", "Music Player", now(PlaybackState.STATE_PAUSED, "Song A"))
        val earlier = FakeApp("com.example.radio", "Radio", now(PlaybackState.STATE_STOPPED))
        last.upcoming += listOf(now(PlaybackState.STATE_PAUSED, "Song A"), now(PlaybackState.STATE_PLAYING, "Song A"))
        val body = body(tool(last, earlier).control(args("action" to "play")))
        assertEquals(listOf("play"), last.sent)
        assertTrue(earlier.sent.isEmpty())
        assertEquals("playing", body.string("playback"))
    }

    @Test fun anActionTheSessionDoesNotOfferOrNoSessionChangesNothing() = runBlocking {
        val radio = FakeApp("com.example.radio", "Radio",
            now(PlaybackState.STATE_PLAYING, "Live", actions = PlaybackState.ACTION_PLAY or PlaybackState.ACTION_PAUSE))
        val refused = failure { tool(radio).control(args("action" to "next")) }
        assertTrue(refused, refused.contains("Radio does not offer next right now") && refused.contains("nothing changed"))
        assertTrue(radio.sent.isEmpty())

        val none = failure { tool().control(args("action" to "pause")) }
        assertTrue(none, none.contains("No app on this Android phone has an active media session") && none.contains("nothing changed"))
        // Status with nothing playing is an answer, not a failure.
        val status = tool().control(args("action" to "status"))
        assertFalse(text(status), status.isError)
        assertEquals("stopped", body(status).string("playback"))
        assertFalse(body(status).containsKey("app"))
    }

    @Test fun argumentsAreCheckedAsOnIosBeforeAnySessionIsRead() = runBlocking {
        val untouchable = MediaTool(context, { fail("sessions read before the arguments were checked"); emptyList() }, { })
        assertEquals("参数错误 / Invalid argument: action is required", failure { untouchable.control(buildJsonObject { }) })
        assertEquals("参数错误 / Invalid argument: action must be play, pause, next, previous or status",
            failure { untouchable.control(args("action" to "stop")) })
        assertEquals("参数错误 / Invalid argument: query is required", failure { untouchable.play(args("query" to "  ")) })
        assertEquals("参数错误 / Invalid argument: kind must be song, album or playlist",
            failure { untouchable.play(args("query" to "Kind of Blue", "kind" to "track")) })
        assertEquals("参数错误 / Invalid argument: service and query are required",
            failure { untouchable.open(args("service" to "spotify")) })
        assertEquals("参数错误 / Invalid argument: service must be spotify or youtube",
            failure { untouchable.open(args("service" to "tidal", "query" to "jazz")) })
    }

    @Test fun playAsksTheAppThatTakesSearchesWithTheKindAsMediaFocus() = runBlocking {
        val podcasts = FakeApp("com.example.podcasts", "Podcasts",
            now(PlaybackState.STATE_PLAYING, "Episode 12", actions = PlaybackState.ACTION_PLAY or PlaybackState.ACTION_PAUSE))
        val idle = FakeApp("com.example.idle", "Idle Music", now(PlaybackState.STATE_PAUSED, "Old song"))
        val music = FakeApp("com.example.music", "Music Player", now(PlaybackState.STATE_PLAYING, "Song A", "Band"))
        music.upcoming += listOf(now(PlaybackState.STATE_PLAYING, "Song A", "Band"),
            now(PlaybackState.STATE_BUFFERING, "Kind of Blue", "Miles Davis"), now(PlaybackState.STATE_PLAYING, "So What", "Miles Davis"))
        val waits = mutableListOf<Long>()
        val result = tool(podcasts, idle, music, waits = waits).play(args("query" to " Kind of Blue Miles Davis ", "kind" to "album"))

        assertFalse(text(result), result.isError)
        // The playing app that takes searches goes before an idle one listed earlier; the podcast app takes none.
        assertEquals(listOf("Kind of Blue Miles Davis" to MediaStore.Audio.Albums.ENTRY_CONTENT_TYPE), music.searches)
        assertTrue(idle.searches.isEmpty() && podcasts.searches.isEmpty())
        val body = body(result)
        assertEquals("album", body.string("kind"))
        assertEquals("So What", body.string("title"))
        assertEquals("Miles Davis", body.string("artist"))
        assertEquals("playing", body.string("playback"))
        assertEquals("Music Player", body.string("app"))
        assertTrue(body.getValue("confirmed").jsonPrimitive.boolean)
        assertTrue(body.string("note"), body.string("note").contains("check the title"))
        assertEquals(listOf(MediaTool.SETTLE_STEP_MILLIS), waits)

        // Song is the default kind; with nothing playing, the first app Android lists that takes searches.
        val quiet = FakeApp("com.example.music", "Music Player", now(PlaybackState.STATE_PAUSED, "Song A"))
        waits.clear()
        val pending = body(tool(podcasts.also { it.current = it.current.copy(state = PlaybackState.STATE_PAUSED) }, quiet,
            waits = waits).play(args("query" to "focus coding")))
        assertEquals(listOf("focus coding" to MediaStore.Audio.Media.ENTRY_CONTENT_TYPE), quiet.searches)
        assertEquals("song", pending.string("kind"))
        assertFalse(pending.getValue("confirmed").jsonPrimitive.boolean)
        assertTrue(pending.string("note"), pending.string("note").contains("had not started a new track after 5 seconds"))
        assertEquals(MediaTool.SEARCH_SETTLE_MILLIS, waits.sum())
    }

    @Test fun playWithoutAnAppThatTakesSearchesPlaysNothingAndSaysWhy() = runBlocking {
        val none = failure { tool().play(args("query" to "jazz")) }
        assertTrue(none, none.contains("No app on this Android phone has an active media session") &&
            none.contains("nothing was played") && none.contains("phone_media_open"))
        val podcasts = FakeApp("com.example.podcasts", "Podcasts",
            now(PlaybackState.STATE_PAUSED, actions = PlaybackState.ACTION_PLAY))
        val radio = FakeApp("com.example.radio", "Radio", now(PlaybackState.STATE_STOPPED, actions = PlaybackState.ACTION_PLAY))
        val named = failure { tool(podcasts, radio).play(args("query" to "jazz")) }
        assertTrue(named, named.contains("(Podcasts, Radio) do not take a search") && named.contains("nothing was played"))
    }

    @Test fun openUsesIossSearchLinks() {
        assertEquals("https://open.spotify.com/search/%E5%91%A8%E6%9D%B0%E4%BC%A6%20%E6%99%B4%E5%A4%A9",
            MediaTool.searchUrl("spotify", "周杰伦 晴天"))
        assertEquals("https://www.youtube.com/results?search_query=lo-fi%20beats%20%26%20chill_~.%21%2B",
            MediaTool.searchUrl("youtube", "lo-fi beats & chill_~.!+"))
        assertNull(MediaTool.searchUrl("tidal", "jazz"))

        val result = MediaTool(context, { error("open reads no session") }).open(args("service" to "youtube", "query" to " lo-fi beats "))
        assertFalse(text(result), result.isError)
        val intent = requireNotNull(shadowOf(application).nextStartedActivity)
        assertEquals(Intent.ACTION_VIEW, intent.action)
        assertEquals("https://www.youtube.com/results?search_query=lo-fi%20beats", intent.dataString)
        assertTrue(intent.hasCategory(Intent.CATEGORY_BROWSABLE))
        assertTrue(intent.flags and Intent.FLAG_ACTIVITY_NEW_TASK != 0)
        val body = body(result)
        assertEquals("youtube", body.string("opened"))
        assertEquals("lo-fi beats", body.string("query"))
        assertFalse(body.getValue("playing").jsonPrimitive.boolean)
        assertEquals("Only the search was opened; nothing plays until the user picks something.", body.string("note"))
    }

    @Test fun openWithNothingToOpenTheLinkSaysNothingOpened() = runBlocking {
        val nothing = object : ContextWrapper(context) {
            override fun startActivity(intent: Intent) { throw ActivityNotFoundException() }
            override fun startActivity(intent: Intent, options: Bundle?) { throw ActivityNotFoundException() }
        }
        val failed = MediaTool(nothing, { emptyList() }).open(args("service" to "spotify", "query" to "jazz"))
        assertTrue(text(failed), failed.isError && text(failed).contains("Android could not open spotify") &&
            text(failed).contains("Nothing was opened"))
    }

    private fun registry(foreground: () -> Boolean, sources: () -> Set<PhoneSource>) = PhoneToolRegistry(sources, { true },
        foreground, PhonePermissions(context)::allowed, { error("media tools never ask first, as on iOS") },
        AndroidPhoneTools(context, foreground)::execute)

    /** A session as Android's MediaSessionManager lists it, for an app with a launcher name. */
    private fun addSession(packageName: String, label: String?, state: Int, title: String, artist: String) {
        if (label != null) shadowOf(context.packageManager).installPackage(PackageInfo().apply {
            this.packageName = packageName
            applicationInfo = ApplicationInfo().apply { this.packageName = packageName; nonLocalizedLabel = label }
        })
        val controller = MediaController(context, MediaSession(context, "test-$packageName").sessionToken)
        shadowOf(controller).setPackageName(packageName)
        shadowOf(controller).setPlaybackState(PlaybackState.Builder().setState(state, 0L, 1f)
            .setActions(PlaybackState.ACTION_PLAY_PAUSE or PlaybackState.ACTION_SKIP_TO_NEXT).build())
        shadowOf(controller).setMetadata(MediaMetadata.Builder().putString(MediaMetadata.METADATA_KEY_TITLE, title)
            .putString(MediaMetadata.METADATA_KEY_ARTIST, artist).build())
        shadowOf(context.getSystemService(MediaSessionManager::class.java)).addController(controller)
    }

    @Test fun theMusicSwitchIsOffByDefaultAndControlNeedsNotificationAccess() = runBlocking {
        var sources = emptySet<PhoneSource>()
        var foreground = false
        val registry = registry({ foreground }, { sources })
        assertTrue(registry.enabledSpecs().isEmpty())
        val off = registry.call(PhoneToolCall("off", "phone_media_control", args("action" to "status")))
        assertTrue(text(off), text(off).contains("media data source is turned off"))

        sources = setOf(PhoneSource.Media)
        // Without notification access Android lists no other app's session: only the search links are offered.
        assertEquals(listOf("phone_media_open"), registry.enabledSpecs().map { it.name })
        assertEquals(PhoneAccess.Denied, PhonePermissions(context).status(PhoneSource.Media))
        val denied = registry.call(PhoneToolCall("denied", "phone_media_control", args("action" to "status")))
        assertTrue(text(denied), denied.isError && text(denied).contains("通知使用权") && text(denied).contains("notification access"))

        allowNotificationAccess()
        assertEquals(PhoneAccess.Granted, PhonePermissions(context).status(PhoneSource.Media))
        assertEquals(listOf("phone_media_play", "phone_media_control", "phone_media_open"), registry.enabledSpecs().map { it.name })
        addSession("com.example.radio", null, PlaybackState.STATE_PAUSED, "Morning show", "Host")
        addSession("com.example.music", "Music Player", PlaybackState.STATE_PLAYING, "Song A", "Band")
        // In the background too: Android's media sessions need no screen, as on iOS.
        val status = registry.call(PhoneToolCall("status", "phone_media_control", args("action" to "status")))
        assertFalse(text(status), status.isError)
        val body = body(status)
        assertEquals("playing", body.string("playback"))
        assertEquals("Song A", body.string("title"))
        assertEquals("Band", body.string("subtitle"))
        assertEquals("Music Player", body.string("app"))
        assertEquals("com.example.music", body.string("package"))
        // An app Android does not name for Persona goes by its package.
        assertEquals("com.example.radio", MediaAccess.appName(context, "com.example.radio"))
        // A command goes through the real controller's transport controls; this session never reports a new track, so
        // the answer says so after the wait instead of claiming the skip.
        val next = registry.call(PhoneToolCall("next", "phone_media_control", args("action" to "next")))
        assertFalse(text(next), next.isError)
        assertFalse(body(next).getValue("confirmed").jsonPrimitive.boolean)
        assertEquals("Music Player", body(next).string("app"))

        // The search links open another app, which Android allows only while Persona is on screen.
        val background = registry.call(PhoneToolCall("bg", "phone_media_open", args("service" to "spotify", "query" to "jazz")))
        assertTrue(text(background), text(background).contains("open on screen"))
        assertNull(shadowOf(application).nextStartedActivity)
        foreground = true
        val opened = registry.call(PhoneToolCall("open", "phone_media_open", args("service" to "spotify", "query" to "jazz")))
        assertFalse(text(opened), opened.isError)
        assertEquals("https://open.spotify.com/search/jazz", shadowOf(application).nextStartedActivity?.dataString)
    }

    @Test fun allowOpensAndroidsNotificationAccessPageForPersonasListener() {
        val intent = MediaAccess.settingsIntent(context)
        assertEquals(Settings.ACTION_NOTIFICATION_LISTENER_DETAIL_SETTINGS, intent.action)
        assertEquals(listener.flattenToString(), intent.getStringExtra(Settings.EXTRA_NOTIFICATION_LISTENER_COMPONENT_NAME))
        assertTrue(MediaAccess.openSettings(context))
        assertEquals(Settings.ACTION_NOTIFICATION_LISTENER_DETAIL_SETTINGS, shadowOf(application).nextStartedActivity?.action)
        // A phone without a page for one listener gets the whole list; with neither, Allow says it could not open it.
        val detailMissing = object : ContextWrapper(context) {
            val opened = mutableListOf<String?>()
            override fun startActivity(intent: Intent) {
                if (intent.action == Settings.ACTION_NOTIFICATION_LISTENER_DETAIL_SETTINGS) throw ActivityNotFoundException()
                opened += intent.action
            }
        }
        assertTrue(MediaAccess.openSettings(detailMissing))
        assertEquals(listOf(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS), detailMissing.opened)
        val nothing = object : ContextWrapper(context) {
            override fun startActivity(intent: Intent) { throw ActivityNotFoundException() }
        }
        assertFalse(MediaAccess.openSettings(nothing))
        // No runtime permission and no card: the switch, notification access and (for the links) the screen are the rules.
        assertTrue(PhonePermissions(context).permissions(PhoneSource.Media).isEmpty())
        assertTrue(listOf("phone_media_play", "phone_media_control", "phone_media_open").none { it in PhoneToolCatalog.confirmedWriteNames })
        assertFalse(PhoneToolCatalog.autonomousEligible("phone_media_play", buildJsonObject { }))
    }

    @Test fun playbackWordsAreIossPlusLoadingAndError() {
        assertEquals("playing", MediaTool.playback(PlaybackState.STATE_PLAYING))
        assertEquals("paused", MediaTool.playback(PlaybackState.STATE_PAUSED))
        assertEquals("stopped", MediaTool.playback(PlaybackState.STATE_STOPPED))
        assertEquals("stopped", MediaTool.playback(PlaybackState.STATE_NONE))
        assertEquals("seeking", MediaTool.playback(PlaybackState.STATE_FAST_FORWARDING))
        assertEquals("loading", MediaTool.playback(PlaybackState.STATE_BUFFERING))
        assertEquals("loading", MediaTool.playback(PlaybackState.STATE_SKIPPING_TO_NEXT))
        assertEquals("error", MediaTool.playback(PlaybackState.STATE_ERROR))
        // A session that lists no actions is asked anyway; one that lists some is held to them.
        assertTrue(now(PlaybackState.STATE_PLAYING, actions = 0L).offers("next"))
        assertTrue(now(PlaybackState.STATE_PLAYING, actions = PlaybackState.ACTION_PLAY_PAUSE).offers("pause"))
        assertFalse(now(PlaybackState.STATE_PLAYING, actions = PlaybackState.ACTION_PLAY_PAUSE).offers("previous"))
    }

    private companion object {
        val EVERYTHING = PlaybackState.ACTION_PLAY or PlaybackState.ACTION_PAUSE or PlaybackState.ACTION_PLAY_PAUSE or
            PlaybackState.ACTION_SKIP_TO_NEXT or PlaybackState.ACTION_SKIP_TO_PREVIOUS or PlaybackState.ACTION_PLAY_FROM_SEARCH
    }
}
