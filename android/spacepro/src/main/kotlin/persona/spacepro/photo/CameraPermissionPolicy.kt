package persona.spacepro.photo

/**
 * When a refused camera request may open the app's settings page. Android reports "Don't ask again" only through
 * `shouldShowRequestPermissionRationale`, which is false both before the first prompt and once access is blocked, and
 * which turns false right after a second refusal in a real prompt. So the answer is read before asking as well as
 * after: settings open only when access was already blocked before this request (Android answered without a prompt),
 * never right after the person refused or dismissed a prompt they actually saw.
 */
object CameraPermissionPolicy {
    /**
     * @param retryAskedForSettings the person tapped Retry on a "camera access is off" tile.
     * @param rationaleBeforeAsking `shouldShowRequestPermissionRationale` sampled before `requestPermissions`.
     * @param rationaleAfterAnswer the same, sampled in `onRequestPermissionsResult`.
     * @param answered false when the request came back without a result (the prompt was dismissed or interrupted).
     */
    fun opensSettings(
        retryAskedForSettings: Boolean,
        rationaleBeforeAsking: Boolean,
        rationaleAfterAnswer: Boolean,
        answered: Boolean,
    ): Boolean = retryAskedForSettings && answered && !rationaleBeforeAsking && !rationaleAfterAnswer
}
