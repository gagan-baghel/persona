package persona.platform.phonetools

import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.MediaMetadata
import android.media.session.MediaController
import android.media.session.MediaSessionManager
import android.media.session.PlaybackState
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.MediaStore
import android.provider.Settings
import kotlinx.coroutines.delay
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonObjectBuilder
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.api.PhoneToolResult
import persona.platform.phonetools.control.PhoneControlNotificationListener
import persona.platform.phonetools.control.PhoneControlPermissionsChecker

/**
 * phone_media_control, phone_media_play and phone_media_open (iOS MediaTool, #2284) on Android (#4050). iOS drives the
 * Music app's player; Android has no system music player, so control and play go to the app that holds the active media
 * session (MediaSessionManager.getActiveSessions), whichever app that is. Android shows other apps' sessions only to a
 * notification listener the user allowed, so those two need notification access for the listener Persona already
 * declares ([MediaAccess]); nothing here reads a notification. phone_media_open opens the same Spotify / YouTube search
 * links as iOS. Results name the app that was asked and say what it had not confirmed, instead of iOS's Music app.
 */
internal class MediaTool(
    private val context: Context,
    private val sessions: () -> List<MediaApp> = { MediaAccess.activeSessions(context) },
    /** Waits between reads while an app applies a command; replaced in tests. */
    private val pause: suspend (Long) -> Unit = { delay(it) },
) {
    /** play, pause, next, previous or status of the app that is playing, else the session Android lists first. */
    suspend fun control(args: JsonObject): PhoneToolResult {
        val action = args.text("action") ?: invalid("action is required")
        if (action !in ACTIONS) invalid("action must be play, pause, next, previous or status")
        val (app, before) = target(sessions().map { it to it.now() })
            ?: return if (action == "status") nothingPlaying() else noSession(action)
        if (action == "status") return controlResult(action, app, before, confirmed = null)
        if (!before.offers(action)) unavailable(
            "${app.name} 现在不接受这个操作 / ${app.name} does not offer $action right now (its media session " +  // i18n-ignore: tool result for the model
                "does not list it), so nothing changed.",
        )
        app.send(action)
        val (after, confirmed) = settle(app, CONTROL_SETTLE_MILLIS) { now -> applied(action, before, now) }
        return controlResult(action, app, after, confirmed)
    }

    /**
     * Asks the app with an active session that takes searches (the playing one first) to play the best match for the
     * query, with the kind as Android's media focus; the app picks the match, as Apple Music does on iOS.
     */
    suspend fun play(args: JsonObject): PhoneToolResult {
        val query = args.text("query") ?: invalid("query is required")
        val kind = args.text("kind") ?: "song"
        val focus = FOCUS[kind] ?: invalid("kind must be song, album or playlist")
        val listed = sessions().map { it to it.now() }
        val (app, before) = (listed.filter { it.second.active } + listed)
            .firstOrNull { it.second.actions and PlaybackState.ACTION_PLAY_FROM_SEARCH != 0L }
            ?: return noSearch(listed.map { it.first.name }.distinct())
        app.playFromSearch(query, Bundle().apply { putString(MediaStore.EXTRA_MEDIA_FOCUS, focus) })
        val (after, confirmed) = settle(app, SEARCH_SETTLE_MILLIS) { now ->
            now.state == PlaybackState.STATE_PLAYING && now.title != null && now.track != before.track
        }
        return PhoneToolResult.text(buildJsonObject {
            put("kind", kind)
            put("query", query)
            after.title?.let { put("title", it) }
            after.artist?.let { put("artist", it) }
            put("playback", playback(after.state))
            appFields(app)
            put("confirmed", confirmed)
            put("note", if (confirmed) {
                "${app.name} picked this match for the search and is playing it; Android lets the app choose, so " +
                    "check the title against what the user asked for."
            } else {
                "Android passed the search to ${app.name}, which had not started a new track after " +
                    "${SEARCH_SETTLE_MILLIS / 1000} seconds: it may still be loading, or it found nothing. Call " +
                    "phone_media_control with status to see what is playing."
            })
        }.toString())
    }

    /** iOS's universal links: the app when it is installed and handles them, otherwise the web page. */
    fun open(args: JsonObject): PhoneToolResult {
        val service = args.text("service")
        val query = args.text("query")
        if (service == null || query == null) invalid("service and query are required")
        val url = searchUrl(service, query) ?: invalid("service must be spotify or youtube")
        val intent = Intent(Intent.ACTION_VIEW, Uri.parse(url))
            .addCategory(Intent.CATEGORY_BROWSABLE).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        try {
            context.startActivity(intent)
        } catch (_: ActivityNotFoundException) {
            return openFailure(service)
        } catch (_: SecurityException) {
            return openFailure(service)
        }
        return PhoneToolResult.text(buildJsonObject {
            put("opened", service)
            put("query", query)
            put("playing", false)
            put("note", "Only the search was opened; nothing plays until the user picks something.")
        }.toString())
    }

    /** Reads [app] until [done] holds or [budget] runs out: what it reports last, and whether [done] held. */
    private suspend fun settle(app: MediaApp, budget: Long, done: (MediaNow) -> Boolean): Pair<MediaNow, Boolean> {
        var waited = 0L
        while (true) {
            val now = app.now()
            if (done(now)) return now to true
            if (waited >= budget) return now to false
            pause(SETTLE_STEP_MILLIS)
            waited += SETTLE_STEP_MILLIS
        }
    }

    private fun controlResult(action: String, app: MediaApp, now: MediaNow, confirmed: Boolean?) =
        PhoneToolResult.text(buildJsonObject {
            put("action", action)
            put("playback", playback(now.state))
            now.title?.let { put("title", it) }
            now.artist?.let { put("subtitle", it) }
            appFields(app)
            if (confirmed != null) {
                put("confirmed", confirmed)
                if (!confirmed) put("note", "Android passed $action to ${app.name}, which had not reported the change " +
                    "after ${CONTROL_SETTLE_MILLIS / 1000} seconds: it may still be applying it, or it ignored it. Call " +
                    "status to check.")
            }
        }.toString())

    private fun JsonObjectBuilder.appFields(app: MediaApp) {
        put("app", app.name)
        put("package", app.packageName)
    }

    private fun nothingPlaying() = PhoneToolResult.text(buildJsonObject {
        put("action", "status")
        put("playback", "stopped")
        put("note", "No app on this Android phone has an active media session, so nothing is playing.")
    }.toString())

    private fun noSession(action: String) = PhoneToolText.unavailable(
        "安卓手机上没有正在使用的媒体会话，什么也没改 / No app on this Android phone has an active media session (none " +  // i18n-ignore: tool result for the model
            "has played since it was last closed), so there is nothing to $action and nothing changed. Ask the user to " +
            "open their music app and play something, then retry.",
    )

    private fun noSearch(apps: List<String>) = PhoneToolText.unavailable(
        "安卓手机上没有能按搜索播放的音乐 App，什么也没放 / " +  // i18n-ignore: tool result for the model
            (if (apps.isEmpty()) "No app on this Android phone has an active media session"
            else "The apps with an active media session (${apps.joinToString(", ")}) do not take a search to play") +
            ", so nothing was played. Android can only ask a music app that is running to play a search: ask the user " +
            "to open their music app (such as Spotify or YouTube Music) and play anything once, then retry, or use " +
            "phone_media_open to open a search.",
    )

    private fun openFailure(service: String) = PhoneToolText.unavailable(
        "安卓没能打开 $service，什么也没打开 / Android could not open $service: no app or browser opens its links. " +  // i18n-ignore: tool result for the model
            "Nothing was opened.",
    )

    companion object {
        private val ACTIONS = setOf("play", "pause", "next", "previous", "status")

        /** iOS's kinds as Android's media focus (MediaStore.EXTRA_MEDIA_FOCUS), which play-from-search apps read. */
        val FOCUS = mapOf(
            "song" to MediaStore.Audio.Media.ENTRY_CONTENT_TYPE,
            "album" to MediaStore.Audio.Albums.ENTRY_CONTENT_TYPE,
            "playlist" to MediaStore.Audio.Playlists.ENTRY_CONTENT_TYPE,
        )

        private const val HEX = "0123456789ABCDEF"
        const val SETTLE_STEP_MILLIS = 200L
        const val CONTROL_SETTLE_MILLIS = 2_000L
        const val SEARCH_SETTLE_MILLIS = 5_000L

        /**
         * The session a command goes to: the first one playing (or about to), else the first Android lists, which is
         * the one that played last.
         */
        fun target(listed: List<Pair<MediaApp, MediaNow>>): Pair<MediaApp, MediaNow>? =
            listed.firstOrNull { it.second.active } ?: listed.firstOrNull()

        /** Whether the app reports what [action] asked for. */
        fun applied(action: String, before: MediaNow, now: MediaNow): Boolean = when (action) {
            "play" -> now.state == PlaybackState.STATE_PLAYING
            "pause" -> now.state == PlaybackState.STATE_PAUSED || now.state == PlaybackState.STATE_STOPPED ||
                now.state == PlaybackState.STATE_NONE
            else -> now.title != null && now.track != before.track
        }

        /** iOS's playback words (MediaTool.status), plus loading and error, which Android's sessions report. */
        fun playback(state: Int): String = when (state) {
            PlaybackState.STATE_PLAYING -> "playing"
            PlaybackState.STATE_PAUSED -> "paused"
            PlaybackState.STATE_STOPPED, PlaybackState.STATE_NONE -> "stopped"
            PlaybackState.STATE_FAST_FORWARDING, PlaybackState.STATE_REWINDING -> "seeking"
            PlaybackState.STATE_BUFFERING, PlaybackState.STATE_CONNECTING, PlaybackState.STATE_SKIPPING_TO_NEXT,
            PlaybackState.STATE_SKIPPING_TO_PREVIOUS, PlaybackState.STATE_SKIPPING_TO_QUEUE_ITEM -> "loading"
            PlaybackState.STATE_ERROR -> "error"
            else -> "unknown"
        }

        /**
         * iOS MediaTool.searchURL: the query percent-encoded except letters, digits and -._~ (UTF-8 bytes for the
         * rest, as iOS's URL ends up), in a Spotify or YouTube search link; null for any other service.
         */
        fun searchUrl(service: String, query: String): String? {
            val term = buildString {
                for (byte in query.toByteArray(Charsets.UTF_8)) {
                    val char = (byte.toInt() and 0xff).toChar()
                    if (char in 'a'..'z' || char in 'A'..'Z' || char in '0'..'9' || char in "-._~") append(char)
                    else append('%').append(HEX[byte.toInt() shr 4 and 0xf]).append(HEX[byte.toInt() and 0xf])
                }
            }
            return when (service) {
                "spotify" -> "https://open.spotify.com/search/$term"
                "youtube" -> "https://www.youtube.com/results?search_query=$term"
                else -> null
            }
        }
    }
}

/** What one app's media session reports right now. */
internal data class MediaNow(
    val state: Int,
    /** PlaybackState's ACTION_* bits; 0 when the app reports none. */
    val actions: Long,
    val title: String?,
    val artist: String?,
    val album: String?,
) {
    val track: Triple<String?, String?, String?> get() = Triple(title, artist, album)

    /** Playing, or on its way there (loading, seeking, skipping). */
    val active: Boolean get() = state !in IDLE

    /** Whether the session lists [action]; an app that lists no actions at all is asked anyway. */
    fun offers(action: String): Boolean {
        if (actions == 0L) return true
        val bits = when (action) {
            "play" -> PlaybackState.ACTION_PLAY or PlaybackState.ACTION_PLAY_PAUSE
            "pause" -> PlaybackState.ACTION_PAUSE or PlaybackState.ACTION_PLAY_PAUSE
            "next" -> PlaybackState.ACTION_SKIP_TO_NEXT
            "previous" -> PlaybackState.ACTION_SKIP_TO_PREVIOUS
            else -> return true
        }
        return actions and bits != 0L
    }

    private companion object {
        val IDLE = setOf(PlaybackState.STATE_NONE, PlaybackState.STATE_STOPPED, PlaybackState.STATE_PAUSED,
            PlaybackState.STATE_ERROR)
    }
}

/** One app's active media session, as Persona reads and commands it. */
internal interface MediaApp {
    val packageName: String
    /** The app's name as the phone shows it (its package name when Android does not say). */
    val name: String
    fun now(): MediaNow
    /** play, pause, next or previous. */
    fun send(action: String)
    fun playFromSearch(query: String, extras: Bundle)
}

private class ControllerApp(private val controller: MediaController, override val name: String) : MediaApp {
    override val packageName: String get() = controller.packageName

    override fun now(): MediaNow {
        val state = controller.playbackState
        val metadata = controller.metadata
        fun text(vararg keys: String) = keys.firstNotNullOfOrNull { key ->
            metadata?.getString(key)?.trim()?.takeIf { it.isNotEmpty() }
        }
        return MediaNow(
            state = state?.state ?: PlaybackState.STATE_NONE,
            actions = state?.actions ?: 0L,
            title = text(MediaMetadata.METADATA_KEY_TITLE, MediaMetadata.METADATA_KEY_DISPLAY_TITLE),
            artist = text(MediaMetadata.METADATA_KEY_ARTIST, MediaMetadata.METADATA_KEY_ALBUM_ARTIST,
                MediaMetadata.METADATA_KEY_DISPLAY_SUBTITLE),
            album = text(MediaMetadata.METADATA_KEY_ALBUM),
        )
    }

    override fun send(action: String) {
        val controls = controller.transportControls
        when (action) {
            "play" -> controls.play()
            "pause" -> controls.pause()
            "next" -> controls.skipToNext()
            "previous" -> controls.skipToPrevious()
            else -> error("not a media command: $action")
        }
    }

    override fun playFromSearch(query: String, extras: Bundle) = controller.transportControls.playFromSearch(query, extras)
}

/**
 * Notification access, which Android requires before it lists other apps' media sessions. It is granted to the
 * notification listener remote screen control already declares (PhoneControlNotificationListener, which records nothing
 * unless remote screen control and its verification codes are both on), so one switch in Android's settings covers both.
 */
internal object MediaAccess {
    fun listener(context: Context) = ComponentName(context, PhoneControlNotificationListener::class.java)

    fun granted(context: Context): Boolean = PhoneControlPermissionsChecker.isNotificationListenerEnabled(context)

    /** The active sessions, most recent first; Android throws SecurityException without notification access. */
    fun activeSessions(context: Context): List<MediaApp> {
        val manager = context.getSystemService(MediaSessionManager::class.java)
            ?: unavailable("这台安卓手机没有媒体会话服务 / This Android phone has no media session service.")  // i18n-ignore: tool result for the model
        return manager.getActiveSessions(listener(context)).map { ControllerApp(it, appName(context, it.packageName)) }
    }

    /** The launcher name of [packageName]; launcher apps are visible to Persona (the manifest's MAIN / LAUNCHER query). */
    fun appName(context: Context, packageName: String): String = try {
        val packages = context.packageManager
        packages.getApplicationLabel(packages.getApplicationInfo(packageName, 0)).toString().ifBlank { packageName }
    } catch (_: PackageManager.NameNotFoundException) {
        packageName
    }

    /** Android's notification access page for Persona's listener (the list of every app's before Android 11). */
    fun settingsIntent(context: Context): Intent =
        if (Build.VERSION.SDK_INT >= 30) {
            Intent(Settings.ACTION_NOTIFICATION_LISTENER_DETAIL_SETTINGS)
                .putExtra(Settings.EXTRA_NOTIFICATION_LISTENER_COMPONENT_NAME, listener(context).flattenToString())
        } else {
            Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)
        }

    /**
     * Opens [settingsIntent], falling back to the whole list where a phone has no page for one listener; false when
     * neither opens.
     */
    fun openSettings(context: Context): Boolean {
        for (intent in listOf(settingsIntent(context), Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS))) {
            try {
                context.startActivity(intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                return true
            } catch (_: ActivityNotFoundException) {
            } catch (_: SecurityException) {
            }
        }
        return false
    }
}
