import AVFoundation
import Foundation

// Sequential all-day recording audio decoding and timeline alignment: reads `seg-NNN.m4a` from frame 0 to 16 kHz mono
// PCM16LE (avoiding AAC random-seek priming drift), aligns each slice to the part's wall-clock origin, clamps to the
// hub's 24-hour audio ceiling, packs strictly contiguous pieces without silence fill, and splits oversized pieces into
// even-byte chunks <= 4 MiB. Always called off the main actor (`Task.detached`).

nonisolated enum RecordingDayAudioDecoder {
    /// Sample rate required by `PUT /api/v1/recordings/{id}/audio` (matches server `AudioRate`).
    static let sampleRate: Int64 = Int64(MeetingAudioClock.rate)
    /// 24-hour audio ceiling in samples (matches server `audioMost = 86400 * 16000`).
    static let maxAudioSamples: Int64 = 86_400 * sampleRate
    /// Target contiguous upload batch size: 60 seconds of 16 kHz mono PCM16LE (~1.83 MiB).
    static let targetBatchBytes: Int = 60 * Int(sampleRate) * 2
    /// Hard client-side per-PUT payload limit: 4 MiB (even bytes, well below server's 10 MiB cap).
    static let maxSliceBytes: Int = 4 * 1024 * 1024
    static let maxSliceSamples: Int = maxSliceBytes / 2

    /// A half-open sample interval `[start, end)` on the part's 16 kHz wall-clock timeline.
    nonisolated struct SampleSpan: Equatable, Sendable {
        var start: Int64
        var end: Int64

        var count: Int64 { max(0, end - start) }
    }

    /// The aligned sub-range of decoded samples from one chunk ready to place on a part's timeline.
    nonisolated struct AlignedRange: Equatable, Sendable {
        var fromSample: Int64
        var trimStart: Int
        var trimEnd: Int

        var sampleCount: Int { max(0, trimEnd - trimStart) }
        var endSample: Int64 { fromSample + Int64(sampleCount) }
    }

    /// One decoded chunk slice aligned to a part's timeline.
    nonisolated struct DecodedPiece: Equatable, Sendable {
        var seq: Int
        var part: Int
        var fromSample: Int64
        var samples: [Int16]

        var endSample: Int64 { fromSample + Int64(samples.count) }
    }

    /// One HTTP PUT body ready to send to `PUT /api/v1/recordings/{part.hubID}/audio?from_sample=N`.
    nonisolated struct UploadBatch: Equatable, Sendable {
        var fromSample: Int64
        var sampleCount: Int
        var data: Data
        /// Source chunk seqs contributing samples to this batch.
        var seqs: [Int]

        var endSample: Int64 { fromSample + Int64(sampleCount) }
    }

    /// Decodes `url` sequentially from frame 0 into 16 kHz mono Int16 samples. Returns nil if the file is missing,
    /// unreadable, empty, or not 16 kHz mono. When `expectedDuration` is finite and positive, trailing AAC encoder
    /// padding beyond `round(expectedDuration * 16000)` samples is trimmed.
    static func decodeSamples(url: URL, expectedDuration: Double? = nil) -> [Int16]? {
        guard let file = try? AVAudioFile(forReading: url) else {
            return nil
        }
        let format = file.processingFormat
        guard format.sampleRate == Double(sampleRate), format.channelCount == 1 else {
            return nil
        }
        let totalLength = file.length
        guard totalLength > 0 else { return nil }
        let step: AVAudioFrameCount = 32_768
        guard let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: step) else { return nil }
        var out: [Int16] = []
        out.reserveCapacity(Int(min(totalLength, Int64(maxSliceSamples))))
        while file.framePosition < totalLength {
            let remaining = totalLength - file.framePosition
            let want = AVAudioFrameCount(min(Int64(step), remaining))
            guard want > 0 else { break }
            buffer.frameLength = 0
            do {
                try file.read(into: buffer, frameCount: want)
            } catch {
                return nil
            }
            let readCount = Int(buffer.frameLength)
            guard readCount > 0 else { break }
            out.append(contentsOf: MeetingPCM.samples(buffer))
            if Int64(out.count) >= maxAudioSamples { break }
        }
        if let expectedDuration, expectedDuration.isFinite, expectedDuration > 0 {
            let expectedSamples = Int((expectedDuration * Double(sampleRate)).rounded())
            if expectedSamples > 0, out.count > expectedSamples {
                out.removeLast(out.count - expectedSamples)
            }
        }
        return out.isEmpty ? nil : out
    }

    /// Computes the sample-aligned placement of `[trimStart, trimEnd)` within a chunk of `totalSamples` samples onto
    /// a part's wall-clock timeline starting at `partStartedAt`, clamping negative offsets on the left and the 24-hour
    /// `maxAudioSamples` ceiling on the right. Returns nil when no valid samples remain.
    static func alignedRange(
        chunkStartedAt: Date,
        partStartedAt: Date,
        totalSamples: Int,
        trimStart: Int = 0,
        trimEnd: Int? = nil
    ) -> AlignedRange? {
        guard totalSamples > 0 else { return nil }
        let clampedStart = max(0, min(trimStart, totalSamples))
        let clampedEnd = max(clampedStart, min(trimEnd ?? totalSamples, totalSamples))
        guard clampedEnd > clampedStart else { return nil }
        let deltaSec = chunkStartedAt.timeIntervalSince(partStartedAt)
        guard deltaSec.isFinite else { return nil }
        let rawOriginSample = Int64((deltaSec * Double(sampleRate)).rounded())
        let rawSegmentStart = rawOriginSample + Int64(clampedStart)
        let leftClip = max(Int64(0), -rawSegmentStart)
        guard leftClip < Int64(clampedEnd - clampedStart) else { return nil }
        let effectiveTrimStart = clampedStart + Int(leftClip)
        let fromSample = max(Int64(0), rawSegmentStart)
        guard fromSample < maxAudioSamples else { return nil }
        let maxAllowed = maxAudioSamples - fromSample
        let effectiveCount = min(Int64(clampedEnd - effectiveTrimStart), maxAllowed)
        guard effectiveCount > 0 else { return nil }
        return AlignedRange(
            fromSample: fromSample,
            trimStart: effectiveTrimStart,
            trimEnd: effectiveTrimStart + Int(effectiveCount)
        )
    }

    /// Encodes `samples` starting at `fromSample` into one or more even-byte PCM16LE slices, each at most `maxBytes`
    /// (clamped to a positive even byte count) and clamped within `maxAudioSamples`.
    static func encodeSlices(
        fromSample: Int64,
        samples: ArraySlice<Int16>,
        seqs: [Int] = [],
        maxBytes: Int = maxSliceBytes
    ) -> [UploadBatch] {
        guard fromSample >= 0, fromSample < maxAudioSamples, !samples.isEmpty else { return [] }
        let safeMaxBytes = max(2, maxBytes & ~1)
        let maxSamplesPerSlice = safeMaxBytes / 2
        let allowedTotal = Int(min(Int64(samples.count), maxAudioSamples - fromSample))
        guard allowedTotal > 0 else { return [] }

        var batches: [UploadBatch] = []
        var offset = 0
        while offset < allowedTotal {
            let count = min(maxSamplesPerSlice, allowedTotal - offset)
            let sliceStart = samples.index(samples.startIndex, offsetBy: offset)
            let sliceEnd = samples.index(sliceStart, offsetBy: count)
            let data = MeetingPCM.data(samples[sliceStart..<sliceEnd])
            batches.append(UploadBatch(
                fromSample: fromSample + Int64(offset),
                sampleCount: count,
                data: data,
                seqs: seqs
            ))
            offset += count
        }
        return batches
    }

    /// Packs ordered decoded pieces of the same part into upload batches:
    /// - Strictly contiguous pieces (0-sample gap, or 1-sample rounding overlap deduplicated) are coalesced up to
    ///   `targetBytes` (60s by default).
    /// - Any gap of 1 or more samples breaks into a separate batch; silence is never filled.
    /// - Oversized pieces are split into <= `maxBytes` even-byte slices.
    static func packBatches(
        _ pieces: [DecodedPiece],
        targetBytes: Int = targetBatchBytes,
        maxBytes: Int = maxSliceBytes
    ) -> [UploadBatch] {
        let safeMaxBytes = max(2, maxBytes & ~1)
        let safeTargetBytes = min(safeMaxBytes, max(2, targetBytes & ~1))
        let maxTargetSamples = safeTargetBytes / 2
        var result: [UploadBatch] = []

        var curStart: Int64?
        var curSamples: [Int16] = []
        var curSeqs: [Int] = []

        func flushCurrent() {
            guard let start = curStart, !curSamples.isEmpty else {
                curStart = nil
                curSamples.removeAll(keepingCapacity: true)
                curSeqs.removeAll(keepingCapacity: true)
                return
            }
            result.append(contentsOf: encodeSlices(
                fromSample: start,
                samples: curSamples[...],
                seqs: curSeqs,
                maxBytes: safeMaxBytes
            ))
            curStart = nil
            curSamples.removeAll(keepingCapacity: true)
            curSeqs.removeAll(keepingCapacity: true)
        }

        for piece in pieces {
            guard piece.fromSample >= 0, piece.fromSample < maxAudioSamples, !piece.samples.isEmpty else { continue }
            let clampedCount = Int(min(Int64(piece.samples.count), maxAudioSamples - piece.fromSample))
            guard clampedCount > 0 else { continue }
            let pieceSamples = piece.samples[0..<clampedCount]

            if let start = curStart {
                let curEnd = start + Int64(curSamples.count)
                let delta = piece.fromSample - curEnd
                let canJoin = (delta == 0 || delta == -1)
                let dropLeading = delta == -1 ? 1 : 0
                let appendCount = pieceSamples.count - dropLeading

                if canJoin, appendCount > 0, curSamples.count + appendCount <= maxTargetSamples {
                    let sliceStart = pieceSamples.index(pieceSamples.startIndex, offsetBy: dropLeading)
                    curSamples.append(contentsOf: pieceSamples[sliceStart..<pieceSamples.endIndex])
                    if curSeqs.last != piece.seq { curSeqs.append(piece.seq) }
                    continue
                }
                flushCurrent()
            }

            if pieceSamples.count > maxTargetSamples {
                result.append(contentsOf: encodeSlices(
                    fromSample: piece.fromSample,
                    samples: pieceSamples,
                    seqs: [piece.seq],
                    maxBytes: safeMaxBytes
                ))
            } else {
                curStart = piece.fromSample
                curSamples.append(contentsOf: pieceSamples)
                curSeqs = [piece.seq]
            }
        }
        flushCurrent()
        return result
    }

    /// Converts server `held: [[startSec, endSec]]` spans into sorted, merged 16 kHz sample spans.
    static func sampleSpans(fromHeldSeconds held: [[Double]]) -> [SampleSpan] {
        var spans: [SampleSpan] = []
        spans.reserveCapacity(held.count)
        for pair in held where pair.count == 2 {
            let s = pair[0], e = pair[1]
            guard s.isFinite, e.isFinite, e > s else { continue }
            let start = max(Int64(0), Int64((s * Double(sampleRate)).rounded()))
            let end = min(maxAudioSamples, Int64((e * Double(sampleRate)).rounded()))
            if end > start {
                spans.append(SampleSpan(start: start, end: end))
            }
        }
        guard !spans.isEmpty else { return [] }
        spans.sort { ($0.start, $0.end) < ($1.start, $1.end) }
        var merged: [SampleSpan] = [spans[0]]
        for span in spans.dropFirst() {
            if span.start <= merged[merged.count - 1].end + 1 {
                merged[merged.count - 1].end = max(merged[merged.count - 1].end, span.end)
            } else {
                merged.append(span)
            }
        }
        return merged
    }

    /// Whether `[fromSample, fromSample + sampleCount)` is completely covered by merged server `held` spans.
    /// Allows 1-sample tolerance at span edges for float64 second-to-sample round-trips on non-trivial ranges.
    static func isCovered(fromSample: Int64, sampleCount: Int, by held: [SampleSpan]) -> Bool {
        guard sampleCount > 0 else { return true }
        let endSample = fromSample + Int64(sampleCount)
        let tolerance: Int64 = sampleCount > 2 ? 1 : 0
        return held.contains { span in
            span.start <= fromSample + tolerance && span.end >= endSample - tolerance
        }
    }
}
