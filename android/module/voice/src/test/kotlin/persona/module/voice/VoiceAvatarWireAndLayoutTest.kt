package persona.module.voice

import java.io.File
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Pure JVM tests for docs/assistant/voice.md §5.13 wire parsing, H.264 Annex-B helpers,
 * Opus DTX gap silence filling, schedule/gen interruption rules, and portrait aspect-fit layout.
 */
class VoiceAvatarWireAndLayoutTest {

    @Test fun audioBinaryFrameRoutingAndUnknownTypes() {
        val pcmPayload = byteArrayOf(1, 2, 3, 4)
        assertEquals(
            AvatarAudioFrame.Pcm(pcmPayload),
            VoiceAvatarWire.parseAudioFrame(VoiceAvatarWire.encodePcmFrame(pcmPayload)),
        )

        val opusPacket = VoiceOpusPacket(
            stamp = VoiceMediaStamp(gen = 0x0000_0007L, ptsUs = 1_234_567_890L),
            data = byteArrayOf(0xFC.toByte(), 0x11, 0x22),
        )
        val encodedOpus = VoiceAvatarWire.encodeOpusFrame(opusPacket)
        assertEquals(13 + 3, encodedOpus.size)
        assertEquals(0x02.toByte(), encodedOpus[0])
        assertEquals(AvatarAudioFrame.Opus(opusPacket), VoiceAvatarWire.parseAudioFrame(encodedOpus))

        // Unsigned 32-bit gen past Int.MAX_VALUE parses without sign corruption.
        val highGen = VoiceOpusPacket(VoiceMediaStamp(gen = 0x8000_0005L, ptsUs = 42L), byteArrayOf(9))
        assertEquals(AvatarAudioFrame.Opus(highGen), VoiceAvatarWire.parseAudioFrame(VoiceAvatarWire.encodeOpusFrame(highGen)))

        // Truncated or unknown type bytes are ignored.
        assertEquals(AvatarAudioFrame.Unknown, VoiceAvatarWire.parseAudioFrame(ByteArray(0)))
        assertEquals(AvatarAudioFrame.Unknown, VoiceAvatarWire.parseAudioFrame(ByteArray(13).apply { this[0] = 0x02 }))
        assertEquals(AvatarAudioFrame.Unknown, VoiceAvatarWire.parseAudioFrame(byteArrayOf(0x03, 1, 2, 3)))
        assertEquals(AvatarAudioFrame.Unknown, VoiceAvatarWire.parseAudioFrame(byteArrayOf(0x11, 1, 2, 3)))
    }

    @Test fun videoBinaryFrameParsingAndH264AnnexBHelpers() {
        val sps = byteArrayOf(0x67, 0x42, 0x00, 0x1F)
        val pps = byteArrayOf(0x68, 0xCE.toByte(), 0x3C, 0x80.toByte())
        val aud = byteArrayOf(0x09, 0x10)
        val idr = byteArrayOf(0x65, 0x88.toByte(), 0x84.toByte())
        val annexB = H264AnnexB.withStartCode(sps) + H264AnnexB.withStartCode(pps) +
            H264AnnexB.withStartCode(aud) + H264AnnexB.withStartCode(idr)

        val unit = VoiceAvatarAccessUnit(
            stamp = VoiceMediaStamp(gen = 3L, ptsUs = 500_000L),
            keyframe = true,
            annexB = annexB,
        )
        val wire = VoiceAvatarWire.encodeVideoFrame(unit)
        assertEquals(0x11.toByte(), wire[0])
        assertEquals(0x01.toByte(), wire[1])
        val decoded = VoiceAvatarWire.parseVideoFrame(wire)
        assertEquals(unit, decoded)

        // Extra reserved flag bits are ignored; bit 0 alone determines keyframe.
        val deltaWire = wire.copyOf().also { it[1] = 0xFE.toByte() }
        assertFalse(VoiceAvatarWire.parseVideoFrame(deltaWire)!!.keyframe)

        // Truncated or wrong type byte returns null.
        assertNull(VoiceAvatarWire.parseVideoFrame(ByteArray(14).apply { this[0] = 0x11 }))
        assertNull(VoiceAvatarWire.parseVideoFrame(wire.copyOf().also { it[0] = 0x12 }))

        val nals = H264AnnexB.splitNalUnits(annexB)
        assertEquals(4, nals.size)
        val sets = H264AnnexB.parameterSets(nals)
        assertNotNull(sets)
        assertArrayEquals(sps, sets!!.first)
        assertArrayEquals(pps, sets.second)
        assertTrue(H264AnnexB.hasIdr(nals))

        val stripped = H264AnnexB.splitNalUnits(H264AnnexB.stripAud(nals))
        assertEquals(3, stripped.size)
        assertFalse(stripped.any { H264AnnexB.nalType(it) == H264AnnexB.NAL_AUD })
    }

    @Test fun opusGapTrackerFillsIntraReplySilenceAndResetsAcrossReplies() {
        val tracker = OpusGapTracker(outputRate = 24_000)
        val frameBytes20ms = 24_000 / 50 * 2 // 960 bytes = 20 ms

        // First packet: no leading silence.
        assertEquals(0, tracker.silenceBytesBefore(VoiceMediaStamp(1L, 1_000_000L), frameBytes20ms))
        // Contiguous 20 ms later: no silence.
        assertEquals(0, tracker.silenceBytesBefore(VoiceMediaStamp(1L, 1_020_000L), frameBytes20ms))
        // Within 30 ms jitter tolerance (25 ms gap): no silence.
        assertEquals(0, tracker.silenceBytesBefore(VoiceMediaStamp(1L, 1_065_000L), frameBytes20ms))
        // 500 ms DTX pause inside the same reply: fills 500 ms of PCM16 mono at 24 kHz (24000 bytes).
        assertEquals(24_000, tracker.silenceBytesBefore(VoiceMediaStamp(1L, 1_585_000L), frameBytes20ms))

        // New reply generation: no cross-reply silence fill.
        assertTrue(tracker.isNewReply(2L))
        assertEquals(0, tracker.silenceBytesBefore(VoiceMediaStamp(2L, 5_000_000L), frameBytes20ms))

        // Reset clears tracking.
        tracker.reset()
        assertFalse(tracker.isNewReply(2L))
    }

    @Test fun pcm16ResamplerAndOpusHeadCsdAreValid() {
        // 48 kHz -> 24 kHz halves the sample count while preserving DC value.
        val inSamples = 960 // 20 ms at 48 kHz
        val pcm48 = ByteArray(inSamples * 2)
        for (i in 0 until inSamples) {
            val v = 1200
            pcm48[i * 2] = (v and 0xFF).toByte()
            pcm48[i * 2 + 1] = ((v shr 8) and 0xFF).toByte()
        }
        val pcm24 = resamplePcm16Mono(pcm48, 48_000, 24_000)
        assertEquals(480 * 2, pcm24.size)
        val firstSample = (pcm24[0].toInt() and 0xFF) or (pcm24[1].toInt() shl 8)
        assertEquals(1200, firstSample)

        val head = opusHeadCsd(48_000, 1)
        assertEquals(19, head.size)
        assertEquals("OpusHead", String(head, 0, 8, Charsets.US_ASCII))
        assertEquals(1, head[8].toInt())
        assertEquals(1, head[9].toInt())
    }

    @Test fun scheduleEnforcesGenClearWatermarkAndAudioClockSync() {
        val discarded = mutableListOf<Int>()
        val schedule = VoiceAvatarSchedule<Int>(onDiscard = { discarded += it })

        // Add idle frame (gen 0) and speech frames (gen 1).
        assertTrue(schedule.add(VoiceMediaStamp(0L, 100_000L), 10))
        assertTrue(schedule.add(VoiceMediaStamp(1L, 200_000L), 11))
        assertTrue(schedule.add(VoiceMediaStamp(1L, 300_000L), 12))

        // Voice playhead at 250 ms picks frame 11 (200 ms) and holds frame 12 (300 ms).
        val d1 = schedule.next(VoiceMediaStamp(1L, 250_000L), nowMs = 1000L)
        assertEquals(11, d1.show?.picture)
        assertEquals(1, d1.dropped) // frame 10 (100 ms) was > 100 ms late

        // Clear gen=1 drops queued gen 1 frame (12), raises watermark to 1.
        schedule.clear(1L)
        assertEquals(1L, schedule.cut)
        assertTrue(schedule.isCut(1L))
        assertFalse(schedule.isCut(0L))
        assertFalse(schedule.isCut(2L))
        assertEquals(0, schedule.pendingCount)
        assertTrue(12 in discarded)

        // Late-arriving frames of gen 1 are rejected immediately; idle (gen 0) and gen 2 are accepted.
        assertFalse(schedule.add(VoiceMediaStamp(1L, 340_000L), 13))
        assertTrue(13 in discarded)
        assertTrue(schedule.add(VoiceMediaStamp(0L, 400_000L), 14))
        assertTrue(schedule.add(VoiceMediaStamp(2L, 500_000L), 15))

        // reset() preserves cut watermark; resetAll() clears it for a new call.
        schedule.reset()
        assertEquals(1L, schedule.cut)
        schedule.resetAll()
        assertEquals(0L, schedule.cut)
    }

    @Test fun scheduleDropsFramesOver100msLateAndHoldsIdleBeforeNewVoice() {
        val schedule = VoiceAvatarSchedule<String>()
        schedule.add(VoiceMediaStamp(1L, 1_000_000L), "early")
        schedule.add(VoiceMediaStamp(1L, 1_200_000L), "late-drop")
        schedule.add(VoiceMediaStamp(1L, 1_350_000L), "on-time")

        // Playhead at 1400 ms: 1000 ms and 1200 ms are > 100 ms late, 1350 ms shows.
        val d = schedule.next(VoiceMediaStamp(1L, 1_400_000L), nowMs = 2000L)
        assertEquals("on-time", d.show?.picture)
        assertEquals(2, d.dropped)

        // Idle clock holds short of an arrived reply's first voice stamp until it plays.
        schedule.resetAll()
        schedule.add(VoiceMediaStamp(0L, 1_000_000L), "idle-1")
        schedule.add(VoiceMediaStamp(2L, 1_200_000L), "reply-2-first")
        schedule.voiceArrived(VoiceMediaStamp(2L, 1_200_000L), nowMs = 5000L)
        val held = schedule.next(voice = null, nowMs = 5500L)
        assertEquals("idle-1", held.show?.picture)
        assertEquals(1, schedule.pendingCount) // reply-2-first still waiting for voice playhead
    }

    @Test fun layoutPreservesPortraitAspectZeroJumpAndPresentationModes() {
        // Unknown -> square.
        assertEquals(1f, VoiceAvatarLayout.aspect(decoded = null, announced = null), 0.0001f)
        // Announced portrait 448x768 before first decoded frame.
        val portrait = VoiceAvatarVideoSize(448, 768)
        assertEquals(448f / 768f, VoiceAvatarLayout.aspect(decoded = null, announced = portrait), 0.0001f)
        // Decoded frame size wins (and updates if keyframe changes resolution).
        val updated = VoiceAvatarVideoSize(512, 768)
        assertEquals(512f / 768f, VoiceAvatarLayout.aspect(decoded = updated, announced = portrait), 0.0001f)

        // Aspect-fit centers a 448x768 portrait in a 360x640 box without distortion.
        val fitted = VoiceAvatarLayout.fit(360f, 640f, portrait.aspect)
        assertEquals(360f, fitted.width, 0.5f)
        assertEquals(360f / portrait.aspect, fitted.height, 0.5f)
        assertEquals(0f, fitted.left, 0.5f)
        assertEquals((640f - fitted.height) / 2f, fitted.top, 0.5f)

        // Placement across narrow phone (360x780) vs wide tablet (1024x768).
        assertEquals(VoiceAvatarLayout.Place.Cover, VoiceAvatarLayout.place(VoiceAvatarMode.Full, 360f, 780f))
        assertEquals(VoiceAvatarLayout.Place.Banner, VoiceAvatarLayout.place(VoiceAvatarMode.Side, 360f, 780f))
        assertEquals(VoiceAvatarLayout.Place.None, VoiceAvatarLayout.place(VoiceAvatarMode.Voice, 360f, 780f))
        assertEquals(VoiceAvatarLayout.Place.Column, VoiceAvatarLayout.place(VoiceAvatarMode.Side, 1024f, 768f))
        assertEquals(VoiceAvatarMode.Full, VoiceAvatarMode.defaultFor(wide = false))
        assertEquals(VoiceAvatarMode.Side, VoiceAvatarMode.defaultFor(wide = true))
    }

    @Test fun parsesMockAvatarFixtureBinCompatibleWithVoiceMockPy() {
        // Verify our Annex-B and wire codecs cleanly parse the real fixture used by scripts/mock/voice_mock.py.
        val candidates = listOf(
            File("../../scripts/mock/avatar/fixture.bin"),
            File("../../../scripts/mock/avatar/fixture.bin"),
            File("scripts/mock/avatar/fixture.bin"),
        )
        val fixture = candidates.firstOrNull { it.isFile }
        assertNotNull("Expected scripts/mock/avatar/fixture.bin to exist in repo", fixture)
        val bytes = fixture!!.readBytes()
        assertEquals("PAVF", String(bytes, 0, 4, Charsets.US_ASCII))
        assertEquals(1, bytes[4].toInt())

        var pos = 5
        var idleCount = 0
        var speechCount = 0
        var opusCount = 0
        var keyframesWithParamSets = 0
        while (pos + 8 <= bytes.size) {
            val kind = bytes[pos].toInt().toChar()
            val flags = bytes[pos + 1].toInt() and 0xFF
            val len = VoiceAvatarWire.readUint32BE(bytes, pos + 4).toInt()
            val payload = bytes.copyOfRange(pos + 8, pos + 8 + len)
            pos += 8 + len
            when (kind) {
                'I', 'S' -> {
                    val isKey = (flags and 1) != 0
                    val unit = VoiceAvatarAccessUnit(VoiceMediaStamp(if (kind == 'S') 1L else 0L, pos.toLong()), isKey, payload)
                    val roundTrip = VoiceAvatarWire.parseVideoFrame(VoiceAvatarWire.encodeVideoFrame(unit))
                    assertEquals(unit, roundTrip)
                    if (isKey) {
                        val nals = H264AnnexB.splitNalUnits(payload)
                        assertNotNull("Keyframe must carry SPS+PPS", H264AnnexB.parameterSets(nals))
                        assertTrue("Keyframe must carry IDR", H264AnnexB.hasIdr(nals))
                        keyframesWithParamSets++
                    }
                    if (kind == 'I') idleCount++ else speechCount++
                }
                'A' -> {
                    val pkt = VoiceOpusPacket(VoiceMediaStamp(1L, opusCount * 20_000L), payload)
                    val parsed = VoiceAvatarWire.parseAudioFrame(VoiceAvatarWire.encodeOpusFrame(pkt))
                    assertEquals(AvatarAudioFrame.Opus(pkt), parsed)
                    opusCount++
                }
            }
        }
        assertTrue("Fixture should contain idle frames", idleCount > 0)
        assertTrue("Fixture should contain speech frames", speechCount > 0)
        assertTrue("Fixture should contain Opus packets", opusCount > 0)
        assertTrue("Fixture should contain H.264 keyframes with SPS/PPS/IDR", keyframesWithParamSets >= 2)
    }

    @Test fun playheadClockReanchorsAfterClearAndRejectsStaleEpochWrites() {
        val clock = VoicePlayheadClock(initialRateHz = 24_000)
        clock.reset(24_000)
        val epoch1 = clock.currentEpoch()

        // First reply: 480 frames (20 ms at 24 kHz) starting at frame 0, pts = 1_000_000 us.
        assertTrue(clock.onWritten(epoch1, 480L, VoiceMediaStamp(1L, 1_000_000L)))
        assertEquals(VoiceMediaStamp(1L, 1_010_000L), clock.playhead(240L))

        // Clear: AudioTrack.pause/flush/play keeps playbackHeadPosition at a non-zero offset (e.g. 48_000).
        val epoch2 = clock.beginClear()
        // Stale in-flight write from epoch1 arriving concurrently with clear must be rejected.
        assertFalse(clock.onWritten(epoch1, 480L, VoiceMediaStamp(1L, 1_020_000L)))
        assertNull(clock.playhead(48_000L))

        clock.reanchorAfterClear(epoch2, actualHeadPosition = 48_000L)
        // New reply written after clear starts at 48_000 and resolves accurately as playbackHead advances.
        assertTrue(clock.onWritten(epoch2, 480L, VoiceMediaStamp(2L, 5_000_000L)))
        assertEquals(VoiceMediaStamp(2L, 5_000_000L), clock.playhead(48_000L))
        assertEquals(VoiceMediaStamp(2L, 5_010_000L), clock.playhead(48_240L))
        assertNull("Past end of written frames returns null", clock.playhead(48_480L))
    }

    @Test fun layoutFitPreservesSquareAndLandscapeInsideNarrowStageWithoutOverflow() {
        // 512x512 square in 360x640 narrow Cover stays 360x360 centred (never 640x640 stretched/clipped).
        val squareCover = VoiceAvatarLayout.fit(360f, 640f, 1f)
        assertEquals(360f, squareCover.width, 0.01f)
        assertEquals(360f, squareCover.height, 0.01f)
        assertEquals(0f, squareCover.left, 0.01f)
        assertEquals(140f, squareCover.top, 0.01f)

        // 1280x720 landscape (16:9) in 360x260 Banner stays 360x202.5 centred.
        val landscapeBanner = VoiceAvatarLayout.fit(360f, 260f, 1280f / 720f)
        assertEquals(360f, landscapeBanner.width, 0.01f)
        assertEquals(202.5f, landscapeBanner.height, 0.05f)
        assertEquals(0f, landscapeBanner.left, 0.01f)
        assertEquals((260f - 202.5f) / 2f, landscapeBanner.top, 0.05f)

        // shownPlace falls back to None when avatar is off / video impossible and no poster covers.
        assertEquals(
            VoiceAvatarLayout.Place.None,
            VoiceAvatarLayout.shownPlace(
                mode = VoiceAvatarMode.Full,
                negotiated = true,
                videoPossible = false,
                posterCovers = false,
                pageWidth = 360f,
                pageHeight = 780f,
            ),
        )
        // Keeps Cover when video is off/disabled but a poster is available.
        assertEquals(
            VoiceAvatarLayout.Place.Cover,
            VoiceAvatarLayout.shownPlace(
                mode = VoiceAvatarMode.Full,
                negotiated = true,
                videoPossible = false,
                posterCovers = true,
                pageWidth = 360f,
                pageHeight = 780f,
            ),
        )
    }
}
