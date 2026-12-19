package persona.core.domain.tasks

import persona.core.contracts.generated.TodoCardLink
import persona.core.domain.answer.ElicitationUrl

/** Prepare safe labeled destinations for presentation, retaining old hubs' single URL fallback. */
fun cardLinkTargets(links: List<TodoCardLink>?, legacy: String? = null): List<TodoCardLink> {
    val source = links?.takeIf { it.isNotEmpty() } ?: listOfNotNull(legacy?.let {
        TodoCardLink(label = ElicitationUrl.host(it).orEmpty(), url = it)
    })
    return source.mapNotNull { link ->
        val url = ElicitationUrl.target(link.url) ?: return@mapNotNull null
        link.copy(url = url, label = link.label.trim().ifEmpty { ElicitationUrl.host(url).orEmpty() })
    }
}
