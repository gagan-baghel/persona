import AVFoundation
import CoreMedia
import Darwin
import Foundation
import Speech

// On-device meeting transcription helper for macOS desktop.
//
// Communicates over stdio using newline-delimited JSON events:
//   stdout:
//     {"type":"ready"}
//     {"type":"level","rms":0.42}
//     {"type":"interim","start":1.2,"end":3.4,"text":"..."}
//     {"type":"line","start":0.0,"end":4.5,"text":"..."}
//     {"type":"error","code":"not-allowed|speech-denied|audio-capture|model-unavailable|unavailable|failed","message":"..."}
//     {"type":"ended"}
//   stdin:
//     begin [<locale>]
//     file <path> [<locale>]
//     pause
//     resume
//     stop
//     cancel
//     endOfInput
//
// CLI shorthands (for direct testing):
//   --file <path> [--lang <locale>]
//   --mic [--lang <locale>]
//
// Audio never leaves the machine: on macOS 26+ this uses Apple's on-device SpeechAnalyzer
// (SpeechTranscriber preferred, DictationTranscriber fallback) with per-token audioTimeRange;
// on macOS 15 or when SpeechAnalyzer has no model for the locale, it falls back to
// SFSpeechRecognizer with requiresOnDeviceRecognition = true.

private enum Emitter {
    private static let lock = NSLock()

    static func emit(_ payload: [String: Any]) {
        lock.lock()
        defer { lock.unlock() }
        guard let data = try? JSONSerialization.data(withJSONObject: payload),
              let line = String(data: data, encoding: .utf8) else { return }
        print(line)
        fflush(stdout)
    }

    static func ready() {
        emit(["type": "ready"])
    }

    static func level(_ rms: Double) {
        emit(["type": "level", "rms": max(0.0, min(1.0, rms))])
    }

    static func interim(start: Double, end: Double, text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let s = max(0.0, start.isFinite ? start : 0.0)
        let e = max(s, end.isFinite ? end : s)
        emit(["type": "interim", "start": roundTime(s), "end": roundTime(e), "text": trimmed])
    }

    static func line(start: Double, end: Double, text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let s = max(0.0, start.isFinite ? start : 0.0)
        let e = max(s, end.isFinite ? end : s)
        emit(["type": "line", "start": roundTime(s), "end": roundTime(e), "text": trimmed])
    }

    static func error(_ code: String, message: String? = nil) {
        var payload: [String: Any] = ["type": "error", "code": code]
        if let message, !message.isEmpty { payload["message"] = message }
        emit(payload)
    }

    static func ended() {
        emit(["type": "ended"])
    }

    private static func roundTime(_ seconds: Double) -> Double {
        (seconds * 1000.0).rounded() / 1000.0
    }
}

private struct TimedToken: Sendable {
    var text: String
    var start: Double
    var end: Double
}

private struct Sentence: Sendable {
    var start: Double
    var end: Double
    var text: String
}

/// Groups timed tokens into sentences using the same rules as iOS RecordingSpeech.swift:
/// flush on terminal punctuation, pause > 1.5 s, or length > 320 characters.
private enum SentenceBuilder {
    private static let terminators: Set<Character> = [".", "?", "!", "。", "？", "！", "…", "؟", "।"]

    static func build(_ tokens: [TimedToken]) -> [Sentence] {
        var out: [Sentence] = []
        var text = ""
        var start = 0.0
        var end = 0.0

        func flush() {
            let cleaned = text.trimmingCharacters(in: .whitespacesAndNewlines)
            if !cleaned.isEmpty {
                out.append(Sentence(start: max(0.0, start), end: max(max(0.0, start), end), text: cleaned))
            }
            text = ""
        }

        for token in tokens {
            if !text.isEmpty, token.start - end > 1.5 { flush() }
            if text.isEmpty { start = token.start }
            text += token.text
            end = max(end, token.end)
            let trimmed = token.text.trimmingCharacters(in: .whitespaces)
            if let last = trimmed.last, terminators.contains(last) {
                flush()
            } else if text.count > 320 {
                flush()
            }
        }
        flush()
        return out
    }
}

private func normalizeLocaleIdentifier(_ raw: String?) -> String {
    let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty { return "zh-CN" }
    let lowered = trimmed.lowercased()
    if lowered == "zh" || lowered.hasPrefix("zh-hans") || lowered == "zh_cn" { return "zh-CN" }
    if lowered.hasPrefix("zh-hant") || lowered == "zh_tw" { return "zh-TW" }
    return trimmed
}

private func sameLanguageAndScript(_ a: Locale, _ b: Locale) -> Bool {
    guard let code = a.language.languageCode, code == b.language.languageCode else { return false }
    return a.language.script == b.language.script
}

private func parseFileCommand(_ rest: String) -> (path: String, locale: String) {
    let trimmed = rest.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return ("", "zh-CN") }
    if FileManager.default.fileExists(atPath: trimmed) {
        return (trimmed, "zh-CN")
    }
    if let lastSpace = trimmed.lastIndex(of: " ") {
        let candidatePath = String(trimmed[..<lastSpace]).trimmingCharacters(in: .whitespaces)
        let candidateLocale = String(trimmed[trimmed.index(after: lastSpace)...]).trimmingCharacters(in: .whitespaces)
        if !candidatePath.isEmpty, !candidateLocale.isEmpty, candidateLocale.count <= 20, !candidateLocale.contains("/") {
            return (candidatePath, normalizeLocaleIdentifier(candidateLocale))
        }
    }
    return (trimmed, "zh-CN")
}

private func rmsLevel(from buffer: AVAudioPCMBuffer) -> Double {
    guard let samples = buffer.floatChannelData?[0], buffer.frameLength > 0 else { return 0.0 }
    var sum: Float = 0
    let count = Int(buffer.frameLength)
    for i in 0..<count {
        let s = samples[i]
        sum += s * s
    }
    let rms = sqrt(sum / Float(max(1, count)))
    let db = 20.0 * log10(Double(max(rms, 0.000001)))
    return max(0.0, min(1.0, (db + 50.0) / 36.0))
}

// MARK: - macOS 26+ SpeechAnalyzer engine

@available(macOS 26.0, *)
private enum AnalyzerChoice {
    case speech(Locale)
    case dictation(Locale)

    static func pick(for wanted: Locale) async -> AnalyzerChoice? {
        if SpeechTranscriber.isAvailable,
           let loc = await SpeechTranscriber.supportedLocale(equivalentTo: wanted),
           sameLanguageAndScript(loc, wanted) {
            let probe = SpeechTranscriber(locale: loc, transcriptionOptions: [], reportingOptions: [], attributeOptions: [.audioTimeRange])
            if await AssetInventory.status(forModules: [probe]) != .unsupported {
                return .speech(loc)
            }
        }
        if let loc = await DictationTranscriber.supportedLocale(equivalentTo: wanted),
           sameLanguageAndScript(loc, wanted) {
            let probe = DictationTranscriber(locale: loc, contentHints: [], transcriptionOptions: [.punctuation], reportingOptions: [], attributeOptions: [.audioTimeRange])
            if await AssetInventory.status(forModules: [probe]) != .unsupported {
                return .dictation(loc)
            }
        }
        return nil
    }

    func makeModule() -> any SpeechModule {
        switch self {
        case .speech(let locale):
            return SpeechTranscriber(
                locale: locale,
                transcriptionOptions: [],
                reportingOptions: [.volatileResults],
                attributeOptions: [.audioTimeRange]
            )
        case .dictation(let locale):
            return DictationTranscriber(
                locale: locale,
                contentHints: [],
                transcriptionOptions: [.punctuation],
                reportingOptions: [.volatileResults],
                attributeOptions: [.audioTimeRange]
            )
        }
    }

    /// Downloads the on-device speech assets, bounded so a slow network cannot leave the start screen hanging.
    /// A timeout or failure throws; the mic caller falls back to the legacy on-device SFSpeechRecognizer path.
    static func ensureAssets(_ module: any SpeechModule, timeoutSeconds: TimeInterval = 90) async throws {
        guard let req = try await AssetInventory.assetInstallationRequest(supporting: [module]) else { return }
        try await withThrowingTaskGroup(of: Void.self) { group in
            group.addTask { try await req.downloadAndInstall() }
            group.addTask {
                try await Task.sleep(nanoseconds: UInt64(timeoutSeconds * 1_000_000_000))
                throw NSError(
                    domain: "MeetingTranscriber",
                    code: 1,
                    userInfo: [NSLocalizedDescriptionKey: "Speech asset download timed out after \(Int(timeoutSeconds))s"]
                )
            }
            do {
                try await group.next()
                group.cancelAll()
            } catch {
                group.cancelAll()
                throw error
            }
        }
    }

    static func extractTokens(_ text: AttributedString, fallback: CMTimeRange) -> [TimedToken] {
        let fallbackStart = fallback.start.seconds.isFinite ? max(0.0, fallback.start.seconds) : 0.0
        let fallbackEnd = fallback.end.seconds.isFinite ? max(fallbackStart, fallback.end.seconds) : fallbackStart
        var out: [TimedToken] = []
        for run in text.runs {
            let piece = String(text[run.range].characters)
            if let range = run[AttributeScopes.SpeechAttributes.TimeRangeAttribute.self],
               range.start.seconds.isFinite, range.end.seconds.isFinite {
                let s = max(0.0, range.start.seconds)
                let e = max(s, range.end.seconds)
                out.append(TimedToken(text: piece, start: s, end: e))
            } else if let last = out.last {
                out[out.count - 1] = TimedToken(text: last.text + piece, start: last.start, end: last.end)
            } else {
                out.append(TimedToken(text: piece, start: fallbackStart, end: fallbackEnd))
            }
        }
        return out
    }

    static func convertBuffer(_ buffer: AVAudioPCMBuffer, using converter: AVAudioConverter, to format: AVAudioFormat) -> AVAudioPCMBuffer? {
        if buffer.format == format { return buffer }
        let ratio = format.sampleRate / max(1.0, buffer.format.sampleRate)
        let capacity = AVAudioFrameCount((Double(buffer.frameLength) * ratio).rounded(.up)) + 1024
        guard let output = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: capacity) else { return nil }
        var handed = false
        var error: NSError?
        let status = converter.convert(to: output, error: &error) { _, outStatus in
            if handed {
                outStatus.pointee = .noDataNow
                return nil
            }
            handed = true
            outStatus.pointee = .haveData
            return buffer
        }
        if status == .error || output.frameLength == 0 { return nil }
        return output
    }
}

// MARK: - Session Coordinator

final class MeetingTranscriber: @unchecked Sendable {
    private let stateLock = NSLock()
    private var started = false
    private var fileMode = false
    private var paused = false
    private var stopping = false
    private var finished = false

    // Live audio capture state
    private let engine = AVAudioEngine()
    private var tapInstalled = false
    private var lastLevelUptime: TimeInterval = 0

    // Legacy SFSpeechRecognizer state (macOS 15 or SpeechAnalyzer fallback)
    private var sfRecognizer: SFSpeechRecognizer?
    private var sfRequest: SFSpeechAudioBufferRecognitionRequest?
    private var sfTask: SFSpeechRecognitionTask?
    private var sfGeneration = 0
    private var sfAudioSeconds: Double = 0.0
    private var sfTaskOffsetSeconds: Double = 0.0
    private var sfLatestText = ""
    private var sfLatestStart: Double = 0.0
    private var sfLatestEnd: Double = 0.0
    private var sfLocale: Locale = Locale(identifier: "zh-CN")

    // macOS 26+ SpeechAnalyzer live stream hooks
    private var analyzerStopHandler: (() -> Void)?
    private var analyzerCancelHandler: (() -> Void)?

    private func setAnalyzerHandlers(stop: @escaping () -> Void, cancel: @escaping () -> Void) {
        stateLock.withLock {
            analyzerStopHandler = stop
            analyzerCancelHandler = cancel
        }
    }

    private func isFinishedOrStopping() -> Bool {
        stateLock.lock()
        defer { stateLock.unlock() }
        return finished || stopping
    }

    private func isFinished() -> Bool {
        stateLock.lock()
        defer { stateLock.unlock() }
        return finished
    }

    private func isPaused() -> Bool {
        stateLock.lock()
        defer { stateLock.unlock() }
        return paused
    }

    func setPaused(_ value: Bool) {
        stateLock.lock()
        paused = value
        stateLock.unlock()
        if value { Emitter.level(0.0) }
    }

    func beginMic(locale rawLocale: String) {
        stateLock.lock()
        if started || finished {
            stateLock.unlock()
            return
        }
        started = true
        fileMode = false
        stateLock.unlock()

        let locale = Locale(identifier: normalizeLocaleIdentifier(rawLocale))
        AVCaptureDevice.requestAccess(for: .audio) { granted in
            DispatchQueue.main.async {
                guard !self.isFinishedOrStopping() else { return }
                guard granted else {
                    self.fail("not-allowed", message: "Microphone permission denied")
                    return
                }
                SFSpeechRecognizer.requestAuthorization { status in
                    DispatchQueue.main.async {
                        guard !self.isFinishedOrStopping() else { return }
                        guard status == .authorized else {
                            self.fail("speech-denied", message: "Speech recognition permission denied")
                            return
                        }
                        self.startLiveCapture(locale: locale)
                    }
                }
            }
        }
    }

    func transcribeFile(path: String, locale rawLocale: String) {
        stateLock.lock()
        if started || finished {
            stateLock.unlock()
            return
        }
        started = true
        fileMode = true
        stateLock.unlock()

        let locale = Locale(identifier: normalizeLocaleIdentifier(rawLocale))
        let url = URL(fileURLWithPath: path)
        guard FileManager.default.fileExists(atPath: url.path) else {
            fail("unavailable", message: "Audio file not found: \(path)")
            return
        }

        if #available(macOS 26.0, *) {
            Task {
                if let choice = await AnalyzerChoice.pick(for: locale) {
                    await self.runAnalyzerFile(url: url, choice: choice, locale: locale)
                } else {
                    self.runLegacyFile(url: url, locale: locale)
                }
            }
        } else {
            runLegacyFile(url: url, locale: locale)
        }
    }

    func stop() {
        stateLock.lock()
        if finished || stopping {
            stateLock.unlock()
            return
        }
        stopping = true
        let stopAnalyzer = analyzerStopHandler
        stateLock.unlock()

        stopAudioEngine()
        if let stopAnalyzer {
            stopAnalyzer()
            return
        }

        // Legacy SFSpeechRecognizer stop: finalize audio and wait briefly for final callback.
        DispatchQueue.main.async {
            self.sfRequest?.endAudio()
            DispatchQueue.main.asyncAfter(deadline: .now() + 2.0) {
                guard !self.isFinished() else { return }
                self.flushLegacyPendingLine()
                self.finishGracefully()
            }
        }
    }

    func cancel() {
        stateLock.lock()
        if finished {
            stateLock.unlock()
            return
        }
        finished = true
        let cancelAnalyzer = analyzerCancelHandler
        stateLock.unlock()

        stopAudioEngine()
        cancelAnalyzer?()
        sfTask?.cancel()
        sfTask = nil
        sfRequest = nil
        exit(0)
    }

    func endOfInput() {
        stateLock.lock()
        let keepRunning = stopping || fileMode
        stateLock.unlock()
        if !keepRunning {
            cancel()
        }
    }

    private func stopAudioEngine() {
        // AVAudioEngine is not thread-safe; stop/removeTap must run on the main queue, the same queue the
        // analyzer/legacy install paths use. Terminal callers may arrive from a cooperative Task, so hop synchronously.
        let perform = {
            if self.engine.isRunning { self.engine.stop() }
            if self.tapInstalled {
                self.engine.inputNode.removeTap(onBus: 0)
                self.tapInstalled = false
            }
        }
        if Thread.isMainThread {
            perform()
        } else {
            DispatchQueue.main.sync(execute: perform)
        }
    }

    private func finishGracefully() {
        stateLock.lock()
        if finished {
            stateLock.unlock()
            return
        }
        finished = true
        stateLock.unlock()

        stopAudioEngine()
        sfTask?.cancel()
        sfTask = nil
        sfRequest = nil
        Emitter.ended()
        exit(0)
    }

    private func fail(_ code: String, message: String? = nil) {
        stateLock.lock()
        if finished {
            stateLock.unlock()
            return
        }
        finished = true
        stateLock.unlock()

        stopAudioEngine()
        sfTask?.cancel()
        sfTask = nil
        sfRequest = nil
        Emitter.error(code, message: message)
        exit(0)
    }

    // MARK: - Live Capture Dispatch

    private func startLiveCapture(locale: Locale) {
        if #available(macOS 26.0, *) {
            Task {
                if let choice = await AnalyzerChoice.pick(for: locale) {
                    await self.startAnalyzerMic(choice: choice, fallbackLocale: locale)
                } else {
                    DispatchQueue.main.async {
                        self.startLegacyMic(locale: locale)
                    }
                }
            }
        } else {
            startLegacyMic(locale: locale)
        }
    }

    // MARK: - macOS 26+ SpeechAnalyzer File Mode

    @available(macOS 26.0, *)
    private func runAnalyzerFile(url: URL, choice: AnalyzerChoice, locale: Locale) async {
        do {
            let module = choice.makeModule()
            do {
                try await AnalyzerChoice.ensureAssets(module)
            } catch {
                // Asset download timed out or failed: use the legacy on-device recognizer for the file, like the mic path.
                self.runLegacyFile(url: url, locale: locale)
                return
            }

            let file = try AVAudioFile(forReading: url)
            let analyzer = SpeechAnalyzer(
                modules: [module],
                options: .init(priority: .userInitiated, modelRetention: .processLifetime)
            )
            Emitter.ready()

            let collector = Task { () throws -> Void in
                if let t = module as? SpeechTranscriber {
                    for try await result in t.results {
                        self.handleAnalyzerResult(text: result.text, range: result.range, isFinal: result.isFinal)
                    }
                } else if let t = module as? DictationTranscriber {
                    for try await result in t.results {
                        self.handleAnalyzerResult(text: result.text, range: result.range, isFinal: result.isFinal)
                    }
                }
            }

            if let last = try await analyzer.analyzeSequence(from: file) {
                try await analyzer.finalizeAndFinish(through: last)
            } else {
                await analyzer.cancelAndFinishNow()
            }
            try await collector.value
            self.finishGracefully()
        } catch {
            if !self.isFinished() {
                self.fail("failed", message: error.localizedDescription)
            }
        }
    }

    // MARK: - macOS 26+ SpeechAnalyzer Live Mic Mode

    @available(macOS 26.0, *)
    private func startAnalyzerMic(choice: AnalyzerChoice, fallbackLocale: Locale) async {
        let module = choice.makeModule()
        do {
            try await AnalyzerChoice.ensureAssets(module)
        } catch {
            // Asset download timed out or failed: fall back to the on-device SFSpeechRecognizer mic path.
            DispatchQueue.main.async {
                self.startLegacyMic(locale: fallbackLocale)
            }
            return
        }

        guard !isFinishedOrStopping() else { return }

        let targetFormat = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [module])
        // AVAudioEngine is not thread-safe and the stop/cancel paths touch it on the main queue; perform all
        // inputNode / installTap / prepare / start work on the main queue too (same convention as
        // macos-dictation.swift). Asset and format preparation above stays on the cooperative pool.
        DispatchQueue.main.async {
            self.startAnalyzerMicOnMain(module: module, targetFormat: targetFormat)
        }
    }

    @available(macOS 26.0, *)
    private func startAnalyzerMicOnMain(module: any SpeechModule, targetFormat: AVAudioFormat?) {
        guard !isFinishedOrStopping() else { return }

        let inputNode = engine.inputNode
        let inputFormat = inputNode.outputFormat(forBus: 0)
        guard inputFormat.sampleRate > 0, inputFormat.channelCount > 0 else {
            fail("audio-capture", message: "No valid microphone input format")
            return
        }

        let feedFormat = targetFormat ?? inputFormat
        let converter: AVAudioConverter?
        if feedFormat != inputFormat {
            converter = AVAudioConverter(from: inputFormat, to: feedFormat)
            guard converter != nil else {
                fail("audio-capture", message: "Could not create audio format converter")
                return
            }
        } else {
            converter = nil
        }

        // Bounded buffer: if the analyzer falls behind real-time audio, drop oldest frames instead of growing
        // an unbounded stream memory-wise; the frame clock stays continuous via bufferStartTime.
        let (stream, continuation) = AsyncStream<AnalyzerInput>.makeStream(bufferingPolicy: .bufferingNewest(16))
        let analyzer = SpeechAnalyzer(
            modules: [module],
            options: .init(priority: .userInitiated, modelRetention: .processLifetime)
        )

        let collector = Task { () throws -> Void in
            if let t = module as? SpeechTranscriber {
                for try await result in t.results {
                    self.handleAnalyzerResult(text: result.text, range: result.range, isFinal: result.isFinal)
                }
            } else if let t = module as? DictationTranscriber {
                for try await result in t.results {
                    self.handleAnalyzerResult(text: result.text, range: result.range, isFinal: result.isFinal)
                }
            }
        }

        let runner = Task {
            do {
                try await analyzer.start(inputSequence: stream)
                try await collector.value
                if !self.isFinished() {
                    self.finishGracefully()
                }
            } catch {
                if !self.isFinished() {
                    self.fail("failed", message: error.localizedDescription)
                }
            }
        }

        setAnalyzerHandlers(
            stop: {
                continuation.finish()
                Task {
                    try? await analyzer.finalizeAndFinishThroughEndOfInput()
                }
                DispatchQueue.main.asyncAfter(deadline: .now() + 2.5) {
                    if !self.isFinished() {
                        collector.cancel()
                        runner.cancel()
                        self.finishGracefully()
                    }
                }
            },
            cancel: {
                continuation.finish()
                collector.cancel()
                runner.cancel()
                Task { await analyzer.cancelAndFinishNow() }
            }
        )

        var frameCursor: AVAudioFramePosition = 0
        let sampleRateScale = CMTimeScale(max(1.0, feedFormat.sampleRate.rounded()))
        inputNode.installTap(onBus: 0, bufferSize: 2048, format: inputFormat) { [weak self] buffer, _ in
            guard let self, !self.isFinishedOrStopping() else { return }
            if self.isPaused() { return }

            let now = ProcessInfo.processInfo.systemUptime
            if now - self.lastLevelUptime >= 0.055 {
                self.lastLevelUptime = now
                Emitter.level(rmsLevel(from: buffer))
            }

            let outBuffer: AVAudioPCMBuffer
            if let converter {
                guard let converted = AnalyzerChoice.convertBuffer(buffer, using: converter, to: feedFormat) else { return }
                outBuffer = converted
            } else {
                guard let copy = AVAudioPCMBuffer(pcmFormat: buffer.format, frameCapacity: buffer.frameLength) else { return }
                copy.frameLength = buffer.frameLength
                if let src = buffer.floatChannelData, let dst = copy.floatChannelData {
                    let channels = Int(buffer.format.channelCount)
                    let bytes = Int(buffer.frameLength) * MemoryLayout<Float>.size
                    for c in 0..<channels { memcpy(dst[c], src[c], bytes) }
                }
                outBuffer = copy
            }

            let startTime = CMTime(value: CMTimeValue(frameCursor), timescale: sampleRateScale)
            frameCursor += AVAudioFramePosition(outBuffer.frameLength)
            continuation.yield(AnalyzerInput(buffer: outBuffer, bufferStartTime: startTime))
        }
        tapInstalled = true

        do {
            engine.prepare()
            try engine.start()
            Emitter.ready()
        } catch {
            continuation.finish()
            collector.cancel()
            runner.cancel()
            fail("audio-capture", message: error.localizedDescription)
        }
    }

    @available(macOS 26.0, *)
    private func handleAnalyzerResult(text: AttributedString, range: CMTimeRange, isFinal: Bool) {
        guard !isFinished() else { return }
        let rawText = String(text.characters).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !rawText.isEmpty else { return }

        if !isFinal {
            let start = range.start.seconds.isFinite ? max(0.0, range.start.seconds) : 0.0
            let end = range.end.seconds.isFinite ? max(start, range.end.seconds) : start
            Emitter.interim(start: start, end: end, text: rawText)
            return
        }

        let tokens = AnalyzerChoice.extractTokens(text, fallback: range)
        let sentences = SentenceBuilder.build(tokens)
        if sentences.isEmpty {
            let start = range.start.seconds.isFinite ? max(0.0, range.start.seconds) : 0.0
            let end = range.end.seconds.isFinite ? max(start, range.end.seconds) : start
            Emitter.line(start: start, end: end, text: rawText)
        } else {
            for sentence in sentences {
                Emitter.line(start: sentence.start, end: sentence.end, text: sentence.text)
            }
        }
    }

    // MARK: - Legacy SFSpeechRecognizer Fallback (macOS 15 / On-Device Only)

    private func runLegacyFile(url: URL, locale: Locale) {
        SFSpeechRecognizer.requestAuthorization { status in
            DispatchQueue.main.async {
                guard !self.isFinished() else { return }
                guard status == .authorized else {
                    self.fail("speech-denied", message: "Speech recognition permission denied")
                    return
                }
                guard let recognizer = SFSpeechRecognizer(locale: locale), recognizer.isAvailable else {
                    self.fail("unavailable", message: "Speech recognizer unavailable for \(locale.identifier)")
                    return
                }
                guard recognizer.supportsOnDeviceRecognition else {
                    self.fail("model-unavailable", message: "On-device model unavailable for \(locale.identifier)")
                    return
                }

                let fileDuration: Double = (try? AVAudioFile(forReading: url)).map {
                    $0.processingFormat.sampleRate > 0 ? Double($0.length) / $0.processingFormat.sampleRate : 0.0
                } ?? 0.0

                let request = SFSpeechURLRecognitionRequest(url: url)
                request.requiresOnDeviceRecognition = true
                request.shouldReportPartialResults = true
                request.addsPunctuation = true
                Emitter.ready()

                self.sfRecognizer = recognizer
                self.sfTask = recognizer.recognitionTask(with: request) { result, error in
                    DispatchQueue.main.async {
                        guard !self.isFinished() else { return }
                        if let result {
                            let text = result.bestTranscription.formattedString
                            let bounds = self.legacyBounds(from: result.bestTranscription, offset: 0.0, fallbackEnd: fileDuration)
                            if !result.isFinal {
                                Emitter.interim(start: bounds.start, end: bounds.end, text: text)
                            } else {
                                self.emitLegacyFinalSentences(transcription: result.bestTranscription, offset: 0.0, fallbackEnd: fileDuration)
                                self.finishGracefully()
                                return
                            }
                        }
                        if let error {
                            self.fail("failed", message: error.localizedDescription)
                        }
                    }
                }
            }
        }
    }

    private func startLegacyMic(locale: Locale) {
        guard !isFinishedOrStopping() else { return }
        guard let recognizer = SFSpeechRecognizer(locale: locale), recognizer.isAvailable else {
            fail("unavailable", message: "Speech recognizer unavailable for \(locale.identifier)")
            return
        }
        guard recognizer.supportsOnDeviceRecognition else {
            fail("model-unavailable", message: "On-device speech model unavailable for \(locale.identifier)")
            return
        }

        sfLocale = locale
        sfRecognizer = recognizer
        let inputNode = engine.inputNode
        let format = inputNode.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else {
            fail("audio-capture", message: "No valid microphone input format")
            return
        }

        beginLegacyRecognitionTask()

        inputNode.installTap(onBus: 0, bufferSize: 1024, format: format) { [weak self] buffer, _ in
            guard let self, !self.isFinishedOrStopping() else { return }
            if self.isPaused() { return }
            self.sfRequest?.append(buffer)
            // Monotonic audio-frame clock (excluding paused time) used as fallback when segment timestamps are unavailable.
            self.sfAudioSeconds += Double(buffer.frameLength) / format.sampleRate
            let now = ProcessInfo.processInfo.systemUptime
            if now - self.lastLevelUptime >= 0.055 {
                self.lastLevelUptime = now
                Emitter.level(rmsLevel(from: buffer))
            }
        }
        tapInstalled = true

        do {
            engine.prepare()
            try engine.start()
            Emitter.ready()
        } catch {
            fail("audio-capture", message: error.localizedDescription)
        }
    }

    private func beginLegacyRecognitionTask() {
        guard let recognizer = sfRecognizer, !isFinishedOrStopping() else { return }
        sfGeneration += 1
        let run = sfGeneration
        sfTaskOffsetSeconds = sfAudioSeconds
        sfLatestText = ""
        sfLatestStart = sfAudioSeconds
        sfLatestEnd = sfAudioSeconds

        let request = SFSpeechAudioBufferRecognitionRequest()
        request.shouldReportPartialResults = true
        request.requiresOnDeviceRecognition = true
        request.addsPunctuation = true
        sfRequest = request

        sfTask = recognizer.recognitionTask(with: request) { [weak self] result, error in
            DispatchQueue.main.async {
                guard let self, !self.isFinished(), self.sfGeneration == run else { return }
                if let result {
                    let bounds = self.legacyBounds(from: result.bestTranscription, offset: self.sfTaskOffsetSeconds, fallbackEnd: self.sfAudioSeconds)
                    self.sfLatestText = result.bestTranscription.formattedString
                    self.sfLatestStart = bounds.start
                    self.sfLatestEnd = bounds.end
                    if !result.isFinal {
                        Emitter.interim(start: bounds.start, end: bounds.end, text: self.sfLatestText)
                    } else {
                        self.emitLegacyFinalSentences(transcription: result.bestTranscription, offset: self.sfTaskOffsetSeconds, fallbackEnd: self.sfAudioSeconds)
                        self.sfLatestText = ""
                        if self.isFinishedOrStopping() {
                            self.finishGracefully()
                            return
                        }
                        // Restart task seamlessly to support meetings longer than SFSpeechRecognizer's ~60 s segment cap.
                        self.sfTask?.cancel()
                        self.sfTask = nil
                        self.sfRequest = nil
                        self.beginLegacyRecognitionTask()
                        return
                    }
                }
                if let error {
                    if self.isFinishedOrStopping() {
                        self.flushLegacyPendingLine()
                        self.finishGracefully()
                    } else {
                        // SFSpeechRecognizer ends tasks periodically after silence or ~60 s; flush and rotate.
                        self.flushLegacyPendingLine()
                        self.sfTask?.cancel()
                        self.sfTask = nil
                        self.sfRequest = nil
                        if !self.isFinishedOrStopping() {
                            self.beginLegacyRecognitionTask()
                        } else {
                            self.fail("failed", message: error.localizedDescription)
                        }
                    }
                }
            }
        }
    }

    private func legacyBounds(from transcription: SFTranscription, offset: Double, fallbackEnd: Double) -> (start: Double, end: Double) {
        let segs = transcription.segments
        if let first = segs.first, let last = segs.last, (first.timestamp > 0 || last.duration > 0) {
            let start = offset + max(0.0, first.timestamp)
            let end = offset + max(first.timestamp, last.timestamp + max(0.0, last.duration))
            return (start, max(start, end))
        }
        // Fallback: estimate from monotonic audio-frame clock when SFSpeechRecognizer omits segment timestamps.
        let end = max(offset, fallbackEnd)
        return (offset, end)
    }

    private func emitLegacyFinalSentences(transcription: SFTranscription, offset: Double, fallbackEnd: Double) {
        let segs = transcription.segments
        if !segs.isEmpty, segs.contains(where: { $0.timestamp > 0 || $0.duration > 0 }) {
            let tokens: [TimedToken] = segs.map { seg in
                let start = offset + max(0.0, seg.timestamp)
                let end = offset + max(seg.timestamp, seg.timestamp + max(0.0, seg.duration))
                return TimedToken(text: seg.substring, start: start, end: max(start, end))
            }
            let sentences = SentenceBuilder.build(tokens)
            if !sentences.isEmpty {
                for sentence in sentences {
                    Emitter.line(start: sentence.start, end: sentence.end, text: sentence.text)
                }
                return
            }
        }
        let bounds = legacyBounds(from: transcription, offset: offset, fallbackEnd: fallbackEnd)
        Emitter.line(start: bounds.start, end: bounds.end, text: transcription.formattedString)
    }

    private func flushLegacyPendingLine() {
        let trimmed = sfLatestText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        Emitter.line(start: sfLatestStart, end: max(sfLatestStart, sfLatestEnd), text: trimmed)
        sfLatestText = ""
    }
}

// MARK: - Main Entrypoint

let transcriber = MeetingTranscriber()

signal(SIGTERM, SIG_IGN)
signal(SIGINT, SIG_IGN)
let termSource = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
let intSource = DispatchSource.makeSignalSource(signal: SIGINT, queue: .main)
termSource.setEventHandler { transcriber.cancel() }
intSource.setEventHandler { transcriber.cancel() }
termSource.resume()
intSource.resume()

let args = CommandLine.arguments
let langArgIndex = args.firstIndex(of: "--lang")
let cliLang = langArgIndex.flatMap { $0 + 1 < args.count ? args[$0 + 1] : nil }

if let fileIndex = args.firstIndex(of: "--file"), fileIndex + 1 < args.count {
    transcriber.transcribeFile(path: args[fileIndex + 1], locale: normalizeLocaleIdentifier(cliLang))
} else {
    if args.contains("--mic") {
        transcriber.beginMic(locale: normalizeLocaleIdentifier(cliLang))
    }
    DispatchQueue.global(qos: .userInitiated).async {
        while let raw = readLine() {
            let line = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            if line.isEmpty { continue }
            if line == "begin" {
                DispatchQueue.main.async { transcriber.beginMic(locale: normalizeLocaleIdentifier(cliLang)) }
            } else if line.hasPrefix("begin ") {
                let loc = String(line.dropFirst("begin ".count))
                DispatchQueue.main.async { transcriber.beginMic(locale: loc) }
            } else if line.hasPrefix("file ") {
                let parsed = parseFileCommand(String(line.dropFirst("file ".count)))
                DispatchQueue.main.async { transcriber.transcribeFile(path: parsed.path, locale: parsed.locale) }
            } else if line == "pause" {
                DispatchQueue.main.async { transcriber.setPaused(true) }
            } else if line == "resume" {
                DispatchQueue.main.async { transcriber.setPaused(false) }
            } else if line == "stop" {
                DispatchQueue.main.async { transcriber.stop() }
            } else if line == "cancel" {
                DispatchQueue.main.async { transcriber.cancel() }
                return
            } else if line == "endOfInput" {
                DispatchQueue.main.async { transcriber.endOfInput() }
                return
            }
        }
        DispatchQueue.main.async { transcriber.endOfInput() }
    }
}

dispatchMain()
