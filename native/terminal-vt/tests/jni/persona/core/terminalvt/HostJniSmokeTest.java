package persona.core.terminalvt;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;

import static persona.core.terminalvt.NativeTerminalVt.*;

public final class HostJniSmokeTest {
    private static void check(boolean condition, String message) {
        if (!condition) {
            throw new AssertionError(message);
        }
    }

    private static void expect(Class<? extends RuntimeException> type, Runnable action) {
        try {
            action.run();
        } catch (RuntimeException error) {
            if (type.isInstance(error)) {
                return;
            }
            throw error;
        }
        throw new AssertionError("Expected " + type.getSimpleName());
    }

    private static ByteBuffer unpack(byte[] bytes) {
        check(bytes.length >= 40, "snapshot header");
        ByteBuffer data = ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN);
        check(data.getInt(0) == 0x54565450 && data.getShort(4) == 1, "snapshot magic and version");
        check(bytes.length == 40L + 12L * data.getInt(20) + 28L * data.getInt(24)
                + 8L * data.getInt(28) + data.getInt(32), "snapshot section lengths");
        return data;
    }

    private static byte[] feed(long handle, String text, boolean ack) {
        byte[] input = ("_" + text + "_").getBytes(StandardCharsets.UTF_8);
        return nativeFeedAndSnapshot(handle, input, 1, input.length - 2, ack);
    }

    private static void firstCell(ByteBuffer data, int width, String grapheme) {
        int cell = 40 + 12 * data.getInt(20);
        int pool = cell + 28 * data.getInt(24) + 8 * data.getInt(28);
        int start = pool + data.getInt(cell + 20);
        check(data.get(cell + 2) == width, "first cell width");
        check(new String(data.array(), start, data.getInt(cell + 24), StandardCharsets.UTF_8).equals(grapheme),
                "first cell grapheme");
    }

    public static void main(String[] args) {
        System.load(args[0]);
        check(nativeAbiVersion() == 1, "native ABI");
        expect(IllegalArgumentException.class, () -> nativeCreate(0, 80, 0));
        long handle = nativeCreate(120, 80, 100);
        check(handle != 0, "create");
        try {
            ByteBuffer initial = unpack(nativeSnapshot(handle, true));
            check(initial.get(6) == 2 && initial.getInt(20) == 80, "initial full snapshot");
            byte[] dirty = feed(handle, "A\u001b[66;1HB\u001b[80;1HC", false);
            ByteBuffer partial = unpack(dirty);
            check(partial.get(6) == 1 && partial.getInt(20) == 3, "exact partial row count");
            check(partial.getInt(40) == 0 && partial.getInt(52) == 65 && partial.getInt(64) == 79, "dirty row IDs");
            check(Arrays.equals(dirty, nativeSnapshot(handle, true)), "pending dirty rows survive peek");
            check(unpack(nativeSnapshot(handle, true)).getInt(20) == 0, "acknowledged snapshot is clean");

            nativeReset(handle);
            byte[] cjk = "中".getBytes(StandardCharsets.UTF_8);
            nativeFeed(handle, cjk, 0, 1);
            firstCell(unpack(nativeFeedAndSnapshot(handle, cjk, 1, 2, true)), 2, "中");
            ByteBuffer alt = unpack(feed(handle, "\u001b[?1049h\u001b[HV", true));
            check(alt.get(7) == 1, "alternate screen");
            firstCell(alt, 1, "V");
            ByteBuffer restored = unpack(feed(handle, "\u001b[?1049l", true));
            check(restored.get(7) == 0, "restored primary screen");
            firstCell(restored, 2, "中");

            expect(IndexOutOfBoundsException.class, () -> nativeFeed(handle, cjk, -1, 0));
            expect(IndexOutOfBoundsException.class, () -> nativeFeed(handle, cjk, 0, -1));
            expect(IndexOutOfBoundsException.class, () -> nativeFeed(handle, cjk, 4, 0));
            expect(IndexOutOfBoundsException.class, () -> nativeFeedAndSnapshot(handle, cjk, 2, Integer.MAX_VALUE, true));
            expect(NullPointerException.class, () -> nativeFeed(handle, null, 0, 0));
            nativeFeed(handle, cjk, 3, 0);
            nativeResize(handle, 125, 81);
            ByteBuffer resized = unpack(nativeSnapshot(handle, true));
            check(resized.getShort(8) == 125 && resized.getShort(10) == 81, "resize");
        } finally {
            nativeDestroy(handle);
        }
        expect(IllegalStateException.class, () -> nativeDestroy(handle));
        expect(IllegalStateException.class, () -> nativeSnapshot(handle, true));
        System.out.println("JNI (-Xcheck:jni) ABI, single-crossing feed/snapshot, 80-row dirty tracking, UTF-8, alternate screen, bounds, resize, reset, and destroy: PASS");
    }
}
