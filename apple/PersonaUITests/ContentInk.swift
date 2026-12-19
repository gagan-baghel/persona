import XCTest

/// How much of the screen's content area, between the top bar and the composer, is not background: what is drawn, not
/// what the model holds. A chat whose upside-down lazy list drew nothing (a work line folded to less than a screen) still
/// reports its rows and its follow state: only the pixels tell it is blank.
enum ContentInk {
    /// Below this share the content area is blank.
    static let blank = 0.004

    /// The share of the content area that is not background, 0…1 (-1: no picture).
    static func of(_ screenshot: XCUIScreenshot) -> Double {
        guard let cg = screenshot.image.cgImage else { return -1 }
        let w = 90, h = 180 // enough to see text, cheap to count
        var px = [UInt8](repeating: 0, count: w * h * 4)
        guard let ctx = CGContext(data: &px, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
                                  space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return -1 }
        ctx.interpolationQuality = .medium
        ctx.draw(cg, in: CGRect(x: 0, y: 0, width: w, height: h))
        // Rows from the top: CGContext's first row is the image's top. The band leaves out the top bar and the composer.
        var lum: [Double] = []
        for y in Int(Double(h) * 0.18)..<Int(Double(h) * 0.80) {
            for x in 0..<w {
                let i = (y * w + x) * 4
                lum.append((0.299 * Double(px[i]) + 0.587 * Double(px[i + 1]) + 0.114 * Double(px[i + 2])) / 255)
            }
        }
        let background = lum.sorted()[lum.count / 2]
        return Double(lum.filter { abs($0 - background) > 0.12 }.count) / Double(lum.count)
    }

    /// The content area's ink now.
    static var now: Double { of(XCUIScreen.main.screenshot()) }
}
