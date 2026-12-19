import CoreGraphics
import Foundation
import ImageIO
import UIKit

// The avatar's poster on the app's side (#30533, docs/assistant/voice.md 5.13 "Poster"): the portrait the avatar
// service renders now, which the call shows in the video's place whenever it has no video (before the first picture,
// a stall, a reply spoken as PCM, a cut-off, starting or off, and where the device shows none: Reduce Motion, Low Power
// Mode). `ready.avatar` and every `avatar` frame name its version; `VoiceAvatar` fetches it once per version through the
// hub (`GET …/avatar/poster`), decodes it here off the main actor, and keeps the last one per extension for the next
// call. Pure but for the decode: the call screen only draws what it is given.

/// A decoded poster, ready to draw: its picture (decoded for display, so the first frame never waits for it), its size
/// in pixels and the colour of its edge (the avatar's flat backdrop, which the box shows around a picture it fits
/// rather than fills, so a picture whose shape is not the box's shows no bars).
nonisolated struct VoiceAvatarPosterImage: @unchecked Sendable, Equatable {
    /// Its version (the wire's): two posters are the same picture when their versions are.
    let version: String
    let image: UIImage
    let size: VoiceAvatarVideoSize
    /// The edge's mean colour, sRGB 0…1; nil where it could not be read (a transparent edge).
    let backdrop: VoiceAvatarBackdrop?

    static func == (a: VoiceAvatarPosterImage, b: VoiceAvatarPosterImage) -> Bool { a.version == b.version }

    /// At most this many pixels on its longer side once decoded for the screen: a phone's full screen at 3x is about
    /// 2,600; the wire allows 4,096.
    static let maxPixels = 2400

    /// `data` decoded for display (scaled down to `maxPixels`), with its edge colour; nil for bytes that are no picture.
    static func decode(_ data: Data, version: String) async -> VoiceAvatarPosterImage? {
        await Task.detached(priority: .userInitiated) { () -> VoiceAvatarPosterImage? in
            guard let source = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
            let options: [CFString: Any] = [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceShouldCacheImmediately: true,
                kCGImageSourceThumbnailMaxPixelSize: maxPixels,
            ]
            guard let cg = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary), cg.width > 0, cg.height > 0
            else { return nil }
            let size = VoiceAvatarVideoSize(width: cg.width, height: cg.height)
            return VoiceAvatarPosterImage(version: version, image: UIImage(cgImage: cg), size: size, backdrop: edge(cg))
        }.value
    }

    /// The mean colour of the picture's top row and of its sides down to three quarters of its height, drawn at 16 x 16:
    /// on a portrait the foot is the body, not the backdrop (as the web reads it, #30477). Nil when too little of that
    /// edge is opaque to say.
    static func edge(_ image: CGImage) -> VoiceAvatarBackdrop? {
        let n = 16
        var pixels = [UInt8](repeating: 0, count: n * n * 4)
        let drawn: Bool = pixels.withUnsafeMutableBytes { raw in
            guard let ctx = CGContext(data: raw.baseAddress, width: n, height: n, bitsPerComponent: 8, bytesPerRow: n * 4,
                                      space: CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB(),
                                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return false }
            ctx.interpolationQuality = .medium
            ctx.draw(image, in: CGRect(x: 0, y: 0, width: n, height: n))
            return true
        }
        guard drawn else { return nil }
        var r = 0.0, g = 0.0, b = 0.0, count = 0.0
        // Rows from the top: the bitmap's first row is the picture's top.
        for y in 0..<n {
            for x in 0..<n {
                let top = y == 0
                let side = (x == 0 || x == n - 1) && y < n * 3 / 4
                guard top || side else { continue }
                let i = (y * n + x) * 4
                let alpha = Double(pixels[i + 3])
                guard alpha >= 200 else { continue }
                r += Double(pixels[i]) / alpha
                g += Double(pixels[i + 1]) / alpha
                b += Double(pixels[i + 2]) / alpha
                count += 1
            }
        }
        guard count >= Double(n) else { return nil }
        return VoiceAvatarBackdrop(red: min(1, r / count), green: min(1, g / count), blue: min(1, b / count))
    }
}

/// A colour in sRGB components 0…1 (the poster's edge), drawn by the call screen as the box's backdrop.
nonisolated struct VoiceAvatarBackdrop: Equatable, Sendable {
    var red: Double
    var green: Double
    var blue: Double

    /// How light it reads (Rec. 709 luma): the words over it go dark or light by it where they sit on it alone.
    var luma: Double { 0.2126 * red + 0.7152 * green + 0.0722 * blue }
}

/// Where a call's poster is (#30533): none named (or the extension has none any more); named, its picture still on its
/// way (the box shows its plain backdrop then, not the app's own avatar); ready; or it did not load (the app's own
/// avatar, as without a poster).
nonisolated enum VoiceAvatarPosterState: Equatable, Sendable {
    case none
    case loading
    case ready(VoiceAvatarPosterImage)
    case failed

    var image: VoiceAvatarPosterImage? { if case .ready(let image) = self { image } else { nil } }

    /// The box shows a poster or its backdrop: a version is named and has not failed.
    var covers: Bool {
        switch self {
        case .loading, .ready: true
        case .none, .failed: false
        }
    }
}
