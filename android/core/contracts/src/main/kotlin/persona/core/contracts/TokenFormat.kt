package persona.core.contracts

import java.math.BigDecimal
import java.math.MathContext
import java.math.RoundingMode

/** Model token counts use the same units and three significant digits in every language. */
object TokenFormat {
    fun count(tokens: Long): String {
        val magnitude = BigDecimal.valueOf(tokens).abs()
        if (magnitude < BigDecimal.valueOf(1_000)) return tokens.toString()
        val units = listOf("K", "M", "B", "T")
        val thousand = BigDecimal.valueOf(1_000)
        var scaled = magnitude
        var index = -1
        do {
            scaled = scaled.divide(thousand)
            index++
        } while (scaled >= thousand && index < units.lastIndex)
        val precision = MathContext(3, RoundingMode.HALF_UP)
        var rounded = scaled.round(precision)
        if (rounded >= thousand && index < units.lastIndex) {
            rounded = scaled.divide(thousand).round(precision)
            index++
        }
        val sign = if (tokens < 0) "-" else ""
        return sign + rounded.stripTrailingZeros().toPlainString() + units[index]
    }
}
