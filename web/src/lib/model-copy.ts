// Localizes well-known English CLI boilerplate model names and descriptions for the model panel and model picker.
// Kept in its own lazy module so FIRST_SCREEN_BUDGET stays untouched.
import { t } from "../i18n";
import { modelContextSize, withoutContextQualifier } from "./model-display";

const DEFAULT_RECOMMENDED_RE = /^default\s*\(recommended\)$/i;
const USE_DEFAULT_CURRENTLY_RE = /^use the default model\s*\(currently\s+([^)]+)\)$/i;
const USE_DEFAULT_RE = /^use the default model$/i;
const CUSTOM_TIER_MODEL_RE = /^custom\s+([A-Za-z0-9._-]+)\s+model\s*\(([^)]+)\)$/i;
// what the hub says of a tier alias set to a model of no known family (assistant/models tierDescriptions, #26534)
const CUSTOM_MODEL_RE = /^custom\s+model(?:\s*\(([^)]+)\))?$/i;
const SERVED_THROUGH_GATEWAY_RE = /^served through the\s+(.+?)\s+gateway\.?$/i;
const PRICE_PER_MTOK_RE = /^(\$[0-9.,]+\s*\/\s*\$[0-9.,]+)\s+per\s+mtok$/i;

/** Keep the gateway's reported owner distinct from the model ID and the connection name. */
export function withModelSource(owner: string | undefined, detail?: string): string {
  if (!owner) return detail ?? "";
  return [t("ui-modelpanel.model_source", { owner }), detail].filter(Boolean).join(" · ");
}

/** Localizes Claude Code's synthetic "Default (recommended)" name while leaving concrete model names untouched. */
export function localizeModelName(name: string, id?: string): string {
  const trimmed = name.trim();
  if (DEFAULT_RECOMMENDED_RE.test(trimmed) || (id === "default" && trimmed.toLowerCase() === "default (recommended)")) {
    return t("ui-modelpanel.default_recommended");
  }
  return name;
}

// A gateway's catch-all description of every model it lists: it says nothing about the model, so a row says what is
// known instead (modelRowDescription, #26534).
const FROM_GATEWAY_RE = /^from (?:the )?gateway\.?$/i;

/** What a custom model's description says in brackets: a model id as it is, a context window ("1M context") in the
 *  page's language. */
function customDetail(detail: string): string {
  const size = withoutContextQualifier(`x (${detail.trim()})`)[1];
  return size ? t("ui-modelpanel.context", { value: size }) : detail.trim();
}

function localizeDescriptionPart(part: string): string {
  const s = part.trim();
  if (!s || FROM_GATEWAY_RE.test(s)) return "";
  if (USE_DEFAULT_RE.test(s)) return t("ui-modelpanel.desc_use_default");
  const cur = USE_DEFAULT_CURRENTLY_RE.exec(s);
  if (cur) return t("ui-modelpanel.desc_use_default_currently", { model: cur[1].trim() });
  const plain = CUSTOM_MODEL_RE.exec(s);
  if (plain) return plain[1] ? t("ui-modelpanel.desc_custom_model_detail", { id: customDetail(plain[1]) }) : t("ui-modelpanel.desc_custom_model");
  const custom = CUSTOM_TIER_MODEL_RE.exec(s);
  if (custom) return t("ui-modelpanel.desc_custom_tier_model", { tier: custom[1], id: customDetail(custom[2]) });
  const gw = SERVED_THROUGH_GATEWAY_RE.exec(s);
  if (gw) return t("ui-modelpanel.desc_served_through_gateway", { gateway: gw[1].trim() });
  const price = PRICE_PER_MTOK_RE.exec(s);
  if (price) return t("ui-modelpanel.desc_price_per_mtok", { price: price[1].replace(/\s+/g, "") });
  switch (s) {
    case "Best for everyday, complex tasks":
      return t("ui-modelpanel.desc_claude_opus");
    case "Efficient for routine tasks":
      return t("ui-modelpanel.desc_claude_sonnet");
    case "Fastest for quick answers":
      return t("ui-modelpanel.desc_claude_haiku");
    case "Most capable for your hardest and longest-running tasks":
      return t("ui-modelpanel.desc_claude_fable");
    case "Requires usage credits":
      return t("ui-modelpanel.desc_requires_credits");
    default:
      return s;
  }
}

/** Localizes known English CLI boilerplate segments in a model description (" · "-separated), preserving custom text.
 *  A description that is only a gateway's catch-all ("From gateway") says nothing: undefined. */
export function localizeModelDescription(description: string | undefined): string | undefined {
  if (!description) return description;
  const parts = description.split(/\s*·\s*/);
  const localized = parts.map(localizeDescriptionPart).filter(Boolean);
  if (!localized.length && parts.every((p) => FROM_GATEWAY_RE.test(p.trim()))) return undefined;
  return localized.length ? localized.join(" · ") : description;
}

/** A model row's one-line description in the panel (#26534): what its list says of it, in the page's language, and
 *  the context window its id or name carries ("1M context"), which its name no longer shows. */
export function modelRowDescription(m: { id: string; name?: string; description?: string }): string | undefined {
  const own = localizeModelDescription(m.description);
  const size = modelContextSize(m.id) || withoutContextQualifier(m.name ?? "")[1];
  const context = size && !(own && own.includes(size)) ? t("ui-modelpanel.context", { value: size }) : "";
  return [own, context].filter(Boolean).join(" · ") || undefined;
}
