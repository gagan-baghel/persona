import SwiftUI

// A message's pictures, drawn as one block above its bubble (#23286, docs/design/DESIGN_SYSTEM.md "Message bubbles";
// the web's `PhotoGrid.tsx` keeps the same numbers, #21137): a lone picture's box, the tiles' sides, the seams between
// them and the block's edge. A file of their own, away from Theme.swift; Shared/, so the watch and the widgets compile
// them, though they draw no chat.

nonisolated extension Theme.Size {
    /// A lone picture's box: its shape, held between 1:2 and 2:1, fills this square's width or height.
    static let messagePicture: CGFloat = box240
    /// A lone picture whose shape is not known (a path the message carries): a square this side.
    static let messagePictureSquare: CGFloat = box200
    /// A tile's side two to a row: two pictures, or four as 2 × 2.
    static let messagePictureHalf: CGFloat = 130
    /// A tile's side three to a row: three pictures, and five to nine.
    static let messagePictureThird: CGFloat = 104
}

nonisolated extension Theme.Space {
    /// Between a block's pictures: a seam, not a gap.
    static let messagePictureSeam: CGFloat = 3
}

nonisolated extension Theme.Fill {
    /// The hairline around a block of pictures, so a white picture still has an edge on a white page.
    static let messagePictureEdge = Color.primary.opacity(0.1)
}
