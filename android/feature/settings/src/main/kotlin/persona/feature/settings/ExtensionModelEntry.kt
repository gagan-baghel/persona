package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelPurpose
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JRow
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/** The id of an extension's own model purpose: the hub names it after the extension (`extension.<id>`). */
internal fun extensionModelPurposeId(extensionId: String): String = "extension.$extensionId"

/** The extension's own model purpose in [catalog], or null when it declares none (it does not call models). */
internal fun extensionModelPurpose(extensionId: String, catalog: ModelCatalog): ModelPurpose? =
    extensionId.takeIf(String::isNotBlank)?.let { id -> catalog.purposes.firstOrNull { it.id == extensionModelPurposeId(id) } }

/**
 * An extension page's "Model" row: what is in effect for its own purpose, as the Models page shows it, and a tap opens
 * that purpose to pick the provider, model and effort.
 */
internal fun LazyListScope.extensionModelEntry(purpose: ModelPurpose, catalog: ModelCatalog, res: Resources, onOpen: () -> Unit) {
    item("extension-model") {
        JGroupItem(GroupPosition.Single, Modifier.padding(top = Tokens.Space.m)) {
            JRow(stringResource(R.string.settings_ext_model_title), subtitle = purposeSubtitle(res, purpose, catalog),
                subtitleLines = purposeSubtitleLines(purpose), leadingIcon = PersonaIcons.model, onClick = onOpen)
        }
    }
}
