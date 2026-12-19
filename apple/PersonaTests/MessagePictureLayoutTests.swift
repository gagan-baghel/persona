import CoreGraphics
import Testing
@testable import Persona

/// A message's pictures as one block (#23286, the web's `PhotoGrid.test.tsx` from #21137): its rows for every count from
/// 1 to 25, the lone picture's box, "+N" on the ninth past nine, the block narrowing with its column, and the size each
/// tile's thumbnail is decoded at.
struct MessagePictureLayoutTests {
    private let seam = Theme.Space.messagePictureSeam

    @Test func everyCountIsFullRowsTheFullerFirstNeverLongerThanThreeAndAtMostNineDrawn() {
        let expected: [Int: [Int]] = [1: [1], 2: [2], 3: [3], 4: [2, 2], 5: [3, 2], 6: [3, 3], 7: [3, 2, 2], 8: [3, 3, 2], 9: [3, 3, 3]]
        #expect(MessagePictureLayout.rows(0).isEmpty)
        for n in 1...25 {
            let rows = MessagePictureLayout.rows(n)
            #expect(rows == expected[min(n, 9)], "\(n) pictures")
            #expect(rows.reduce(0, +) == min(n, 9))
            let block = MessagePictureLayout.block(count: n, aspect: nil, column: nil)
            #expect(block.tiles.count == min(n, 9))
            // Never taller or wider than three rows of 104 (318 pt).
            #expect(block.size.height <= 318 && block.size.width <= 318, "\(n) pictures: \(block.size)")
            #expect(block.more == (n > 9 ? n - 8 : 0), "\(n) pictures")
        }
    }

    @Test func blocksAtFullSizeAreTheWebsNumbers() {
        // Two (and four) 130 pt to a row, three and more 104 pt, 3 pt seams.
        let two = MessagePictureLayout.block(count: 2, aspect: nil, column: nil)
        #expect(two.size == CGSize(width: 263, height: 130))
        #expect(two.tiles == [CGRect(x: 0, y: 0, width: 130, height: 130), CGRect(x: 133, y: 0, width: 130, height: 130)])
        #expect(MessagePictureLayout.block(count: 3, aspect: nil, column: nil).size == CGSize(width: 318, height: 104))
        #expect(MessagePictureLayout.block(count: 4, aspect: nil, column: nil).size == CGSize(width: 263, height: 263))
        #expect(MessagePictureLayout.block(count: 9, aspect: nil, column: nil).size == CGSize(width: 318, height: 318))
        // Five: a row of three over a row of two, each as wide as the block.
        let five = MessagePictureLayout.block(count: 5, aspect: nil, column: nil)
        #expect(five.size == CGSize(width: 318, height: 211))
        #expect(five.tiles.map(\.width) == [104, 104, 104, 157.5, 157.5])
        #expect(five.tiles.map(\.minY) == [0, 0, 0, 107, 107])
        #expect(five.tiles.last?.maxX == 318)
    }

    @Test func aLonePictureKeepsItsShapeBetweenOneToTwoAndTwoToOneInA240BoxAndIsASquareWhileItIsUnknown() {
        #expect(MessagePictureLayout.lone(aspect: 16.0 / 10) == CGSize(width: 240, height: 150))
        #expect(MessagePictureLayout.lone(aspect: 9 / 19.5) == CGSize(width: 120, height: 240))
        #expect(MessagePictureLayout.lone(aspect: 5) == CGSize(width: 240, height: 120))
        #expect(MessagePictureLayout.lone(aspect: 1) == CGSize(width: 240, height: 240))
        #expect(MessagePictureLayout.lone(aspect: nil) == CGSize(width: 200, height: 200))
        #expect(MessagePictureLayout.lone(aspect: 0) == CGSize(width: 200, height: 200))
        let one = MessagePictureLayout.block(count: 1, aspect: 2, column: nil)
        #expect(one.size == CGSize(width: 240, height: 120) && one.tiles == [CGRect(x: 0, y: 0, width: 240, height: 120)] && one.more == 0)
    }

    @Test func thirteenDrawNineTheNinthStandingForFive() {
        let block = MessagePictureLayout.block(count: 13, aspect: nil, column: nil)
        #expect(block.tiles.count == 9)
        #expect(block.more == 5)
        #expect(MessagePictureLayout.block(count: 9, aspect: nil, column: nil).more == 0)
        #expect(MessagePictureLayout.block(count: 10, aspect: nil, column: nil).more == 2)
    }

    @Test func aNarrowColumnNarrowsTheBlockAndKeepsItsShape() {
        // Three in a 200 pt column: 200 wide, each row as tall as the full block's shape gives.
        let three = MessagePictureLayout.block(count: 3, aspect: nil, column: 200)
        #expect(three.size.width == 200)
        #expect(abs(three.size.height - 104 * 200 / 318) < 0.001)
        #expect(abs(three.tiles[2].maxX - 200) < 0.001)
        #expect(abs(three.tiles[1].minX - three.tiles[0].maxX - seam) < 0.001)
        // A lone picture in a column narrower than its box.
        let one = MessagePictureLayout.block(count: 1, aspect: 16.0 / 10, column: 160)
        #expect(one.size == CGSize(width: 160, height: 100))
        // A wider column than the block leaves it at its full size.
        #expect(MessagePictureLayout.block(count: 4, aspect: nil, column: 1000).size == CGSize(width: 263, height: 263))
        // Nothing breaks in a column too narrow for it: every tile keeps a width.
        #expect(MessagePictureLayout.block(count: 9, aspect: nil, column: 0).tiles.allSatisfy { $0.width > 0 })
        #expect(MessagePictureLayout.block(count: 0, aspect: nil, column: 300) == MessagePictureLayout(size: .zero, tiles: [], more: 0))
    }

    @Test func aThumbnailIsDecodedLargeEnoughToFillItsTileAndNoLarger() {
        let square = CGSize(width: 104, height: 104)
        // A square picture in a square tile: the tile's pixels.
        #expect(MessagePictureLayout.thumbnailSide(tile: square, aspect: 1, scale: 3) == 312)
        #expect(MessagePictureLayout.thumbnailSide(tile: square, aspect: nil, scale: 3) == 312)
        // A landscape one fills it by its height: its longer side is 1.6 times the tile.
        #expect(MessagePictureLayout.thumbnailSide(tile: square, aspect: 1.6, scale: 3) == 500)
        // A portrait one by its width.
        #expect(MessagePictureLayout.thumbnailSide(tile: square, aspect: 0.5, scale: 2) == 416)
        // A lone picture's box is its shape: its own size.
        #expect(MessagePictureLayout.thumbnailSide(tile: CGSize(width: 240, height: 150), aspect: 1.6, scale: 3) == 720)
        // A very long one stops at 3:1.
        #expect(MessagePictureLayout.thumbnailSide(tile: square, aspect: 10, scale: 1) == 312)
    }
}
