import SwiftUI

// A message's pictures on your side of the chat, as one block that is always a tidy rectangle (#23286; the web's
// `PhotoGrid.tsx`, #21136 / #21137; docs/design/DESIGN_SYSTEM.md "Message bubbles"). A row of small squares ran off as
// a strip with uneven gaps; this is the web's block, with its numbers (`MessagePictureTokens.swift`). The pictures from
// the transcript (`SentPhotos`), the paths a message carries (`AttachedImages`) and the ones on a message being sent
// (`PendingBubble`) all use it, so a picture keeps its place when its message lands.

/// Where a message's pictures go in their block. One picture keeps its shape, held between 1:2 and 2:1, in a
/// `messagePicture` box, or is a `messagePictureSquare` square while its shape is unknown; two sit side by side, three in
/// a row, four 2 × 2, five to nine in rows of three, the fuller rows first and every row as wide as the block (5 = 3 + 2).
/// Past nine, the ninth stands for the rest ("+N"). A column narrower than the block narrows it and keeps its shape, so
/// it is never taller than three rows of `messagePictureThird`. Computed from the count and the first picture's shape
/// only: nothing moves as the pictures arrive.
nonisolated struct MessagePictureLayout: Equatable {
    /// The block's size.
    var size: CGSize
    /// Each drawn picture's frame in the block, in the message's order.
    var tiles: [CGRect]
    /// How many pictures the last tile stands for, itself among them ("+N"), when there are more than `mostShown`; 0 when
    /// every picture has a tile.
    var more: Int

    /// The most tiles a block draws; past it the last one stands for the rest, and opens the viewer, where all of them are.
    static let mostShown = 9

    /// The tiles in each row of a block of `count` pictures, the fuller rows first: none for none, at most `mostShown`.
    static func rows(_ count: Int) -> [Int] {
        let shown = min(max(0, count), mostShown)
        guard shown > 1 else { return shown == 1 ? [1] : [] }
        let columns = shown == 2 || shown == 4 ? 2 : 3
        let lines = (shown + columns - 1) / columns
        return (0..<lines).map { shown / lines + ($0 < shown % lines ? 1 : 0) }
    }

    /// A lone picture's box at full size: from its shape (width / height) when known, held between 1:2 and 2:1.
    static func lone(aspect: CGFloat?) -> CGSize {
        let box = Theme.Size.messagePicture
        guard let aspect, aspect.isFinite, aspect > 0 else {
            return CGSize(width: Theme.Size.messagePictureSquare, height: Theme.Size.messagePictureSquare)
        }
        let shape = min(2, max(0.5, aspect))
        return shape >= 1 ? CGSize(width: box, height: (box / shape).rounded()) : CGSize(width: (box * shape).rounded(), height: box)
    }

    /// The block of `count` pictures in a column `column` wide (nil: at its full size); `aspect` is the first picture's
    /// shape, read only when it is alone.
    static func block(count: Int, aspect: CGFloat?, column: CGFloat?) -> MessagePictureLayout {
        let rows = rows(count)
        guard let columns = rows.first else { return MessagePictureLayout(size: .zero, tiles: [], more: 0) }
        if count == 1 {
            let full = lone(aspect: aspect)
            let width = min(full.width, max(1, column ?? full.width))
            let size = CGSize(width: width, height: full.height * width / full.width)
            return MessagePictureLayout(size: size, tiles: [CGRect(origin: .zero, size: size)], more: 0)
        }
        let seam = Theme.Space.messagePictureSeam
        let side = columns == 2 ? Theme.Size.messagePictureHalf : Theme.Size.messagePictureThird
        let seams = CGFloat(columns - 1) * seam
        let full = CGFloat(columns) * side + seams
        // Never so narrow that a tile has no width.
        let width = max(seams + CGFloat(columns), min(full, column ?? full))
        // Every row keeps the full block's shape as it narrows: its height goes down with the width.
        let height = side * width / full
        var tiles: [CGRect] = []
        var y: CGFloat = 0
        for k in rows {
            let w = (width - CGFloat(k - 1) * seam) / CGFloat(k)
            for j in 0..<k { tiles.append(CGRect(x: CGFloat(j) * (w + seam), y: y, width: w, height: height)) }
            y += height + seam
        }
        return MessagePictureLayout(size: CGSize(width: width, height: y - seam), tiles: tiles,
                                    more: count > mostShown ? count - mostShown + 1 : 0)
    }

    /// The pixels a tile's thumbnail is decoded at (`ChatThumbnail.side`, the longer side it fits in): enough for a
    /// picture of `aspect` (width / height; square when unknown, at most 3:1 either way) to fill `tile` at `scale` without
    /// being blown up, and no more.
    static func thumbnailSide(tile: CGSize, aspect: CGFloat?, scale: CGFloat) -> CGFloat {
        let shape = min(3, max(1.0 / 3, aspect.flatMap { $0.isFinite && $0 > 0 ? $0 : nil } ?? 1))
        // Filling the tile: as wide as the tile, or wider when the tile's height decides.
        let width = max(tile.width, tile.height * shape)
        return (max(width, width / shape) * max(1, scale)).rounded(.up)
    }
}

/// One tile of a block, as its caller draws it.
struct MessagePictureSlot {
    /// The picture's index in the message.
    var index: Int
    /// How many pictures this tile stands for, itself among them ("+N" on the ninth of more than nine); 0 otherwise.
    var more: Int
    /// The pixels its thumbnail is decoded at (`ChatThumbnail.side`).
    var pixels: CGFloat

    /// What VoiceOver says for the tile: how many more pictures there are on the ninth of more than nine (it opens the
    /// viewer there), else `picture`.
    func label(_ picture: Text) -> Text {
        more > 0 ? Text("\(more) more images, tap to view") : picture
    }
}

/// A message's pictures as one block on your side (`MessagePictureLayout`), no wider than a bubble can be: the outer
/// corners the card's, a hairline around it, thin seams and small corners inside. `tile` draws each picture's button
/// (its face a `MessagePictureFace`); the block dims the ninth of more than nine under "+N".
struct MessagePictureBlock<Tile: View>: View {
    /// Each picture's shape (width / height), nil when not known; one tile each, at most nine.
    var shapes: [CGFloat?]
    @ViewBuilder var tile: (MessagePictureSlot) -> Tile
    @Environment(\.displayScale) private var scale

    var body: some View {
        let first = shapes.first ?? nil
        let full = MessagePictureLayout.block(count: shapes.count, aspect: first, column: nil)
        let corner = RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous)
        MessagePictureGrid(count: shapes.count, aspect: first) {
            ForEach(full.tiles.indices, id: \.self) { i in
                let more = i == full.tiles.count - 1 ? full.more : 0
                let pixels = MessagePictureLayout.thumbnailSide(tile: full.tiles[i].size, aspect: shapes[i], scale: scale)
                tile(MessagePictureSlot(index: i, more: more, pixels: pixels))
                    .overlay { if more > 0 { MorePicturesMark(count: more) } }
                    .clipShape(.rect(cornerRadius: shapes.count > 1 ? Theme.Radius.thumbnail : 0))
            }
        }
        .clipShape(corner)
        .overlay(corner.strokeBorder(Theme.Fill.messagePictureEdge, lineWidth: Theme.Size.hairline).allowsHitTesting(false))
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, UserBubbleGutterLayout.gutter)
    }
}

/// A tile's face: the well's color, its picture filling it and cut to it. Taps and VoiceOver's frame stay on the tile:
/// the picture filling it is laid out past it (a tall or wide picture, by its whole length), and a clip limits only
/// what is drawn, not its taps (#18234).
struct MessagePictureFace<Picture: View>: View {
    @ViewBuilder var picture: Picture

    var body: some View {
        Theme.Fill.chip
            .overlay { picture }
            .clipped()
            .contentShape([.interaction, .accessibility], .rect)
    }
}

/// "+N" over the ninth tile of more than nine. The tile's button says it to VoiceOver.
private struct MorePicturesMark: View {
    var count: Int

    var body: some View {
        ZStack {
            Theme.Fill.morePictures
            Text(verbatim: "+\(count)")
                .font(Theme.Font.title)
                .foregroundStyle(.white)
                .lineLimit(1)
                .minimumScaleFactor(0.5)
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

/// Places a block's tiles where `MessagePictureLayout` puts them in the width it is offered: their final size before
/// any picture arrives.
private struct MessagePictureGrid: Layout {
    var count: Int
    var aspect: CGFloat?

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        MessagePictureLayout.block(count: count, aspect: aspect, column: proposal.width).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let block = MessagePictureLayout.block(count: count, aspect: aspect, column: bounds.width)
        for (view, frame) in zip(subviews, block.tiles) {
            view.place(at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY), proposal: ProposedViewSize(frame.size))
        }
    }
}
