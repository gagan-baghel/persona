import { t } from "../../i18n";
import { CHAT_WIDTHS, CHAT_WIDTH_KEY, chatWidths, saveLook, type ChatWidth } from "../../ui/look";

export const chatWidth = () => chatWidths()[0];
export const chatWidthLabel = () => t("ui-look.chat_width");

function cycleChatWidth() {
  const width = CHAT_WIDTHS[(CHAT_WIDTHS.indexOf(chatWidth()) + 1) % CHAT_WIDTHS.length];
  saveLook(CHAT_WIDTH_KEY, width === "comfort" ? null : width);
}

export function chatWidthAction(width: ChatWidth) {
  const detail = t(`ui-look.chat_width_${width}`);
  return {
    label: t("ui-look.chat_width_toggle", { width: detail }),
    menuLabel: chatWidthLabel(),
    detail,
    testId: "chat-width-toggle",
    active: width !== "comfort",
    onSelect: cycleChatWidth,
  };
}
