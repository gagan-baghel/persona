import CoreGraphics
import Foundation

/// Where a call's talking-head avatar goes and how large it is (#30533, docs/apple/calls.md "The avatar's video";
/// the web's `avatar-layout.ts` follows the same rules): which place each display mode takes on this page, and the maths
/// that fits a picture of any shape (the service's portrait, an older service's square, a size nobody said yet) into
/// each place. Pure: no views, so the layout is tested as numbers.
nonisolated enum VoiceAvatarLayout {
    /// Where the avatar's box draws.
    enum Place: Equatable, Sendable {
        /// Over the whole call page, behind its words and controls (Full Screen).
        case cover
        /// A strip at the top of the page over its words: a phone's Side by Side, and its Full Screen while the page
        /// needs the room (a card waiting for an answer, the keyboard up).
        case banner
        /// A column beside the words and controls, as tall as the page (Side by Side on a wide page: an iPad turned).
        case column
        /// No box: the assistant's own round picture (Voice Only, or nothing of the avatar to show).
        case none
    }

    /// The shape a box is laid out by (width over height): the decoded pictures' size once one showed, else the size the
    /// extension said to expect, else a square (an older service, or none said yet).
    static func aspect(decoded: VoiceAvatarVideoSize?, announced: VoiceAvatarVideoSize?) -> Double {
        for size in [decoded, announced] {
            if let size, size.width > 0, size.height > 0 { return size.aspect }
        }
        return 1
    }

    /// A page this much wider than tall or more lays Side by Side out as a column; a narrower one as a banner.
    static let columnFrom: CGFloat = 1.05

    /// The place `mode` takes on a page of `page` size; `needsRoom`: a card waits for an answer or the keyboard is up, and
    /// a phone's Full Screen gives the page back for it (the banner) until it is over.
    static func place(_ mode: VoiceAvatarMode, page: CGSize, needsRoom: Bool) -> Place {
        guard mode != .voice else { return .none }
        let wide = page.height > 0 && page.width >= page.height * columnFrom
        if wide { return mode == .full && !needsRoom ? .cover : .column }
        return mode == .full && !needsRoom ? .cover : .banner
    }

    /// The place the call shows its avatar in: none on a call without one negotiated, or with nothing of it to show
    /// (`video`: the video is possible, motion allowed and the avatar not off; `poster`: a poster is named and has not
    /// failed); else `place(_:page:needsRoom:)`. Voice Only, or nothing to show, is the page without a box: the
    /// assistant's own round picture, as on a call without an avatar.
    static func shownPlace(_ mode: VoiceAvatarMode, negotiated: Bool, video: Bool, poster: Bool, page: CGSize,
                           needsRoom: Bool) -> Place {
        guard negotiated, video || poster else { return .none }
        return place(mode, page: page, needsRoom: needsRoom)
    }

    /// Filling a page may cut at most this share off the picture's width or height; past it the whole picture shows,
    /// centred on its backdrop. A phone's full screen (about 9:19.5) cuts about a fifth off the sides of a 7:12 portrait,
    /// as a video call does; a square would lose more than half and shows whole.
    static let fillCropMax = 0.25

    /// A picture of `aspect` over a box of `area`, centred: filling it when that cuts at most `cropMax` off it, else
    /// whole (aspect-fit) with the box's backdrop around it. In the box's points; the box clips what passes its edges.
    static func cover(_ area: CGSize, aspect: Double, cropMax: Double = fillCropMax) -> CGRect {
        guard area.width > 0, area.height > 0 else { return .zero }
        let a = CGFloat(aspect > 0 && aspect.isFinite ? aspect : 1)
        let fillHeight = max(area.height, area.width / a)
        let fillWidth = fillHeight * a
        let cut = max(1 - area.width / fillWidth, 1 - area.height / fillHeight)
        if cut <= cropMax + 1e-9 { return centred(CGSize(width: fillWidth, height: fillHeight), in: area) }
        return fit(area, aspect: aspect)
    }

    /// A picture of `aspect` whole inside `area`, centred.
    static func fit(_ area: CGSize, aspect: Double) -> CGRect {
        guard area.width > 0, area.height > 0 else { return .zero }
        let a = CGFloat(aspect > 0 && aspect.isFinite ? aspect : 1)
        let height = min(area.height, area.width / a)
        return centred(CGSize(width: height * a, height: height), in: area)
    }

    /// A banner shows a portrait from its top down to this share of its height: the face and shoulders.
    static let bannerShown: CGFloat = 0.58
    /// A banner's share of the page's height.
    static let bannerShare: CGFloat = 0.4

    /// A banner's picture: a portrait cut from its top down to its face and shoulders (`bannerShown` of it), centred
    /// across with the backdrop on its sides; a square or wider picture (framed on the face already), or a portrait the
    /// banner shows whole anyway, shows whole and centred.
    static func banner(_ area: CGSize, aspect: Double) -> CGRect {
        guard area.width > 0, area.height > 0 else { return .zero }
        let a = CGFloat(aspect > 0 && aspect.isFinite ? aspect : 1)
        guard a < 1 else { return fit(area, aspect: aspect) }
        var height = area.height / bannerShown
        var width = height * a
        if width > area.width {
            width = area.width
            height = width / a
        }
        if height <= area.height { return centred(CGSize(width: width, height: height), in: area) }
        return CGRect(x: (area.width - width) / 2, y: 0, width: width, height: height)
    }

    /// The column's share of a wide page's width beside the words and controls.
    static let columnMin: CGFloat = 0.3
    static let columnMax: CGFloat = 0.4

    /// The column's width on a page `width` wide whose column is `height` tall: as wide as the picture is at that height,
    /// kept between `columnMin` and `columnMax` of the page (a portrait fills it; a square shows whole in a column 40%
    /// wide).
    static func columnWidth(page width: CGFloat, height: CGFloat, aspect: Double) -> CGFloat {
        guard width > 0, height > 0 else { return 0 }
        let a = CGFloat(aspect > 0 && aspect.isFinite ? aspect : 1)
        return min(width * columnMax, max(width * columnMin, height * a)).rounded(.down)
    }

    /// The column's height for a picture of `aspect` in a column `width` wide with `room` to grow into: as tall as the
    /// picture is at that width, at most the room, so the box has the picture's shape (a square video in a tall column
    /// is a square box, the page under it, never a square floating in a tall grey panel).
    static func columnHeight(width: CGFloat, room: CGFloat, aspect: Double) -> CGFloat {
        guard width > 0, room > 0 else { return 0 }
        let a = CGFloat(aspect > 0 && aspect.isFinite ? aspect : 1)
        return min(room, (width / a).rounded(.down))
    }

    private static func centred(_ size: CGSize, in area: CGSize) -> CGRect {
        CGRect(x: (area.width - size.width) / 2, y: (area.height - size.height) / 2, width: size.width, height: size.height)
    }
}
