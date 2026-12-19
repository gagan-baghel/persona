package persona.core.designsystem

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ViewerBytesTest {
    private fun bytes(size: Int) = ByteArray(size) { 1 }

    @Test fun evictsTheLeastRecentlyUsedPictureByByteBudget() {
        val cache = ViewerBytes(limitBytes = 10)
        cache["a"] = bytes(6)
        cache["b"] = bytes(6)
        assertNull(cache["a"])
        assertArrayEquals(bytes(6), cache["b"])

        cache["a"] = bytes(4)
        cache["b"] // Touch b; adding c should evict a first if a is older? b was touched after a, so a is eldest.
        cache["c"] = bytes(4)
        assertNull(cache["a"])
        assertArrayEquals(bytes(6), cache["b"])
        assertArrayEquals(bytes(4), cache["c"])
    }

    @Test fun replacingAPictureDoesNotChargeItsOldBytesTwice() {
        val cache = ViewerBytes(limitBytes = 10)
        cache["a"] = bytes(6)
        cache["a"] = bytes(4)
        cache["b"] = bytes(6)
        assertArrayEquals(bytes(4), cache["a"])
        assertArrayEquals(bytes(6), cache["b"])
    }

    @Test fun oversizedPicturesAreNotRetained() {
        val cache = ViewerBytes(limitBytes = 10)
        cache["big"] = bytes(11)
        assertNull(cache["big"])

        cache["big"] = bytes(4)
        cache["big"] = bytes(11)
        assertNull(cache["big"])
    }
}
