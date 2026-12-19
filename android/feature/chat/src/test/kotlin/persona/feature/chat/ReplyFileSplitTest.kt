package persona.feature.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Pure-logic tests for [ReplyFileSplit] and [replyPathsInText] (#25541 / #25663), mirroring iOS `ReplyFileSplitTests`
 * and web `ReplyFileList`.
 */
class ReplyFileSplitTest {
    @Test fun picturesBecomeThumbnailsAndTheRestStayChips() {
        val split = ReplyFileSplit.split(
            chips = listOf("/w/home.png", "/w/demo.mp4", "/w/shot.JPG", "/w/run.csv"),
            documents = emptyList(),
        )
        assertEquals(listOf("/w/home.png", "/w/shot.JPG"), split.pictures)
        assertEquals(listOf("/w/demo.mp4", "/w/run.csv"), split.chips)
        assertEquals(2, split.count)
    }

    @Test fun onlyPicturesHaveNothingToFold() {
        val split = ReplyFileSplit.split(
            chips = listOf("/w/a.png", "/w/b.png", "/w/c.webp"),
            documents = emptyList(),
        )
        assertEquals(3, split.pictures.size)
        assertEquals(0, split.count)
        assertFalse(split.folds)
        assertFalse(split.showsFiles(unfolded = false))
        assertFalse(split.isEmpty)
    }

    @Test fun oneOtherFileShowsWithoutAFold() {
        val split = ReplyFileSplit.split(
            chips = listOf("/w/chart.png"),
            documents = listOf("/w/report.pdf"),
        )
        assertEquals(listOf("/w/chart.png"), split.pictures)
        assertEquals(listOf("/w/report.pdf"), split.documents)
        assertEquals(1, split.count)
        assertFalse(split.folds)
        assertTrue(split.showsFiles(unfolded = false))
    }

    @Test fun twoOrMoreOtherFilesFoldUntilOpened() {
        val split = ReplyFileSplit.split(
            chips = listOf("/w/chart.png", "/w/run.csv"),
            documents = listOf("/w/report.pdf"),
        )
        assertEquals(2, split.count)
        assertTrue(split.folds)
        assertFalse(split.showsFiles(unfolded = false))
        assertTrue(split.showsFiles(unfolded = true))
    }

    @Test fun theFoldCountsWhatItOpens() {
        val docs = (1..8).map { "/w/doc-$it.pdf" }
        val chips = (1..9).map { "/w/log-$it.txt" }
        val split = ReplyFileSplit.split(chips = chips, documents = docs)
        assertEquals(ReplyFileSplit.MOST_EACH, split.chips.size)
        assertEquals(ReplyFileSplit.MOST_EACH, split.documents.size)
        assertEquals(ReplyFileSplit.MOST_EACH * 2, split.count)
    }

    @Test fun picturesStopAtEightAndTheRestAreChips() {
        val pictures = (1..10).map { "/w/shot-$it.png" }
        val split = ReplyFileSplit.split(chips = pictures, documents = emptyList())
        assertEquals(pictures.take(ReplyFileSplit.MOST_PICTURES), split.pictures)
        assertEquals(pictures.drop(ReplyFileSplit.MOST_PICTURES), split.chips)
        assertEquals(2, split.count)
        assertTrue(split.folds)
    }

    @Test fun aPictureWithoutAThumbnailIsAChipAgain() {
        val split = ReplyFileSplit.split(
            chips = listOf("/w/home.png", "/w/broken.png", "/w/run.csv"),
            documents = emptyList(),
            failed = setOf("/w/broken.png"),
        )
        assertEquals(listOf("/w/home.png"), split.pictures)
        assertEquals(listOf("/w/broken.png", "/w/run.csv"), split.chips)
        assertTrue(split.folds)
    }

    @Test fun nothingThereDrawsNothing() {
        assertTrue(ReplyFileSplit.split(chips = emptyList(), documents = emptyList()).isEmpty)
    }

    @Test fun withoutFileThumbFeatureAllPicturesDegradeToChips() {
        val split = ReplyFileSplit.fromPaths(
            paths = listOf("/w/home.png", "/w/settings.png", "/w/report.pdf"),
            thumbnailsAvailable = false,
        )
        assertTrue(split.pictures.isEmpty())
        assertEquals(listOf("/w/home.png", "/w/settings.png"), split.chips)
        assertEquals(listOf("/w/report.pdf"), split.documents)
        assertEquals(3, split.count)
        assertTrue(split.folds)
    }

    @Test fun fromPathsPreservesOrderAcrossPicturesChipsAndDocuments() {
        val paths = listOf(
            "/w/usage-chart.png",
            "/w/q4-report.pdf",
            "/w/summary.docx",
            "/w/stations.csv",
            "/w/attachments.zip",
            "/w/home-dark.webp",
        )
        val split = ReplyFileSplit.fromPaths(paths)
        assertEquals(listOf("/w/usage-chart.png", "/w/home-dark.webp"), split.pictures)
        assertEquals(listOf("/w/stations.csv", "/w/attachments.zip"), split.chips)
        assertEquals(listOf("/w/q4-report.pdf", "/w/summary.docx"), split.documents)
        assertEquals(4, split.count)
    }

    @Test fun directoriesAreNeverClassifiedAsPictures() {
        assertFalse(ReplyFileSplit.isPicture("/w/shots.png/"))
        assertFalse(ReplyFileSplit.isPicture("/w/.png"))
        assertTrue(ReplyFileSplit.isPicture("/w/shot.HEIC"))
        assertTrue(ReplyFileSplit.isPicture("/w/photo.avif"))
    }

    @Test fun replyPathsInTextKeepsEightScreenshotsAndMoreFromCodeFences() {
        val shots = (1..8).map { "/Users/me/code/weather/shots/shot-$it.png" }
        val reply = "Eight screenshots:\n\n```\n${shots.joinToString("\n")}\n```"
        val extracted = replyPathsInText(reply)
        assertEquals(shots, extracted)
        assertEquals(shots, messageModel(reply, user = false).files)
    }
}
