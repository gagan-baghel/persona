package persona.platform.phonetools.control

internal class FakeSafePauseSystemSettings(
    var writable: Boolean = true,
    var refuseGlobalWrites: Set<String> = emptySet(),
    var refuseSecureWrites: Set<String> = emptySet(),
) : SafePauseSystemSettings {
    val secureStrings = mutableMapOf<String, String>()
    val secureInts = mutableMapOf<String, Int>()
    val globalInts = mutableMapOf<String, Int>()
    val writeLog = mutableListOf<String>()

    override fun canWrite(): Boolean = writable

    override fun secureString(key: String): String? = secureStrings[key]

    override fun secureInt(key: String): Int = secureInts[key] ?: 0

    override fun globalInt(key: String): Int = globalInts[key] ?: 0

    override fun putSecureString(key: String, value: String): Boolean {
        writeLog += "secure:$key=$value"
        if (!writable || key in refuseSecureWrites) return false
        secureStrings[key] = value
        return true
    }

    override fun putSecureInt(key: String, value: Int): Boolean {
        writeLog += "secure:$key=$value"
        if (!writable || key in refuseSecureWrites) return false
        secureInts[key] = value
        return true
    }

    override fun putGlobalInt(key: String, value: Int): Boolean {
        writeLog += "global:$key=$value"
        if (!writable || key in refuseGlobalWrites) return false
        globalInts[key] = value
        return true
    }
}
