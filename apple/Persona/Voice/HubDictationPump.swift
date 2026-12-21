import AVFoundation
import Foundation

/// Turns the dictation microphone's buffers into the hub's 16 kHz mono PCM16 (`HubDictationWire`) and hands them to the
/// uplink. The tap calls `feed` on the audio thread, one buffer at a time, as `VoiceCapturePump` does for calls.
nonisolated final class HubDictationPump: @unchecked Sendable {
    private let converter: AVAudioConverter
    private let target: AVAudioFormat
    private let sourceRate: Double
    private let uplink: HubDictationUplink
    // Touched only from the audio thread (feed) and the converter's input block, which runs inside feed.
    private var input: AVAudioPCMBuffer?
    private var supplied = false

    /// Nil when the input's format cannot be converted (no microphone, a format with no rate): the hub then gets no
    /// audio, says nothing, and the device's words are kept.
    init?(input: AVAudioFormat, uplink: HubDictationUplink) {
        guard input.sampleRate > 0, input.channelCount > 0,
              let target = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: Double(HubDictationWire.sampleRate),
                                         channels: 1, interleaved: true),
              let converter = AVAudioConverter(from: input, to: target) else { return nil }
        self.converter = converter
        self.target = target
        sourceRate = input.sampleRate
        self.uplink = uplink
    }

    func feed(_ buffer: AVAudioPCMBuffer) {
        guard let out = AVAudioPCMBuffer(pcmFormat: target,
                                         frameCapacity: AVAudioFrameCount(Double(buffer.frameLength) * target.sampleRate / sourceRate) + 1)
        else { return }
        input = buffer
        supplied = false
        var failure: NSError?
        let status = converter.convert(to: out, error: &failure, withInputFrom: { _, inputStatus in
            self.supply(inputStatus)
        })
        input = nil
        guard status != .error, failure == nil, out.frameLength > 0, let channel = out.int16ChannelData?[0] else { return }
        uplink.push(Data(bytes: channel, count: Int(out.frameLength) * MemoryLayout<Int16>.size))
    }

    private func supply(_ status: UnsafeMutablePointer<AVAudioConverterInputStatus>) -> AVAudioBuffer? {
        guard !supplied, let buffer = input else {
            status.pointee = .noDataNow
            return nil
        }
        supplied = true
        status.pointee = .haveData
        return buffer
    }
}
