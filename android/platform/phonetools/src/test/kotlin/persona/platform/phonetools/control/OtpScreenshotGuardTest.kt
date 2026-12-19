package persona.platform.phonetools.control

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** Where a handed-out verification code is on screen, and what that means for the `observe` screenshot (#29468). */
class OtpScreenshotGuardTest {
    private val code = "640512"

    /** A 1080x2400 screen sent as a 540x1200 screenshot (scale 2). */
    private val shot = ScreenshotPayload("image/jpeg", 540, 1200, 2.0, 2.0, 10, "AAAA")

    private fun screen(elements: List<UiElement>, texts: List<String>, screenshot: ScreenshotPayload? = shot) = ScreenSnapshot(
        snapshotId = "snap-1",
        displayId = 0,
        width = 1080,
        height = 2400,
        topPackage = "com.example.shop",
        elements = elements,
        visibleTexts = texts,
        hasPasswordField = false,
        uiHash = 1L,
        screenshot = screenshot,
    )

    private fun element(ref: String, name: String, bounds: List<Int>, placeholder: String? = null) = UiElement(
        ref = ref,
        role = "text",
        name = name,
        centerX = (bounds.getOrElse(0) { 0 } + bounds.getOrElse(2) { 0 }) / 2,
        centerY = (bounds.getOrElse(1) { 0 } + bounds.getOrElse(3) { 0 }) / 2,
        bounds = bounds,
        placeholder = placeholder,
    )

    private val cart = element("@e1", "Cart", listOf(100, 250, 300, 350))

    @Test
    fun aCodeShownByAnElementIsCoveredOverItsBoundsInScreenshotPixels() {
        val field = element("@e2", code, listOf(100, 850, 900, 950))
        val plan = OtpScreenshotGuard.plan(screen(listOf(cart, field), listOf("Cart", code)), setOf(code))
        // (100, 850, 900, 950) / 2 = (50, 425, 450, 475), padded by 4 and widened to the 16 px JPEG block grid.
        assertEquals(ScreenshotGuardPlan.Cover(listOf(PixelRect(32, 416, 464, 480))), plan)
    }

    @Test
    fun aCodeInsideLongerTextOrWithSeparatorsIsFoundToo() {
        val banner = element("@e3", "ShopApp: your login code is 640 512", listOf(0, 0, 1080, 200))
        val plan = OtpScreenshotGuard.plan(screen(listOf(cart, banner), listOf("Cart", banner.name)), setOf(code))
        assertTrue(plan is ScreenshotGuardPlan.Cover)
        val placeholderOnly = element("@e4", "", listOf(100, 850, 900, 950), placeholder = "Code 640512")
        assertTrue(OtpScreenshotGuard.plan(screen(listOf(placeholderOnly), emptyList()), setOf(code)) is ScreenshotGuardPlan.Cover)
    }

    @Test
    fun aCodeInTextWithoutAnElementIsOmittedNotPartlyCovered() {
        val field = element("@e2", code, listOf(100, 850, 900, 950))
        // Shown once by an element and once in text no element carries: the second place has no bounds.
        val plan = OtpScreenshotGuard.plan(screen(listOf(field), listOf(code, "Your code is $code")), setOf(code))
        assertEquals(ScreenshotGuardPlan.Omit(OtpScreenshotGuard.OMIT_REASON), plan)
    }

    @Test
    fun aCodeSplitAcrossSingleCharacterBoxesIsOmitted() {
        val boxes = code.mapIndexed { i, c -> element("@b$i", c.toString(), listOf(100 + i * 120, 900, 200 + i * 120, 1000)) }
        val plan = OtpScreenshotGuard.plan(screen(boxes.shuffled(), code.map { it.toString() }), setOf(code))
        assertEquals(ScreenshotGuardPlan.Omit(OtpScreenshotGuard.OMIT_REASON), plan)
    }

    @Test
    fun aBannerWithTheWholeCodeDoesNotHideTheBoxesFromTheCheck() {
        // "Your code is 640512" at the top, and the same code typed one character per box below it.
        val banner = element("@e1", "Your code is $code", listOf(40, 120, 1040, 220))
        val boxes = code.mapIndexed { i, c -> element("@b$i", c.toString(), listOf(100 + i * 120, 900, 200 + i * 120, 1000)) }
        val texts = listOf("Your code is $code") + code.map { it.toString() }
        assertEquals(
            "covering the banner alone would leave the code readable in the boxes",
            ScreenshotGuardPlan.Omit(OtpScreenshotGuard.OMIT_REASON),
            OtpScreenshotGuard.plan(screen(listOf(banner) + boxes, texts), setOf(code)),
        )

        // Boxes holding another number do not stop the banner from being covered.
        val other = "917263"
        val otherBoxes = other.mapIndexed { i, c -> element("@b$i", c.toString(), listOf(100 + i * 120, 900, 200 + i * 120, 1000)) }
        val plan = OtpScreenshotGuard.plan(
            screen(listOf(banner) + otherBoxes, listOf("Your code is $code") + other.map { it.toString() }),
            setOf(code),
        )
        assertEquals(ScreenshotGuardPlan.Cover(listOf(PixelRect(16, 48, 528, 128))), plan)
    }

    @Test
    fun anElementWithoutUsableBoundsMeansOmit() {
        val field = element("@e2", code, listOf(100, 850))
        assertEquals(
            ScreenshotGuardPlan.Omit(OtpScreenshotGuard.OMIT_REASON),
            OtpScreenshotGuard.plan(screen(listOf(field), listOf(code)), setOf(code)),
        )
    }

    @Test
    fun withoutTheCodeOnScreenOrWithoutAScreenshotNothingChanges() {
        assertEquals(ScreenshotGuardPlan.Unchanged, OtpScreenshotGuard.plan(screen(listOf(cart), listOf("Cart")), setOf(code)))
        assertEquals(ScreenshotGuardPlan.Unchanged, OtpScreenshotGuard.plan(screen(listOf(cart), listOf("Cart")), emptySet()))
        val field = element("@e2", code, listOf(100, 850, 900, 950))
        assertEquals(
            ScreenshotGuardPlan.Unchanged,
            OtpScreenshotGuard.plan(screen(listOf(field), listOf(code), screenshot = null), setOf(code)),
        )
        // Another number that only shares digits with the code is not the code.
        val price = element("@e5", "64051", listOf(0, 0, 100, 100))
        assertEquals(ScreenshotGuardPlan.Unchanged, OtpScreenshotGuard.plan(screen(listOf(price), listOf("64051")), setOf(code)))
    }
}
