import Foundation
import Testing
@testable import Persona

/// Which of an answer's files show how (#25541, `ReplyFileSplit`, drawn by `ReplyFileRows`): pictures as thumbnails, the
/// other files as chips and document cards, two or more of those folded into one row, the web's `ReplyFileList` rule.
struct ReplyFileSplitTests {
    @Test func picturesBecomeThumbnailsAndTheRestStayChips() {
        let split = ReplyFileSplit(chips: ["/w/home.png", "/w/demo.mp4", "/w/shot.JPG", "/w/run.csv"], documents: [])
        #expect(split.pictures == ["/w/home.png", "/w/shot.JPG"])
        #expect(split.chips == ["/w/demo.mp4", "/w/run.csv"])
        #expect(split.count == 2)
    }

    @Test func onlyPicturesHaveNothingToFold() {
        let split = ReplyFileSplit(chips: ["/w/a.png", "/w/b.png", "/w/c.webp"], documents: [])
        #expect(split.pictures.count == 3)
        #expect(split.count == 0)
        #expect(!split.folds)
        #expect(!split.showsFiles(unfolded: false))
        #expect(!split.isEmpty)
    }

    @Test func oneOtherFileShowsWithoutAFold() {
        let split = ReplyFileSplit(chips: ["/w/chart.png"], documents: ["/w/report.pdf"])
        #expect(split.pictures == ["/w/chart.png"])
        #expect(split.documents == ["/w/report.pdf"])
        #expect(!split.folds)
        #expect(split.showsFiles(unfolded: false))
    }

    @Test func twoOrMoreOtherFilesFoldUntilOpened() {
        let split = ReplyFileSplit(chips: ["/w/chart.png", "/w/run.csv"], documents: ["/w/report.pdf"])
        #expect(split.count == 2)
        #expect(split.folds)
        #expect(!split.showsFiles(unfolded: false))
        #expect(split.showsFiles(unfolded: true))
    }

    @Test func theFoldCountsWhatItOpens() {
        let docs = (1...8).map { "/w/doc-\($0).pdf" }
        let chips = (1...9).map { "/w/log-\($0).txt" }
        let split = ReplyFileSplit(chips: chips, documents: docs)
        #expect(split.chips.count == ReplyFileSplit.mostEach)
        #expect(split.documents.count == ReplyFileSplit.mostEach)
        #expect(split.count == ReplyFileSplit.mostEach * 2)
    }

    @Test func picturesStopAtEightAndTheRestAreChips() {
        let pictures = (1...10).map { "/w/shot-\($0).png" }
        let split = ReplyFileSplit(chips: pictures, documents: [])
        #expect(split.pictures == Array(pictures.prefix(ReplyFileSplit.mostPictures)))
        #expect(split.chips == Array(pictures.suffix(2)))
    }

    @Test func aPictureWithoutAThumbnailIsAChipAgain() {
        let split = ReplyFileSplit(chips: ["/w/home.png", "/w/broken.png", "/w/run.csv"], documents: [], failed: ["/w/broken.png"])
        #expect(split.pictures == ["/w/home.png"])
        #expect(split.chips == ["/w/broken.png", "/w/run.csv"])
        #expect(split.folds)
    }

    @Test func nothingThereDrawsNothing() {
        #expect(ReplyFileSplit(chips: [], documents: []).isEmpty)
    }
}
