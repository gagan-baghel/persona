package persona.platform.phonetools.control.shell;

import android.view.Surface;

// Optional resident uid-2000 shell channel for Android remote screen control.
// PR-1 established identity, capabilities, releaseAll, and destroy (1..4).
// PR-2 adds strictly lazy background VirtualDisplay lifecycle, targeted app launch,
// and input injection scoped exclusively to displays owned by this service (5..13).
// PR-3 adds foreground task handoff from an owned virtual display back to DEFAULT_DISPLAY (14).
interface IPhoneControlShell {
    int[] identity() = 1;
    String capabilities() = 2;
    void releaseAll() = 3;
    void destroy() = 4;
    int createDisplay(in Surface surface, int width, int height, int dpi, String label) = 5;
    void releaseDisplay(int displayId) = 6;
    // 0=OK, 1=IN_USE_ON_MAIN, 2=NOT_FOUND, 3=ERROR
    int startApp(int displayId, String packageName) = 7;
    int topTaskId(int displayId) = 8;
    String topTaskPackage(int displayId) = 9;
    boolean injectTap(int displayId, int x, int y) = 10;
    boolean injectStroke(int displayId, in int[] xs, in int[] ys, in long[] times) = 11;
    boolean injectKey(int displayId, int keyCode) = 12;
    boolean injectText(int displayId, String text) = 13;
    boolean moveTaskToDefaultDisplay(int displayId) = 14;
}
