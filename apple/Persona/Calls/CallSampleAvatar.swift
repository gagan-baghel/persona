#if os(iOS) && DEBUG
import CoreVideo
import Foundation
import UIKit

/// A sample call's talking-head avatar (#30533, `-showCallSampleAvatar portrait|square|poster|noposter`): a real
/// `VoiceAvatar` with no hub behind it, so the call screen's box, its display modes and its cross-fades show on the
/// Simulator. Its pictures and poster are abstract placeholders drawn here from simple shapes (a disc over a rounded
/// block on a flat ground, never a face): idle pictures come 25 a second as from the decoder, generation 0, so the avatar
/// shows them as its idle video; the poster is the same picture, still.
@MainActor final class CallSampleAvatar {
    enum Kind: String, CaseIterable, Sendable {
        /// A 448 x 768 portrait, said ahead in `ready.avatar.video`, with its poster.
        case portrait
        /// A square (a service from before the size), with its poster.
        case square
        /// The portrait's poster only: the video never comes (`starting`).
        case poster
        /// The portrait's video without a poster: the assistant's own picture until it shows.
        case noposter
    }

    let avatar: VoiceAvatar
    private let decoder: CallSampleDecoder

    init(_ kind: Kind) {
        let size = kind == .square ? VoiceAvatarVideoSize(width: 512, height: 512) : VoiceAvatarVideoSize(width: 448, height: 768)
        let decoder = CallSampleDecoder(size: size)
        self.decoder = decoder
        avatar = VoiceAvatar(deps: VoiceAvatarDeps(
            open: { _ in kind == .poster ? nil : CallSampleSocket() },
            send: { _ in },
            playhead: { nil },
            decoder: { onPicture in
                decoder.onPicture = onPicture
                decoder.start()
                return decoder
            },
            clock: SystemVoiceClock(),
            pad: VoicePlatform.isPad,
            fetchPoster: { _ in CallSamplePicture.png(size) },
            posterKey: "sample"))
        let ready = VoiceReady(protocolVersion: 2, features: [VoiceAvatarWire.feature], inputRate: 16000, outputRate: 24000,
                               avatar: VoiceAvatarReady(state: kind == .poster ? .starting : .live, token: "sample",
                                                        poster: kind == .noposter ? nil : "sample-\(kind.rawValue)",
                                                        video: kind == .square ? nil : size))
        avatar.connected(ready)
    }

    func stop() {
        decoder.stop()
        avatar.ended()
    }
}

/// The sample's video socket: open, and silent (the pictures come from `CallSampleDecoder`).
private final class CallSampleSocket: VoiceSocket, @unchecked Sendable {
    func open(_ handler: @escaping @MainActor @Sendable (VoiceSocketEvent) -> Void) {}
    func send(text: String) {}
    func send(data: Data) {}
    func close() {}
}

/// The sample's decoder: a picture 25 times a second, generation 0, on the main actor, while the socket is open.
private final class CallSampleDecoder: VoiceAvatarDecoding, @unchecked Sendable {
    let size: VoiceAvatarVideoSize
    var onPicture: (@MainActor @Sendable (VoiceMediaStamp, VoiceAvatarPicture) -> Void)?
    private var timer: Timer?
    private var frame: Int64 = 0

    init(size: VoiceAvatarVideoSize) {
        self.size = size
    }

    func decode(_ unit: VoiceAvatarAccessUnit) {}
    func reset() {}

    @MainActor func start() {
        guard timer == nil else { return }
        timer = Timer.scheduledTimer(withTimeInterval: 0.04, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.tick() }
        }
    }

    @MainActor func stop() {
        timer?.invalidate()
        timer = nil
    }

    @MainActor private func tick() {
        frame += 1
        guard let buffer = CallSamplePicture.buffer(size, phase: Double(frame) / 25) else { return }
        onPicture?(VoiceMediaStamp(generation: VoiceAvatarWire.idleGeneration, micros: frame * 40_000),
                   VoiceAvatarPicture(buffer: buffer))
    }
}

/// The sample's abstract picture: a teal ground, a pale disc in the upper third and a rounded block under it reaching
/// the foot, three bars in the disc that rise and fall with `phase` (the video's own motion). Shapes only.
nonisolated enum CallSamplePicture {
    static func draw(_ ctx: CGContext, _ size: VoiceAvatarVideoSize, phase: Double) {
        let w = CGFloat(size.width), h = CGFloat(size.height)
        ctx.setFillColor(CGColor(red: 0.0, green: 0.52, blue: 0.56, alpha: 1))
        ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
        // CoreGraphics' origin is the bottom left: the disc sits in the upper part.
        let r = min(w, h) * 0.2
        let centre = CGPoint(x: w / 2, y: h * (h > w ? 0.66 : 0.6))
        ctx.setFillColor(CGColor(gray: 0.93, alpha: 1))
        ctx.fillEllipse(in: CGRect(x: centre.x - r, y: centre.y - r, width: 2 * r, height: 2 * r))
        let block = CGRect(x: w * 0.18, y: -h * 0.05, width: w * 0.64, height: centre.y - r - h * 0.03 + h * 0.05)
        ctx.addPath(CGPath(roundedRect: block, cornerWidth: w * 0.16, cornerHeight: w * 0.16, transform: nil))
        ctx.setFillColor(CGColor(red: 0.95, green: 0.62, blue: 0.2, alpha: 1))
        ctx.fillPath()
        ctx.setFillColor(CGColor(red: 0.0, green: 0.4, blue: 0.44, alpha: 1))
        for i in 0..<3 {
            let level = 0.35 + 0.3 * sin(phase * 2 * .pi * 1.3 + Double(i) * 1.7)
            let bar = CGRect(x: centre.x - r * 0.45 + CGFloat(i) * r * 0.33, y: centre.y - r * 0.4,
                             width: r * 0.2, height: r * CGFloat(level) * 1.2)
            ctx.fill(bar)
        }
    }

    static func buffer(_ size: VoiceAvatarVideoSize, phase: Double) -> CVPixelBuffer? {
        var pb: CVPixelBuffer?
        CVPixelBufferCreate(nil, size.width, size.height, kCVPixelFormatType_32BGRA,
                            [kCVPixelBufferIOSurfacePropertiesKey as String: [String: Any]()] as CFDictionary, &pb)
        guard let pb else { return nil }
        CVPixelBufferLockBaseAddress(pb, [])
        defer { CVPixelBufferUnlockBaseAddress(pb, []) }
        guard let ctx = CGContext(data: CVPixelBufferGetBaseAddress(pb), width: size.width, height: size.height, bitsPerComponent: 8,
                                  bytesPerRow: CVPixelBufferGetBytesPerRow(pb), space: CGColorSpaceCreateDeviceRGB(),
                                  bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue)
        else { return nil }
        draw(ctx, size, phase: phase)
        return pb
    }

    static func png(_ size: VoiceAvatarVideoSize) -> Data? {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let image = UIGraphicsImageRenderer(size: CGSize(width: size.width, height: size.height), format: format).image { context in
            let ctx = context.cgContext
            // UIKit's origin is the top left: flip to draw as CoreGraphics does.
            ctx.translateBy(x: 0, y: CGFloat(size.height))
            ctx.scaleBy(x: 1, y: -1)
            draw(ctx, size, phase: 0)
        }
        return image.pngData()
    }
}
#endif
