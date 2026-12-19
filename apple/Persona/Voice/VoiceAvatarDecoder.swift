import CoreMedia
import CoreVideo
import Foundation
import os
import VideoToolbox

/// A decoded picture of the avatar, handed from the decoder's queue to the main actor (a pixel buffer is immutable once
/// decoded).
nonisolated struct VoiceAvatarPicture: @unchecked Sendable {
    let buffer: CVPixelBuffer
}

/// What turns the avatar's access units into pictures (`VoiceAvatarDecoder`; the tests' own stands in for it).
nonisolated protocol VoiceAvatarDecoding: AnyObject, Sendable {
    /// Decodes `unit` in order with the ones before it; its picture comes to `onPicture`, on the main actor.
    func decode(_ unit: VoiceAvatarAccessUnit)
    /// Starts again from the next keyframe (a new socket: the hub starts it at one).
    func reset()
}

/// The avatar's video (#29298, docs/assistant/voice.md 5.13): H.264 access units in Annex-B, decoded in order on
/// a queue of its own by VideoToolbox (in hardware where there is one) into IOSurface-backed pixel buffers the display
/// layer takes without a copy. The avatar sends a keyframe rarely (only at its start and when asked), so a decoder that
/// starts, loses a frame to an error or is reset drops everything until the next keyframe (the hub starts every socket
/// and every run at one), decoded on a new session after an error, and the call screen shows the assistant's own
/// picture meanwhile. The parameter sets come before each
/// keyframe; new ones make a new session.
nonisolated final class VoiceAvatarDecoder: VoiceAvatarDecoding, @unchecked Sendable {
    nonisolated static let log = Logger(subsystem: "persona", category: "voice")

    private let queue = DispatchQueue(label: "persona.voice.avatar.decode", qos: .userInitiated)
    private let onPicture: @MainActor @Sendable (VoiceMediaStamp, VoiceAvatarPicture) -> Void
    // On `queue` only:
    private var format: CMVideoFormatDescription?
    private var sets: (sps: Data, pps: Data)?
    private var session: VTDecompressionSession?
    private var waitingForKey = true
    private var failures = 0

    init(onPicture: @escaping @MainActor @Sendable (VoiceMediaStamp, VoiceAvatarPicture) -> Void) {
        self.onPicture = onPicture
    }

    deinit {
        if let session { VTDecompressionSessionInvalidate(session) }
    }

    func decode(_ unit: VoiceAvatarAccessUnit) {
        queue.async { [self] in
            guard let picture = decodeNow(unit) else { return }
            let onPicture = onPicture, stamp = unit.stamp
            DispatchQueue.main.async { MainActor.assumeIsolated { onPicture(stamp, picture) } }
        }
    }

    func reset() {
        queue.async { [self] in waitingForKey = true }
    }

    private func decodeNow(_ unit: VoiceAvatarAccessUnit) -> VoiceAvatarPicture? {
        let units = VoiceH264.units(unit.annexB)
        if let found = VoiceH264.parameterSets(units), found.sps != sets?.sps || found.pps != sets?.pps {
            do {
                format = try Self.description(sps: found.sps, pps: found.pps)
                sets = found
                invalidate()
            } catch {
                Self.log.error("voice: the avatar's parameter sets would not make a format (\(String(describing: error), privacy: .public))")
                waitingForKey = true
                return nil
            }
        }
        if waitingForKey {
            guard format != nil, VoiceH264.hasIDR(units) else { return nil }
            waitingForKey = false
        }
        guard let format else { return nil }
        do {
            let sample = try Self.sample(VoiceH264.avcc(units), format: format)
            do {
                return try decode(sample, format: format)
            } catch VTFailure.decode(kVTInvalidSessionErr) {
                // iOS invalidates a session when the app goes to the background: once more on a new one.
                invalidate()
                return try decode(sample, format: format)
            }
        } catch {
            failures += 1
            waitingForKey = true
            // A session that failed may fail every frame after it, keyframes too: the next keyframe starts a new one.
            invalidate()
            if failures % 50 == 1 {
                Self.log.error("voice: an avatar picture would not decode (\(String(describing: error), privacy: .public), \(self.failures, privacy: .public) so far); waiting for a keyframe")
            }
            return nil
        }
    }

    private enum VTFailure: Error {
        case format(OSStatus)
        case decode(OSStatus)
        case noPicture
    }

    private func decode(_ sample: CMSampleBuffer, format: CMVideoFormatDescription) throws -> VoiceAvatarPicture {
        if session == nil { session = try Self.session(format) }
        guard let session else { throw VTFailure.noPicture }
        let out = Output()
        // No asynchronous flag: the handler runs before this returns, on this queue.
        let status = VTDecompressionSessionDecodeFrame(session, sampleBuffer: sample, flags: [], infoFlagsOut: nil) { s, _, image, _, _ in
            out.set(s, image)
        }
        let (decoded, image) = out.get()
        guard status == noErr else { throw VTFailure.decode(status) }
        guard decoded == noErr else { throw VTFailure.decode(decoded) }
        guard let image else { throw VTFailure.noPicture }
        return VoiceAvatarPicture(buffer: image)
    }

    private func invalidate() {
        if let session { VTDecompressionSessionInvalidate(session) }
        session = nil
    }

    /// What the decode handler gave back (it is called on this thread, before the call returns).
    private final class Output: @unchecked Sendable {
        private let lock = NSLock()
        private var status: OSStatus = noErr
        private var image: CVImageBuffer?
        func set(_ s: OSStatus, _ i: CVImageBuffer?) { lock.withLock { status = s; image = i } }
        func get() -> (OSStatus, CVImageBuffer?) { lock.withLock { (status, image) } }
    }

    private static func session(_ format: CMVideoFormatDescription) throws -> VTDecompressionSession {
        // IOSurface-backed, so the display layer takes the picture without a copy.
        let attrs = [kCVPixelBufferIOSurfacePropertiesKey as String: [String: Any]()] as CFDictionary
        var s: VTDecompressionSession?
        let status = VTDecompressionSessionCreate(allocator: nil, formatDescription: format, decoderSpecification: nil,
                                                  imageBufferAttributes: attrs, outputCallback: nil, decompressionSessionOut: &s)
        guard status == noErr, let s else { throw VTFailure.decode(status) }
        VTSessionSetProperty(s, key: kVTDecompressionPropertyKey_RealTime, value: kCFBooleanTrue)
        return s
    }

    /// The format for H.264's sequence and picture parameter sets, with 4-byte NAL lengths (`VoiceH264.avcc`).
    static func description(sps: Data, pps: Data) throws -> CMVideoFormatDescription {
        guard !sps.isEmpty, !pps.isEmpty else { throw VTFailure.format(kCMFormatDescriptionError_InvalidParameter) }
        var out: CMFormatDescription?
        let status = sps.withUnsafeBytes { s in
            pps.withUnsafeBytes { p in
                let pointers = [s.bindMemory(to: UInt8.self).baseAddress!, p.bindMemory(to: UInt8.self).baseAddress!]
                let sizes = [sps.count, pps.count]
                return CMVideoFormatDescriptionCreateFromH264ParameterSets(
                    allocator: nil, parameterSetCount: 2, parameterSetPointers: pointers, parameterSetSizes: sizes,
                    nalUnitHeaderLength: 4, formatDescriptionOut: &out)
            }
        }
        guard status == noErr, let out else { throw VTFailure.format(status) }
        return out
    }

    /// One sample of `bytes` (AVCC) in `format`, untimed: the schedule says when it shows.
    static func sample(_ bytes: Data, format: CMVideoFormatDescription) throws -> CMSampleBuffer {
        guard !bytes.isEmpty else { throw VTFailure.noPicture }
        var block: CMBlockBuffer?
        var status = CMBlockBufferCreateWithMemoryBlock(allocator: nil, memoryBlock: nil, blockLength: bytes.count,
                                                        blockAllocator: nil, customBlockSource: nil, offsetToData: 0,
                                                        dataLength: bytes.count, flags: kCMBlockBufferAssureMemoryNowFlag,
                                                        blockBufferOut: &block)
        guard status == noErr, let block else { throw VTFailure.decode(status) }
        status = bytes.withUnsafeBytes { CMBlockBufferReplaceDataBytes(with: $0.baseAddress!, blockBuffer: block,
                                                                       offsetIntoDestination: 0, dataLength: bytes.count) }
        guard status == noErr else { throw VTFailure.decode(status) }
        var sample: CMSampleBuffer?
        var size = bytes.count
        status = CMSampleBufferCreateReady(allocator: nil, dataBuffer: block, formatDescription: format, sampleCount: 1,
                                          sampleTimingEntryCount: 0, sampleTimingArray: nil, sampleSizeEntryCount: 1,
                                          sampleSizeArray: &size, sampleBufferOut: &sample)
        guard status == noErr, let sample else { throw VTFailure.decode(status) }
        return sample
    }

    /// A decoded picture as a sample the display layer shows at once (the schedule already said when).
    static func displaySample(_ picture: VoiceAvatarPicture) -> CMSampleBuffer? {
        var format: CMVideoFormatDescription?
        guard CMVideoFormatDescriptionCreateForImageBuffer(allocator: nil, imageBuffer: picture.buffer, formatDescriptionOut: &format) == noErr,
              let format else { return nil }
        var timing = CMSampleTimingInfo(duration: .invalid, presentationTimeStamp: CMClockGetTime(CMClockGetHostTimeClock()),
                                        decodeTimeStamp: .invalid)
        var sample: CMSampleBuffer?
        guard CMSampleBufferCreateReadyWithImageBuffer(allocator: nil, imageBuffer: picture.buffer, formatDescription: format,
                                                       sampleTiming: &timing, sampleBufferOut: &sample) == noErr, let sample else { return nil }
        if let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: true), CFArrayGetCount(attachments) > 0 {
            let dict = unsafeBitCast(CFArrayGetValueAtIndex(attachments, 0), to: CFMutableDictionary.self)
            CFDictionarySetValue(dict, Unmanaged.passUnretained(kCMSampleAttachmentKey_DisplayImmediately).toOpaque(),
                                 Unmanaged.passUnretained(kCFBooleanTrue).toOpaque())
        }
        return sample
    }
}
