import Foundation
import Testing
@testable import Persona

/// Local barge-in (#33179): the user talking over the voice for 300 ms, while it plays with echo cancellation on, cuts it
/// off on the phone; the uplink hands that on once per stretch.
struct VoiceBargeInTests {
    @Test func fifteenBuffersOfVoiceCutInGapsIncluded() {
        var b = VoiceBargeIn()
        var fired = false
        for _ in 0..<7 { if b.push(rms: 0.05, seconds: 0.02, armed: true) { fired = true } } // 140 ms
        for _ in 0..<3 { if b.push(rms: 0, seconds: 0.02, armed: true) { fired = true } } // a 60 ms gap
        for _ in 0..<4 { if b.push(rms: 0.05, seconds: 0.02, armed: true) { fired = true } } // 280 ms
        #expect(!fired)
        let at300 = b.push(rms: 0.05, seconds: 0.02, armed: true)
        let after = b.push(rms: 0.05, seconds: 0.02, armed: true)
        #expect(at300)
        #expect(!after)
    }

    @Test func aLongGapDisarmingOrAQuietVoiceDoNotCutIn() {
        var b = VoiceBargeIn()
        for _ in 0..<14 { _ = b.push(rms: 0.05, seconds: 0.02, armed: true) }
        for _ in 0..<7 { _ = b.push(rms: 0, seconds: 0.02, armed: true) } // 140 ms gap
        let afterGap = b.push(rms: 0.05, seconds: 0.02, armed: true)
        #expect(!afterGap)
        for _ in 0..<13 { _ = b.push(rms: 0.05, seconds: 0.02, armed: true) }
        _ = b.push(rms: 0.05, seconds: 0.02, armed: false)
        let afterDisarm = b.push(rms: 0.05, seconds: 0.02, armed: true)
        #expect(!afterDisarm)
        var quiet = VoiceBargeIn()
        var quietFired = false
        for _ in 0..<50 {
            if quiet.push(rms: VoiceBargeIn.voiceRMS * 0.9, seconds: 0.02, armed: true) { quietFired = true }
        }
        #expect(!quietFired)
    }

    @Test func theUplinkHandsOnACutInOnlyWhileArmedAndNotMuted() {
        final class Count: @unchecked Sendable {
            let lock = NSLock()
            var n = 0
            func add() { lock.withLock { n += 1 } }
            var value: Int { lock.withLock { n } }
        }
        let count = Count()
        let uplink = VoiceUplink()
        uplink.onBargeIn { count.add() }
        let loud = VoicePCM.data([Int16](repeating: 3000, count: 320)) // 20 ms at 16 kHz, about 0.09 RMS
        for _ in 0..<20 { uplink.push(loud, rate: 16000) }
        #expect(count.value == 0) // not armed: the voice does not play
        uplink.bargeArmed = true
        uplink.isMuted = true
        for _ in 0..<20 { uplink.push(loud, rate: 16000) }
        #expect(count.value == 0)
        uplink.isMuted = false
        for _ in 0..<15 { uplink.push(loud, rate: 16000) }
        #expect(count.value == 1)
    }
}
