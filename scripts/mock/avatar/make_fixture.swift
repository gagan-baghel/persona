// Makes scripts/mock/avatar/fixture.bin, the mock hub's talking-head avatar (#29298, docs/assistant/voice.md "5.13
// Avatar"): an abstract placeholder drawn here (a disc with three bars, no face), encoded the way the measured avatar sends it (H.264 constrained
// baseline, no frame reordering, 25 pictures a second), and a made-up voice (a hum in syllables) encoded to Opus (48 kHz,
// mono, 20 ms packets). Two picture loops, each starting with a keyframe so the mock can switch between them at any
// loop start: `idle` (1 s, teal, breathing, its bars low) and `speech` (3 s, orange, its bars rising
// with the voice), and the voice for the speech loop. make_fixture.sh builds and runs it; it is how to make the
// fixture again.
//
// fixture.bin: "PAVF", version 1, then records of [kind 1B: I idle picture, S speech picture, A voice packet]
// [flags 1B: bit 0 keyframe][index 2B][length 4B][payload], big-endian. A picture's payload is its access unit in
// Annex-B, the parameter sets before each keyframe; a voice packet's is one Opus packet.
import AVFoundation
import CoreGraphics
import CoreMedia
import Foundation
import VideoToolbox

@main
struct MakeFixture {
    static let side = 192, fps = 25
    static let idleFrames = 25, speechFrames = 75
    static let speechSeconds = 3.0

    static func main() throws {
        let out = URL(fileURLWithPath: CommandLine.arguments[1])
        var data = Data("PAVF".utf8)
        data.append(1)
        let idle = try encode(frames: idleFrames, speaking: false)
        let speech = try encode(frames: speechFrames, speaking: true)
        let voice = try opus()
        for (i, f) in idle.enumerated() { data.append(record("I", key: f.key, index: i, f.bytes)) }
        for (i, f) in speech.enumerated() { data.append(record("S", key: f.key, index: i, f.bytes)) }
        for (i, p) in voice.enumerated() { data.append(record("A", key: false, index: i, p)) }
        try data.write(to: out)
        let keys = (idle + speech).filter(\.key).count
        print("\(out.lastPathComponent): \(idle.count) idle and \(speech.count) speech pictures (\(keys) keyframes), \(voice.count) voice packets, \(data.count) bytes")
    }

    static func record(_ kind: Character, key: Bool, index: Int, _ payload: Data) -> Data {
        var d = Data([kind.asciiValue!, key ? 1 : 0, UInt8(index >> 8), UInt8(index & 0xFF)])
        let n = UInt32(payload.count)
        d.append(contentsOf: [UInt8(n >> 24), UInt8(n >> 16 & 0xFF), UInt8(n >> 8 & 0xFF), UInt8(n & 0xFF)])
        d.append(payload)
        return d
    }

    /// How open the mouth is at `t` seconds into the speech loop: four syllables a second, a breath every second.
    static func voice(_ t: Double) -> Double {
        let inSecond = t.truncatingRemainder(dividingBy: 1)
        guard inSecond < 0.8 else { return 0 }
        return max(0, sin(inSecond / 0.8 * 4 * .pi))
    }

    final class Sink: @unchecked Sendable {
        var frames: [(key: Bool, bytes: Data)] = []
        var failed: OSStatus = noErr
    }

    static func encode(frames: Int, speaking: Bool) throws -> [(key: Bool, bytes: Data)] {
        var made: VTCompressionSession?
        guard VTCompressionSessionCreate(allocator: nil, width: Int32(side), height: Int32(side), codecType: kCMVideoCodecType_H264,
                                         encoderSpecification: nil, imageBufferAttributes: nil, compressedDataAllocator: nil,
                                         outputCallback: nil, refcon: nil, compressionSessionOut: &made) == noErr,
              let session = made else { throw NSError(domain: "make_fixture", code: 1) }
        let sink = Sink()
        VTSessionSetProperty(session, key: kVTCompressionPropertyKey_ProfileLevel, value: kVTProfileLevel_H264_ConstrainedBaseline_AutoLevel)
        VTSessionSetProperty(session, key: kVTCompressionPropertyKey_AllowFrameReordering, value: kCFBooleanFalse)
        VTSessionSetProperty(session, key: kVTCompressionPropertyKey_AverageBitRate, value: 160_000 as CFNumber)
        VTSessionSetProperty(session, key: kVTCompressionPropertyKey_MaxKeyFrameInterval, value: frames as CFNumber)
        VTSessionSetProperty(session, key: kVTCompressionPropertyKey_ExpectedFrameRate, value: fps as CFNumber)
        for i in 0 ..< frames {
            let pb = try picture(i, speaking: speaking)
            let t = CMTime(value: CMTimeValue(i), timescale: CMTimeScale(fps))
            VTCompressionSessionEncodeFrame(session, imageBuffer: pb, presentationTimeStamp: t, duration: .invalid,
                                            frameProperties: nil, infoFlagsOut: nil) { status, _, sample in
                guard status == noErr, let sample else { sink.failed = status; return }
                take(sample, into: sink)
            }
        }
        VTCompressionSessionCompleteFrames(session, untilPresentationTimeStamp: .invalid)
        VTCompressionSessionInvalidate(session)
        guard sink.failed == noErr, sink.frames.count == frames, sink.frames.first?.key == true else {
            throw NSError(domain: "make_fixture", code: 2, userInfo: [NSLocalizedDescriptionKey: "encoder failed \(sink.failed)"])
        }
        return sink.frames
    }

    /// The sample as an Annex-B access unit: start codes instead of the 4-byte lengths, the parameter sets first on a keyframe.
    static func take(_ sample: CMSampleBuffer, into sink: Sink) {
        let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: false) as? [[CFString: Any]]
        let key = !((attachments?.first?[kCMSampleAttachmentKey_NotSync] as? Bool) ?? false)
        let start = Data([0, 0, 0, 1])
        var unit = Data()
        if key, let format = CMSampleBufferGetFormatDescription(sample) {
            var count = 0
            CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, parameterSetIndex: 0, parameterSetPointerOut: nil,
                                                               parameterSetSizeOut: nil, parameterSetCountOut: &count, nalUnitHeaderLengthOut: nil)
            for i in 0 ..< count {
                var p: UnsafePointer<UInt8>?
                var n = 0
                CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, parameterSetIndex: i, parameterSetPointerOut: &p,
                                                                   parameterSetSizeOut: &n, parameterSetCountOut: nil, nalUnitHeaderLengthOut: nil)
                if let p { unit.append(start); unit.append(Data(bytes: p, count: n)) }
            }
        }
        guard let block = CMSampleBufferGetDataBuffer(sample) else { return }
        var length = 0
        var pointer: UnsafeMutablePointer<Int8>?
        CMBlockBufferGetDataPointer(block, atOffset: 0, lengthAtOffsetOut: nil, totalLengthOut: &length, dataPointerOut: &pointer)
        guard let pointer else { return }
        let bytes = Data(bytes: pointer, count: length)
        var at = 0
        while at + 4 <= bytes.count {
            let n = Int(bytes[at]) << 24 | Int(bytes[at + 1]) << 16 | Int(bytes[at + 2]) << 8 | Int(bytes[at + 3])
            guard n > 0, at + 4 + n <= bytes.count else { break }
            unit.append(start)
            unit.append(bytes[(at + 4) ..< (at + 4 + n)])
            at += 4 + n
        }
        sink.frames.append((key, unit))
    }

    /// An abstract placeholder on a flat ground (#30533: shapes only, never a face): a pale disc with three bars in it,
    /// teal and breathing while idle, orange with its bars following the voice while it speaks, so a screenshot tells
    /// the two apart at a glance.
    static func picture(_ i: Int, speaking: Bool) throws -> CVPixelBuffer {
        var pb: CVPixelBuffer?
        CVPixelBufferCreate(nil, side, side, kCVPixelFormatType_32BGRA,
                            [kCVPixelBufferIOSurfacePropertiesKey as String: [String: Any]()] as CFDictionary, &pb)
        guard let pb else { throw NSError(domain: "make_fixture", code: 3) }
        CVPixelBufferLockBaseAddress(pb, [])
        defer { CVPixelBufferUnlockBaseAddress(pb, []) }
        let ctx = CGContext(data: CVPixelBufferGetBaseAddress(pb), width: side, height: side, bitsPerComponent: 8,
                            bytesPerRow: CVPixelBufferGetBytesPerRow(pb), space: CGColorSpaceCreateDeviceRGB(),
                            bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue)!
        let s = CGFloat(side)
        let t = Double(i) / Double(fps)
        ctx.setFillColor(speaking ? CGColor(red: 0.94, green: 0.47, blue: 0.08, alpha: 1) : CGColor(red: 0.0, green: 0.59, blue: 0.63, alpha: 1))
        ctx.fill(CGRect(x: 0, y: 0, width: s, height: s))
        let breath = speaking ? 0 : 0.02 * sin(t * 2 * .pi)
        let r = s * (0.3 + breath)
        ctx.setFillColor(CGColor(gray: 0.97, alpha: 1))
        ctx.fillEllipse(in: CGRect(x: s / 2 - r, y: s / 2 - r, width: 2 * r, height: 2 * r))
        ctx.setFillColor(CGColor(gray: 0.15, alpha: 1))
        let open = speaking ? voice(t) : 0
        for (n, dx) in [-0.09, 0.0, 0.09].enumerated() {
            let height = s * (0.05 + 0.16 * open * (n == 1 ? 1 : 0.6))
            ctx.fill(CGRect(x: s * (0.5 + dx) - s * 0.025, y: s * 0.42, width: s * 0.05, height: height))
        }
        return pb
    }

    /// The speech loop's voice: a 200 Hz hum swelling with each syllable, as Opus packets.
    static func opus() throws -> [Data] {
        let rate = 48000.0
        guard let pcm = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: rate, channels: 1, interleaved: false) else {
            throw NSError(domain: "make_fixture", code: 4)
        }
        var description = AudioStreamBasicDescription(mSampleRate: rate, mFormatID: kAudioFormatOpus, mFormatFlags: 0, mBytesPerPacket: 0,
                                                      mFramesPerPacket: 960, mBytesPerFrame: 0, mChannelsPerFrame: 1, mBitsPerChannel: 0,
                                                      mReserved: 0)
        guard let opus = AVAudioFormat(streamDescription: &description), let encoder = AVAudioConverter(from: pcm, to: opus) else {
            throw NSError(domain: "make_fixture", code: 5)
        }
        encoder.bitRate = 24000
        let frames = AVAudioFrameCount(rate * speechSeconds)
        guard let source = AVAudioPCMBuffer(pcmFormat: pcm, frameCapacity: frames) else { throw NSError(domain: "make_fixture", code: 6) }
        source.frameLength = frames
        for n in 0 ..< Int(frames) {
            let t = Double(n) / rate
            source.floatChannelData![0][n] = Float(0.35 * voice(t) * sin(2 * .pi * 200 * t))
        }
        var packets: [Data] = []
        var fed = false
        while true {
            let out = AVAudioCompressedBuffer(format: opus, packetCapacity: 16, maximumPacketSize: max(encoder.maximumOutputPacketSize, 1500))
            var failure: NSError?
            let status = encoder.convert(to: out, error: &failure) { _, state in
                if fed { state.pointee = .endOfStream; return nil }
                fed = true
                state.pointee = .haveData
                return source
            }
            if let descriptions = out.packetDescriptions {
                for p in 0 ..< Int(out.packetCount) {
                    let d = descriptions[p]
                    packets.append(Data(bytes: out.data.advanced(by: Int(d.mStartOffset)), count: Int(d.mDataByteSize)))
                }
            }
            if status == .error { throw failure ?? NSError(domain: "make_fixture", code: 7) }
            if status == .endOfStream || out.packetCount == 0 { break }
        }
        return Array(packets.prefix(Int(speechSeconds * 50)))
    }
}
