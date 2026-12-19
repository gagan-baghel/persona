package persona.core.domain

import persona.core.contracts.ModelNames

/**
 * A model's short friendly name, as a row or a chip names it (web `modelDisplayName`; `DESIGN_SYSTEM.md` section 5.6:
 * never the raw model ID on a primary screen). Delegates to [ModelNames.display], pinned by
 * `spec/fixtures/model-names/names.json`. Empty without a model.
 */
fun modelShortName(model: String?): String = ModelNames.display(model)
