package persona.core.terminalvt;

public final class NativeTerminalVt {
    private NativeTerminalVt() {}

    public static native int nativeAbiVersion();
    public static native long nativeCreate(int cols, int rows, int maxScrollback);
    public static native void nativeDestroy(long handle);
    public static native void nativeFeed(long handle, byte[] bytes, int offset, int length);
    public static native void nativeResize(long handle, int cols, int rows);
    public static native void nativeReset(long handle);
    public static native byte[] nativeSnapshot(long handle, boolean ackClean);
    public static native byte[] nativeFeedAndSnapshot(long handle, byte[] bytes, int offset, int length, boolean ackClean);
}
