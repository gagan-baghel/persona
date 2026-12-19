# Native symbols resolve this class and the static method names directly.
-keep,allowoptimization,allowshrinking class persona.core.terminalvt.NativeTerminalVt {
    static native <methods>;
}
