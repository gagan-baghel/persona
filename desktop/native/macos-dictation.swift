import Foundation
import AVFoundation
import CoreAudio
import Speech
import Darwin

/// Whether the Mac has a default input device with at least one input channel.
///
/// Check this before touching `AVAudioEngine.inputNode`: without an input device the node can still report a
/// plausible format, and `installTap` then raises an Objective-C exception, which Swift cannot catch.
private func hasAudioInputDevice() -> Bool {
    var address = AudioObjectPropertyAddress(
        mSelector: kAudioHardwarePropertyDefaultInputDevice,
        mScope: kAudioObjectPropertyScopeGlobal,
        mElement: kAudioObjectPropertyElementMain
    )
    var device = AudioDeviceID(kAudioObjectUnknown)
    var size = UInt32(MemoryLayout<AudioDeviceID>.size)
    guard AudioObjectGetPropertyData(AudioObjectID(kAudioObjectSystemObject), &address, 0, nil, &size, &device) == noErr,
          device != kAudioObjectUnknown else { return false }

    address.mSelector = kAudioDevicePropertyStreamConfiguration
    address.mScope = kAudioObjectPropertyScopeInput
    guard AudioObjectGetPropertyDataSize(device, &address, 0, nil, &size) == noErr,
          size >= UInt32(MemoryLayout<AudioBufferList>.size) else { return false }
    let raw = UnsafeMutableRawPointer.allocate(byteCount: Int(size), alignment: MemoryLayout<AudioBufferList>.alignment)
    defer { raw.deallocate() }
    guard AudioObjectGetPropertyData(device, &address, 0, nil, &size, raw) == noErr else { return false }
    let buffers = UnsafeMutableAudioBufferListPointer(raw.assumingMemoryBound(to: AudioBufferList.self))
    return buffers.contains { $0.mNumberChannels > 0 }
}

final class Dictation {
    private let engine = AVAudioEngine()
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var task: SFSpeechRecognitionTask?
    private var latest = ""
    private var hasTranscript = false
    private var stopping = false
    private var finished = false
    private var lastLevel: TimeInterval = 0
    private var tapInstalled = false
    private var generation = 0
    private var ready = false
    private let outputLock = NSLock()

    func emit(_ value: [String: Any]) {
        outputLock.lock()
        defer { outputLock.unlock() }
        guard let data = try? JSONSerialization.data(withJSONObject: value),
              let line = String(data: data, encoding: .utf8) else { return }
        print(line)
        fflush(stdout)
    }

    func begin(locale: Locale) {
        // Checked before the permission requests: they are pointless on a Mac that has nothing to record with.
        guard hasAudioInputDevice() else { fail("audio-capture"); return }
        AVCaptureDevice.requestAccess(for: .audio) { granted in
            DispatchQueue.main.async {
                guard !self.finished, !self.stopping else { return }
                guard granted else { self.fail("not-allowed"); return }
                SFSpeechRecognizer.requestAuthorization { status in
                    DispatchQueue.main.async {
                        guard !self.finished, !self.stopping else { return }
                        guard status == .authorized else { self.fail("speech-denied"); return }
                        self.start(locale: locale, preferOnDevice: true)
                    }
                }
            }
        }
    }

    private func start(locale: Locale, preferOnDevice: Bool) {
        guard !finished, !stopping, let recognizer = SFSpeechRecognizer(locale: locale), recognizer.isAvailable else {
            if !finished && !stopping { fail("unavailable") }
            return
        }
        generation += 1
        let run = generation
        let request = SFSpeechAudioBufferRecognitionRequest()
        request.shouldReportPartialResults = true
        let onDevice = preferOnDevice && recognizer.supportsOnDeviceRecognition
        request.requiresOnDeviceRecognition = onDevice
        self.request = request
        // Checked again: the device can be unplugged while a permission prompt is open.
        guard hasAudioInputDevice() else { fail("audio-capture"); return }
        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else { fail("audio-capture"); return }
        input.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in
            request.append(buffer)
            let now = ProcessInfo.processInfo.systemUptime
            guard now - self.lastLevel >= 0.055, let samples = buffer.floatChannelData?[0] else { return }
            self.lastLevel = now
            var sum: Float = 0
            for index in 0..<Int(buffer.frameLength) { sum += samples[index] * samples[index] }
            let rms = sqrt(sum / Float(max(1, buffer.frameLength)))
            let db = 20 * log10(max(rms, 0.000001))
            self.emit(["type": "level", "rms": max(0, min(1, (db + 50) / 36))])
        }
        tapInstalled = true
        task = recognizer.recognitionTask(with: request) { result, error in
            DispatchQueue.main.async {
                guard !self.finished, self.generation == run else { return }
                if let result {
                    self.latest = result.bestTranscription.formattedString
                    if !self.latest.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { self.hasTranscript = true }
                    self.emit(["type": "transcript", "text": self.latest, "final": result.isFinal])
                    if result.isFinal && self.stopping { self.done(); return }
                }
                if error != nil {
                    if self.stopping { self.done() }
                    else if onDevice && !self.hasTranscript {
                        self.generation += 1
                        self.stopAudio()
                        self.task?.cancel()
                        self.task = nil
                        self.request = nil
                        self.start(locale: locale, preferOnDevice: false)
                    } else { self.fail("failed") }
                }
            }
        }
        do {
            engine.prepare()
            try engine.start()
            if !ready { ready = true; emit(["type": "ready"]) }
        } catch { fail("audio-capture") }
    }

    private func stopAudio() {
        if engine.isRunning { engine.stop() }
        if tapInstalled { engine.inputNode.removeTap(onBus: 0); tapInstalled = false }
    }
    func endOfInput() {
        if !stopping { cancel() }
    }
    func stop() {
        guard !finished, !stopping else { return }
        stopping = true
        stopAudio()
        request?.endAudio()
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.2) { self.done() }
    }
    func cancel() {
        guard !finished else { return }
        finished = true
        stopAudio()
        task?.cancel()
        exit(0)
    }
    private func done() {
        guard !finished else { return }
        emit(["type": "done", "text": latest])
        cancel()
    }
    private func fail(_ code: String) {
        guard !finished else { return }
        emit(["type": "error", "code": code])
        cancel()
    }
}

let dictation = Dictation()
let args = CommandLine.arguments
let langIndex = args.firstIndex(of: "--lang")
let locale = langIndex.flatMap { $0 + 1 < args.count ? Locale(identifier: args[$0 + 1]) : nil } ?? .current
signal(SIGTERM, SIG_IGN)
signal(SIGINT, SIG_IGN)
let term = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
let interrupt = DispatchSource.makeSignalSource(signal: SIGINT, queue: .main)
term.setEventHandler { dictation.cancel() }
interrupt.setEventHandler { dictation.cancel() }
term.resume()
interrupt.resume()
DispatchQueue.global(qos: .userInitiated).async {
    while let line = readLine() {
        if line == "stop" { DispatchQueue.main.async { dictation.stop() } }
        if line == "cancel" { DispatchQueue.main.async { dictation.cancel() }; return }
    }
    DispatchQueue.main.async { dictation.endOfInput() }
}
dictation.begin(locale: locale)
dispatchMain()
