import Foundation

// Meta glasses through Meta's Wearables Device Access Toolkit (docs/apple/meta-glasses.md). The SDK is compiled in only when
// the build config enables it (PERSONA_META_WEARABLES=YES, apple/meta-wearables.yml). Otherwise `isBuiltIn` is false and
// the calls below are no-ops or throw, so the rest of the app never needs to know which build it is.

/// An error to show in the UI as it is (Chinese text, or the SDK's own description).
nonisolated struct GlassesError: LocalizedError, Sendable {
    let message: String
    init(_ message: String) { self.message = message }
    var errorDescription: String? { message }
}

#if os(iOS) && PERSONA_META_WEARABLES
import MWDATCamera
import MWDATCore
import Observation
import os
import UIKit

/// The glasses' registration, camera permission, preview and photos. One session at a time.
@Observable
@MainActor
final class MetaGlasses {
    static let shared = MetaGlasses()
    /// True only when the Meta Wearables SDK is compiled in.
    static let isBuiltIn = true

    /// The glasses are registered with this app through the Meta AI app.
    private(set) var registered = false
    /// Counts the Meta AI callbacks handled, so a page waiting on one (camera permission) re-reads its state after it.
    private(set) var callbacksHandled = 0
    /// The latest preview frame while a session runs; nil otherwise.
    private(set) var preview: UIImage?
    /// The SDK paused the session (glasses taken off or folded, another app on them): it resumes by itself.
    private(set) var paused = false
    /// The glasses report a battery of `lowBatteryLevel` percent or less.
    private(set) var lowBattery = false
    /// The glasses report they are getting hot; the preview runs on, and stops when they get too hot.
    private(set) var warm = false
    /// The last error to show in the UI.
    private(set) var error: String?

    /// At or below this battery percentage the sheet says the glasses' battery is low.
    static let lowBatteryLevel = 15

    @ObservationIgnored private var configured = false
    @ObservationIgnored private var sdkReady = false
    @ObservationIgnored private var registrationTask: Task<Void, Never>?
    @ObservationIgnored private var session: DeviceSession?
    @ObservationIgnored private var camera: MWDATCamera.Camera?
    @ObservationIgnored private let sessionTokens = ListenerTokenBag()
    @ObservationIgnored private let streamTokens = ListenerTokenBag()
    @ObservationIgnored private var photoContinuation: CheckedContinuation<Data, Error>?
    @ObservationIgnored private var photoTimeout: Task<Void, Never>?
    /// Render backpressure: true while a decoded frame waits for the main actor, or while no preview is wanted (a photo
    /// is being taken). Frames arriving meanwhile are dropped before `makeUIImage()`, so a busy main thread never queues
    /// up to 24 decodes a second.
    @ObservationIgnored private let frameGate = OSAllocatedUnfairLock(initialState: FrameGate())

    private init() {}

    /// Called once at launch. Does nothing after the first call.
    func configure() {
        guard !configured else { return }
        configured = true
        do {
            try Wearables.configure()
            sdkReady = true
        } catch {
            self.error = String(localized: "The Meta glasses are not ready: \(error.localizedDescription)")
            return
        }
        registered = Wearables.shared.registrationState == .registered
        registrationTask = Task { [weak self] in
            for await state in Wearables.shared.registrationStateStream() {
                self?.registered = state == .registered
            }
        }
    }

    /// Takes a Meta AI callback URL. False when the URL is not one of the SDK's.
    func handle(_ url: URL) -> Bool {
        let components = URLComponents(url: url, resolvingAgainstBaseURL: false)
        guard components?.queryItems?.contains(where: { $0.name == "metaWearablesAction" }) == true else { return false }
        guard sdkReady else { return true }
        Task { @MainActor [weak self] in
            do {
                // A registration the user started in Meta AI itself arrives here too; they asked for it there, so it
                // continues (the plain handleUrl(_:) throws for it).
                // The callback is synchronous and continueRegistration() is async; `registered` follows through
                // registrationStateStream, so handleUrl returning first is fine.
                _ = try await Wearables.shared.handleUrl(url, onRegistrationRequest: { request in
                    Task { try? await request.continueRegistration() }
                })
                self?.registered = Wearables.shared.registrationState == .registered
            } catch {
                self?.error = error.localizedDescription
            }
            self?.callbacksHandled += 1
        }
        return true
    }

    /// Switches to the Meta AI app to register the glasses. Call only after the user tapped a button that says so.
    func connect() async throws {
        error = nil
        guard sdkReady else { throw GlassesError(String(localized: "The Meta glasses are not ready yet")) }
        guard Wearables.shared.registrationState != .registering else { return }
        do {
            try await Wearables.shared.startRegistration()
        } catch {
            self.error = error.localizedDescription
            throw error
        }
    }

    func cameraAllowed() async -> Bool {
        guard sdkReady else { return false }
        return (try? await Wearables.shared.checkPermissionStatus(.camera)) == .granted
    }

    /// Switches to the Meta AI app to allow the camera. Call only after the user tapped a button that says so.
    func requestCamera() async throws -> Bool {
        error = nil
        guard sdkReady else { throw GlassesError(String(localized: "The Meta glasses are not ready yet")) }
        do {
            return try await Wearables.shared.requestPermission(.camera) == .granted
        } catch {
            self.error = error.localizedDescription
            throw error
        }
    }

    /// Starts the session and the camera's preview stream. Does nothing when a session already runs.
    func startPreview() async throws {
        guard session == nil else { return }
        guard sdkReady else { throw GlassesError(String(localized: "The Meta glasses are not ready yet")) }
        error = nil
        let newSession: DeviceSession
        do {
            newSession = try Wearables.shared.createSession(deviceSelector: AutoDeviceSelector(wearables: Wearables.shared))
        } catch {
            self.error = error.localizedDescription
            throw error
        }
        session = newSession
        frameGate.withLock { $0 = FrameGate() }
        do {
            try await openPreview(newSession)
        } catch {
            // The SDK can stop the session (and `release()` clear it) before the wait throws; that is still this start's
            // failure and the sheet needs its words for Retry. A newer session (`session` set to another one) owns the UI.
            let owned = self.session === newSession
            if owned || self.session == nil, !(error is CancellationError) {
                self.error = error.localizedDescription
            }
            if owned {
                stop()
            } else {
                newSession.stop()
            }
            throw error
        }
    }

    /// Takes one photo from the glasses at full photo quality. Never falls back to a preview frame: when the glasses
    /// refuse the shutter the sheet says so and the user tries again.
    func capture() async throws -> UIImage {
        error = nil
        do {
            return try await takePhoto()
        } catch is CancellationError {
            throw CancellationError()
        } catch {
            self.error = error.localizedDescription
            throw error
        }
    }

    /// Ends the camera and the session. Safe to call any number of times.
    func stop() {
        let camera = self.camera
        let session = self.session
        release()
        camera?.stop()
        session?.stop()
    }

    // MARK: - Session

    private func openPreview(_ newSession: DeviceSession) async throws {
        // Subscribed before start(), so no transition is missed; the stream finishes once the session has stopped.
        let states = newSession.stateStream()
        newSession.statePublisher.listen { @Sendable [weak self, weak newSession] state in
            Task { @MainActor in
                guard let self, let newSession, self.session === newSession else { return }
                self.sessionChanged(state)
            }
        }.store(in: sessionTokens)
        newSession.errorPublisher.listen { @Sendable [weak self, weak newSession] sessionError in
            let message = sessionError.localizedDescription
            Task { @MainActor in
                guard let self, let newSession, self.session === newSession else { return }
                self.error = message
            }
        }.store(in: sessionTokens)

        try newSession.start()
        try await Self.waitUntilStarted(states)
        guard self.session === newSession else { throw CancellationError() }
        watchDevice(of: newSession)
        try addCamera(to: newSession)
    }

    /// Waits for the session's `.started` on its state stream, up to 15 seconds. `.paused` on the way only waits longer
    /// (the SDK resumes it itself); `.stopped`, or the stream ending, means the glasses are not there.
    private nonisolated static func waitUntilStarted(_ states: AsyncStream<DeviceSessionState>) async throws {
        let notConnected = GlassesError(String(localized: "The glasses are not connected. Make sure you are wearing them and they are connected to Meta AI"))
        try await withThrowingTaskGroup(of: Void.self) { group in
            group.addTask {
                for await state in states {
                    if state == .started { return }
                    if state == .stopped { throw notConnected }
                }
                try Task.checkCancellation()
                throw notConnected
            }
            group.addTask {
                try await Task.sleep(for: .seconds(15))
                throw notConnected
            }
            defer { group.cancelAll() }
            _ = try await group.next()
        }
    }

    /// Battery and heat from the glasses themselves (DeviceState): a low battery or warm glasses show a line under the
    /// preview, and glasses that get too hot end the session before the SDK has to.
    private func watchDevice(of newSession: DeviceSession) {
        newSession.device?.addDeviceStateListener { @Sendable [weak self, weak newSession] state in
            let battery = state.batteryLevel
            let heat = Heat(state.thermalLevel)
            Task { @MainActor in
                guard let self, let newSession, self.session === newSession else { return }
                self.deviceChanged(battery: battery, heat: heat)
            }
        }.store(in: sessionTokens)
    }

    private func deviceChanged(battery: Int?, heat: Heat) {
        lowBattery = battery.map { $0 <= Self.lowBatteryLevel } ?? false
        switch heat {
        case .normal:
            warm = false
        case .warm:
            warm = true
        case .tooHot:
            // A photo being taken fails with this reason, not the generic "disconnected" release() would give it.
            let message = String(localized: "The glasses are too hot. Let them cool down, then try again")
            finishPhoto(.failure(GlassesError(message)))
            stop()
            error = message
        }
    }

    private func addCamera(to newSession: DeviceSession) throws {
        let config = StreamConfiguration(videoCodec: .raw, resolution: .medium, frameRate: 24)
        guard let newCamera = try newSession.addCamera(config: config) else {
            throw GlassesError(String(localized: "Couldn't open the glasses' camera. Try again"))
        }
        camera = newCamera
        let gate = frameGate
        newCamera.stream.videoFramePublisher.listen { @Sendable [weak self, weak newSession] frame in
            // Backpressure: decode only when the previous frame has reached the screen and a preview is wanted.
            guard gate.withLock({ state in
                guard !state.pending, !state.suspended else { return false }
                state.pending = true
                return true
            }) else { return }
            let image: UIImage? = frame.makeUIImage()
            Task { @MainActor in
                gate.withLock { $0.pending = false }
                guard let self, let newSession, self.session === newSession else { return }
                self.preview = image
            }
        }.store(in: streamTokens)
        newCamera.stream.errorPublisher.listen { @Sendable [weak self, weak newSession] streamError in
            let failure = Self.streamFailure(streamError)
            Task { @MainActor in
                guard let self, let newSession, self.session === newSession else { return }
                self.error = failure.message
                if failure.endsPhoto {
                    self.finishPhoto(.failure(GlassesError(failure.message)))
                }
            }
        }.store(in: streamTokens)
        newCamera.stream.photoDataPublisher.listen { @Sendable [weak self, weak newSession] photo in
            let bytes: Data = photo.data
            Task { @MainActor in
                guard let self, let newSession, self.session === newSession else { return }
                self.finishPhoto(.success(bytes))
            }
        }.store(in: streamTokens)
        newCamera.stream.start()
    }

    /// The camera stream's refusals in words the user can act on (SDK 1.1.0 reports heat, battery and a failed shutter
    /// as StreamError instead of ending the stream silently). Anything else keeps the SDK's own description.
    private nonisolated static func streamFailure(_ streamError: StreamError) -> (message: String, endsPhoto: Bool) {
        switch streamError {
        case .thermalHot:
            return (String(localized: "The glasses are too hot. Let them cool down, then try again"), true)
        case .batteryLow, .peakPowerLimit:
            return (String(localized: "The glasses' battery is too low for the camera. Charge them, then try again"), true)
        case .hingesClosed:
            return (String(localized: "The glasses are folded. Unfold them, then try again"), true)
        case .photoCaptureFailed:
            return (String(localized: "The photo didn't work. Try again"), true)
        default:
            return (streamError.localizedDescription, false)
        }
    }

    private func sessionChanged(_ state: DeviceSessionState) {
        switch state {
        case .paused:
            paused = true
        case .started:
            paused = false
        case .stopped:
            // The SDK ended the session (glasses off, Meta AI closed): drop our references, the SDK has stopped it already.
            release()
        default:
            break
        }
    }

    /// Clears every reference and listener. Does not stop the SDK objects; `stop()` does that.
    private func release() {
        streamTokens.clear()
        sessionTokens.clear()
        camera = nil
        session = nil
        preview = nil
        paused = false
        lowBattery = false
        warm = false
        finishPhoto(.failure(GlassesError(String(localized: "The glasses disconnected; no photo was taken"))))
    }

    // MARK: - Photo

    private func takePhoto() async throws -> UIImage {
        guard let camera = self.camera, session != nil else { throw GlassesError(String(localized: "The glasses aren't connected yet. Wait for the preview first")) }
        guard !paused else { throw GlassesError(String(localized: "The glasses are paused. Put them on and unfold them, then try again")) }
        guard photoContinuation == nil else { throw GlassesError(String(localized: "Taking a photo, one moment")) }
        // No preview decoding while the shutter works; set after the guards, so a refused second tap cannot lift it.
        frameGate.withLock { $0.suspended = true }
        defer { frameGate.withLock { $0.suspended = false } }
        guard camera.stream.capturePhoto(format: .jpeg) else {
            throw GlassesError(String(localized: "The photo didn't work. Try again"))
        }
        let bytes = try await nextPhotoData()
        guard let image = UIImage(data: bytes) else { throw GlassesError(String(localized: "Couldn't read the photo. Take it again")) }
        return image
    }

    /// Waits for the next photo data. The continuation is stored before this function suspends, so a photo that
    /// arrives right after the shutter cannot be missed; cancelling the waiting task resumes it, so it never leaks.
    /// The deadline is past the SDK's own 10 seconds, so its photoCaptureFailed arrives first and says why.
    private func nextPhotoData() async throws -> Data {
        photoTimeout?.cancel()
        photoTimeout = Task { @MainActor [weak self] in
            do {
                try await Task.sleep(for: .seconds(12))
            } catch {
                return
            }
            self?.finishPhoto(.failure(GlassesError(String(localized: "Taking the photo timed out. Check the glasses are still connected and try again"))))
        }
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                guard !Task.isCancelled else {
                    continuation.resume(throwing: CancellationError())
                    return
                }
                photoContinuation = continuation
            }
        } onCancel: {
            Task { @MainActor [weak self] in
                self?.finishPhoto(.failure(CancellationError()))
            }
        }
    }

    private func finishPhoto(_ result: Result<Data, Error>) {
        photoTimeout?.cancel()
        photoTimeout = nil
        guard let continuation = photoContinuation else { return }
        photoContinuation = nil
        switch result {
        case .success(let bytes): continuation.resume(returning: bytes)
        case .failure(let failure): continuation.resume(throwing: failure)
        }
    }
}

/// The preview's backpressure state, behind `MetaGlasses.frameGate`'s lock.
private nonisolated struct FrameGate: Sendable {
    /// A decoded frame is on its way to the main actor.
    var pending = false
    /// No preview wanted right now (a photo is being taken).
    var suspended = false
}

/// The glasses' heat, from the SDK's eight thermal levels to what the sheet does about it.
private nonisolated enum Heat: Sendable {
    case normal, warm, tooHot

    init(_ level: ThermalLevel) {
        switch level {
        case .severe: self = .warm
        case .critical, .emergency, .shutdown: self = .tooHot
        default: self = .normal
        }
    }
}

#else

import Observation
#if os(iOS)
import UIKit
#endif

/// Stub for builds without the Meta Wearables SDK: the same surface, nothing to connect.
@Observable
@MainActor
final class MetaGlasses {
    static let shared = MetaGlasses()
    /// True only when the Meta Wearables SDK is compiled in.
    static let isBuiltIn = false

    private(set) var registered = false
    private(set) var callbacksHandled = 0
    private(set) var paused = false
    private(set) var lowBattery = false
    private(set) var warm = false
    private(set) var error: String?

    private init() {}

    func configure() {}

    func handle(_ url: URL) -> Bool { false }

    func connect() async throws {
        throw GlassesError(String(localized: "This build has no Meta glasses support"))
    }

    func cameraAllowed() async -> Bool { false }

    func requestCamera() async throws -> Bool {
        throw GlassesError(String(localized: "This build has no Meta glasses support"))
    }

    func stop() {}

    #if os(iOS)
    private(set) var preview: UIImage?

    func startPreview() async throws {
        throw GlassesError(String(localized: "This build has no Meta glasses support"))
    }

    func capture() async throws -> UIImage {
        throw GlassesError(String(localized: "This build has no Meta glasses support"))
    }
    #endif
}

#endif
