import AVFoundation
import Foundation
import os

/// The avatar's voice (#29298, docs/assistant/voice.md 5.13): Opus packets as the hub relays them (one per
/// frame, 48 kHz, mono on the measured avatar) decoded by the system's own Opus decoder (`AVAudioConverter`) into PCM16
/// at the call's output rate, which goes to the player exactly as the extension's PCM did (`VoiceAudio.play`), so the
/// jitter buffer, echo cancellation and `clear` work as before. Each piece keeps its presentation time, so the player
/// can say which part of the avatar's timeline is being heard (`VoiceAudio.playhead`).
///
/// The avatar sends Opus with discontinuous transmission: within a reply, silence between words may come as no
/// packets at all. The player would play the next words straight after the last ones, ahead of their time and of the
/// pictures. So a gap in the presentation times inside a reply goes with the packet after it (`Piece.pause`), and the
/// player schedules what of it is still ahead of it (`VoicePlayerClock.pauseAhead`): the pause passed in real time while
/// the player waited, and silence for all of it then would make every word after it late by as much.
/// Main actor, as the socket's frames are; one packet decodes in well under a millisecond.
nonisolated final class VoiceOpusDecoder {
    nonisolated static let log = Logger(subsystem: "persona", category: "voice")

    /// A hole in a reply's times shorter than this is no pause (a packet's own jitter). Any longer one inside a reply is
    /// a pause, however long: a reply is one timeline whose times only grow (5.13).
    static let gapTolerance: TimeInterval = 0.03

    /// One piece for the player: PCM16 at the output rate, where it starts on the avatar's timeline, and the pause in
    /// its reply right before it (0: none).
    struct Piece: Equatable, Sendable {
        var pcm: Data
        var stamp: VoiceMediaStamp
        var seconds: TimeInterval
        var pause: TimeInterval = 0
    }

    let outputRate: Int
    private let converter: AVAudioConverter?
    private let input: AVAudioFormat?
    private let output: AVAudioFormat?
    /// Where the last packet's audio ended, in the reply it belongs to.
    private var next: VoiceMediaStamp?
    private var failures = 0

    init(outputRate: Int) {
        self.outputRate = outputRate
        var description = AudioStreamBasicDescription(mSampleRate: 48000, mFormatID: kAudioFormatOpus, mFormatFlags: 0,
                                                      mBytesPerPacket: 0, mFramesPerPacket: 960, mBytesPerFrame: 0,
                                                      mChannelsPerFrame: 1, mBitsPerChannel: 0, mReserved: 0)
        let input = AVAudioFormat(streamDescription: &description)
        let output = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: Double(outputRate), channels: 1, interleaved: true)
        self.input = input
        self.output = output
        converter = input.flatMap { i in output.flatMap { AVAudioConverter(from: i, to: $0) } }
        if converter == nil { Self.log.error("voice: no Opus decoder for the avatar's voice") }
    }

    /// The packet's audio and the pause its reply's times leave before it; nil when it would not decode.
    func decode(_ packet: VoiceOpusPacket) -> Piece? {
        guard let pcm = decoded(packet.data) else { return nil }
        let seconds = Double(pcm.count / 2) / Double(outputRate)
        var pause: TimeInterval = 0
        if let next, next.generation == packet.stamp.generation {
            let gap = Double(packet.stamp.micros - next.micros) / 1_000_000
            if gap > Self.gapTolerance { pause = gap }
        } else if next != nil {
            // Another reply: the decoder starts it from silence, not from the last one's tail.
            converter?.reset()
        }
        next = packet.stamp.advanced(by: seconds)
        return Piece(pcm: pcm, stamp: packet.stamp, seconds: seconds, pause: pause)
    }

    /// The voice was cut off: the next packet starts a reply of its own.
    func reset() {
        next = nil
        converter?.reset()
    }

    /// One packet decoded into PCM16 at the output rate.
    private func decoded(_ bytes: Data) -> Data? {
        guard let converter, let input, let output, !bytes.isEmpty else { return nil }
        let packet = AVAudioCompressedBuffer(format: input, packetCapacity: 1, maximumPacketSize: bytes.count)
        bytes.withUnsafeBytes { packet.data.copyMemory(from: $0.baseAddress!, byteCount: bytes.count) }
        packet.byteLength = UInt32(bytes.count)
        packet.packetCount = 1
        packet.packetDescriptions?[0] = AudioStreamPacketDescription(mStartOffset: 0, mVariableFramesInPacket: 0,
                                                                      mDataByteSize: UInt32(bytes.count))
        // The longest Opus packet is 120 ms.
        let capacity = AVAudioFrameCount(Double(outputRate) * 0.12) + 1
        guard let pcm = AVAudioPCMBuffer(pcmFormat: output, frameCapacity: capacity) else { return nil }
        var given = false
        var failure: NSError?
        let status = converter.convert(to: pcm, error: &failure) { _, state in
            guard !given else {
                state.pointee = .noDataNow
                return nil
            }
            given = true
            state.pointee = .haveData
            return packet
        }
        guard status != .error, failure == nil, let samples = pcm.int16ChannelData?[0] else {
            failures += 1
            // Once, and then every hundredth: a stream that will not decode should not fill the log.
            if failures % 100 == 1 {
                Self.log.error("voice: an Opus packet of the avatar's voice would not decode (\(self.failures, privacy: .public) so far)")
            }
            return nil
        }
        return Data(bytes: samples, count: Int(pcm.frameLength) * 2)
    }
}
