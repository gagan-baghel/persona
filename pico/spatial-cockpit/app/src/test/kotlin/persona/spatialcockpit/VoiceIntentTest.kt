package persona.spatialcockpit

import org.junit.Assert.assertEquals
import org.junit.Test
import persona.spatialcockpit.domain.voice.VoiceIntent

class VoiceIntentTest {
    @Test
    fun recognisesApprovalInEveryLanguage() {
        for (phrase in listOf("Approve it", "go ahead", "允许执行迁移并记录审计日志", "继续", "承認します", "続行して")) {
            assertEquals(phrase, VoiceIntent.APPROVE, VoiceIntent.classify(phrase))
        }
    }

    @Test
    fun recognisesRejectionAndNegatedApproval() {
        for (phrase in listOf(
            "Reject", "don't approve that", "do not allow", "skip this step",
            "拒绝", "不允许", "不同意执行", "不可以", "跳过",
            "拒否", "許可しない", "キャンセル"
        )) {
            assertEquals(phrase, VoiceIntent.REJECT, VoiceIntent.classify(phrase))
        }
    }

    @Test
    fun otherInstructionsAreNotDecisions() {
        for (phrase in listOf("", "   ", "Show me the plan", "stopwatch the build", "allowance report", "解释一下这个迁移", "計画を見せて")) {
            assertEquals(phrase, VoiceIntent.OTHER, VoiceIntent.classify(phrase))
        }
    }
}
