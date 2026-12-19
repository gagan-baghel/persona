package persona.core.terminalvt;

/** Static JNI entry points of libpersona_terminal_vt (ABI v1). */
public final class NativeTerminalVt {
    private static boolean loaded;

    private NativeTerminalVt() {}

    static synchronized void load() {
        if (loaded) {
            return;
        }
        System.loadLibrary("persona_terminal_vt");
        if (nativeAbiVersion() != 1) {
            throw new IllegalStateException("Unsupported terminal VT ABI");
        }
        loaded = true;
    }

    static native int nativeAbiVersion();

    static native long nativeCreate(int cols, int rows, int maxScrollback);

    static native void nativeDestroy(long handle);

    static native void nativeFeed(long handle, byte[] bytes, int offset, int length);

    static native void nativeResize(long handle, int cols, int rows);

    static native void nativeReset(long handle);

    static native byte[] nativeSnapshot(long handle, boolean ackClean);

    static native byte[] nativeFeedAndSnapshot(long handle, byte[] bytes, int offset, int length, boolean ackClean);
}
