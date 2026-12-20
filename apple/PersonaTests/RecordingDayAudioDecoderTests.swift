import AVFoundation
import Foundation
import Testing
@testable import Persona

/// All-day recording audio decoding tests: sequential 16 kHz mono AAC -> PCM16LE decoding without priming drift,
/// <= 4 MiB even-byte slicing, 24-hour `audioMost` clamping, gap preservation without silence fill, and `held` span
/// coverage reconciliation.
struct RecordingDayAudioDecoderTests {
    private let anchor = Date(timeIntervalSince1970: 1_800_000_000)

    /// Writes a 16 kHz mono AAC `.m4a` using the same writer parameters and `RecordingM4A.compact` used on Apple Watch,
    /// placing a short 2 ms burst centered at `pulseSample`.
    private func writeCompactedAAC(
        in dir: URL,
        durationSeconds: Double,
        pulseSample: Int
    ) throws -> URL {
        let format = try #require(AVAudioFormat(
            commonFormat: .pcmFormatFloat32,
            sampleRate: RecordingAudioSpec.sampleRate,
            channels: 1,
            interleaved: false
        ))
        let totalFrames = Int((durationSeconds * RecordingAudioSpec.sampleRate).rounded())
        let buffer = try #require(AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(totalFrames)))
        buffer.frameLength = AVAudioFrameCount(totalFrames)
        let samples = try #require(buffer.floatChannelData?[0])
        samples.update(repeating: 0, count: totalFrames)
        let halfWidth = 32
        let start = max(0, pulseSample - halfWidth)
        let end = min(totalFrames, pulseSample + halfWidth)
        for i in start..<end {
            // Symmetric Hann-windowed 1 kHz burst centered exactly at `pulseSample`.
            let offset = Double(i - pulseSample)
            let window = 0.5 * (1.0 + cos(.pi * offset / Double(halfWidth)))
            let carrier = cos(offset * 2.0 * .pi * 1000.0 / RecordingAudioSpec.sampleRate)
            samples[i] = Float(0.85 * window * carrier)
        }

        let writer = RecordingSegmentWriter(directory: dir)
        writer.segmentLength = durationSeconds + 5
        writer.cutsAtGaps = true
        writer.compactsFiles = true
        writer.append(buffer, startedAt: anchor)
        let first = try #require(writer.stop())
        return first.url
    }

    @Test func compactedAACDecodesSequentiallyWithoutPrimingDrift() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("day-audio-dec-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)

        let duration = 10.0
        let pulseSample = 40_000 // exact 2.500 s
        let url = try writeCompactedAAC(in: dir, durationSeconds: duration, pulseSample: pulseSample)

        let decoded = try #require(RecordingDayAudioDecoder.decodeSamples(url: url, expectedDuration: duration))
        let expectedSamples = Int(duration * Double(RecordingDayAudioDecoder.sampleRate))
        // Trimmed to at most expectedSamples and close to full length.
        #expect(decoded.count <= expectedSamples)
        #expect(abs(decoded.count - expectedSamples) <= 1024)

        // Locate energy peak and centroid to verify AAC priming offset <= 16 samples (1 ms).
        var peakIndex = 0
        var peakMag = 0
        for (i, s) in decoded.enumerated() {
            let mag = abs(Int(s))
            if mag > peakMag {
                peakMag = mag
                peakIndex = i
            }
        }
        #expect(peakMag > 4000, "decoded burst must remain strongly audible")
        let windowStart = max(0, peakIndex - 64)
        let windowEnd = min(decoded.count, peakIndex + 64)
        var weightedSum = 0.0
        var energySum = 0.0
        for i in windowStart..<windowEnd {
            let energy = Double(decoded[i]) * Double(decoded[i])
            weightedSum += Double(i) * energy
            energySum += energy
        }
        let centroid = energySum > 0 ? (weightedSum / energySum).rounded() : Double(peakIndex)
        let drift = abs(Int(centroid) - pulseSample)
        #expect(drift <= 16, "AAC priming drift \(drift) samples (peak=\(peakIndex), centroid=\(centroid)) exceeded 1 ms (16 samples)")

        // Verify little-endian PCM16 encoding via encodeSlices.
        let samplePair: [Int16] = [0x1234, -0x0102]
        let slices = RecordingDayAudioDecoder.encodeSlices(fromSample: 0, samples: samplePair[...])
        #expect(slices.count == 1)
        #expect(slices[0].data == Data([0x34, 0x12, 0xFE, 0xFE]))
    }

    @Test func invalidOrWrongFormatFilesReturnNil() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("day-audio-bad-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)

        // Missing file.
        #expect(RecordingDayAudioDecoder.decodeSamples(url: dir.appendingPathComponent("missing.m4a")) == nil)

        // Corrupt bytes.
        let corrupt = dir.appendingPathComponent("corrupt.m4a")
        try Data("not-an-audio-file".utf8).write(to: corrupt)
        #expect(RecordingDayAudioDecoder.decodeSamples(url: corrupt) == nil)

        // Stereo 44.1 kHz file must be rejected.
        let stereoURL = dir.appendingPathComponent("stereo.caf")
        let stereoFormat = try #require(AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: 44_100, channels: 2, interleaved: false))
        let stereoFile = try AVAudioFile(forWriting: stereoURL, settings: stereoFormat.settings, commonFormat: .pcmFormatFloat32, interleaved: false)
        let buf = try #require(AVAudioPCMBuffer(pcmFormat: stereoFormat, frameCapacity: 1024))
        buf.frameLength = 1024
        try stereoFile.write(from: buf)
        #expect(RecordingDayAudioDecoder.decodeSamples(url: stereoURL) == nil)
    }

    @Test func oversizedSliceSplitsIntoEvenByteChunksUpToFourMiB() {
        // 3,000,000 samples = 6,000,000 bytes (> 4 MiB).
        let total = 3_000_000
        let samples = Array(repeating: Int16(1234), count: total)
        let startSample: Int64 = 160_000

        let batches = RecordingDayAudioDecoder.encodeSlices(
            fromSample: startSample,
            samples: samples[...],
            seqs: [7]
        )
        #expect(batches.count == 2)
        #expect(batches[0].fromSample == startSample)
        #expect(batches[0].data.count == RecordingDayAudioDecoder.maxSliceBytes)
        #expect(batches[0].data.count % 2 == 0)
        #expect(batches[1].fromSample == batches[0].endSample)
        #expect(batches[1].data.count <= RecordingDayAudioDecoder.maxSliceBytes)
        #expect(batches[1].data.count % 2 == 0)
        #expect(batches.reduce(0) { $0 + $1.sampleCount } == total)
        #expect(batches.allSatisfy { $0.seqs == [7] })
    }

    @Test func alignedRangeClampsAt24HourCeilingAndNegativeOrigin() {
        let rate = Double(RecordingDayAudioDecoder.sampleRate)
        let tenSec = Int(10 * rate) // 160,000 samples

        // Crosses 24h ceiling: starts at 86,395 s, 10 s chunk -> clamped to 5 s (80,000 samples).
        let nearEnd = RecordingDayAudioDecoder.alignedRange(
            chunkStartedAt: anchor.addingTimeInterval(86_395),
            partStartedAt: anchor,
            totalSamples: tenSec
        )
        #expect(nearEnd == RecordingDayAudioDecoder.AlignedRange(
            fromSample: 86_395 * RecordingDayAudioDecoder.sampleRate,
            trimStart: 0,
            trimEnd: 80_000
        ))
        #expect(nearEnd?.endSample == RecordingDayAudioDecoder.maxAudioSamples)

        // Entirely past 24h ceiling -> nil.
        let pastEnd = RecordingDayAudioDecoder.alignedRange(
            chunkStartedAt: anchor.addingTimeInterval(86_400),
            partStartedAt: anchor,
            totalSamples: tenSec
        )
        #expect(pastEnd == nil)

        // Negative delta (-1.5 s) trims leading 24,000 samples and anchors at fromSample = 0.
        let negative = RecordingDayAudioDecoder.alignedRange(
            chunkStartedAt: anchor.addingTimeInterval(-1.5),
            partStartedAt: anchor,
            totalSamples: tenSec
        )
        #expect(negative == RecordingDayAudioDecoder.AlignedRange(
            fromSample: 0,
            trimStart: 24_000,
            trimEnd: tenSec
        ))
    }

    @Test func packBatchesCoalescesContiguousAndBreaksAtAnyGapWithoutSilenceFill() {
        let a = RecordingDayAudioDecoder.DecodedPiece(seq: 0, part: 1, fromSample: 0, samples: [1, 2, 3, 4])
        // Strictly contiguous.
        let b = RecordingDayAudioDecoder.DecodedPiece(seq: 1, part: 1, fromSample: 4, samples: [5, 6, 7, 8])
        // 1-sample rounding overlap deduplicated.
        let c = RecordingDayAudioDecoder.DecodedPiece(seq: 2, part: 1, fromSample: 7, samples: [8, 9, 10])
        // 10-sample gap (pause / erased / skipped): must start a new batch without inserting zeros.
        let d = RecordingDayAudioDecoder.DecodedPiece(seq: 4, part: 1, fromSample: 20, samples: [11, 12])

        let batches = RecordingDayAudioDecoder.packBatches([a, b, c, d])
        #expect(batches.count == 2)
        #expect(batches[0].fromSample == 0)
        #expect(batches[0].sampleCount == 10)
        #expect(batches[0].seqs == [0, 1, 2])
        #expect(batches[1].fromSample == 20)
        #expect(batches[1].sampleCount == 2)
        #expect(batches[1].seqs == [4])
    }

    @Test func heldSpanReconciliationMergesAndChecksCoverage() {
        let spans = RecordingDayAudioDecoder.sampleSpans(fromHeldSeconds: [
            [10.0, 20.0],
            [0.0, 10.0],
            [30.0, 40.0],
        ])
        #expect(spans.count == 2)
        #expect(spans[0] == RecordingDayAudioDecoder.SampleSpan(start: 0, end: 320_000))
        #expect(spans[1] == RecordingDayAudioDecoder.SampleSpan(start: 480_000, end: 640_000))
        #expect(RecordingDayAudioDecoder.isCovered(fromSample: 0, sampleCount: 160_000, by: spans))
        #expect(RecordingDayAudioDecoder.isCovered(fromSample: 160_000, sampleCount: 160_000, by: spans))
        #expect(!RecordingDayAudioDecoder.isCovered(fromSample: 320_000, sampleCount: 160_000, by: spans))
    }
}
