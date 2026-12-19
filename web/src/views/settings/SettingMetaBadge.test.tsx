import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { t } from "../../i18n";
import { SettingMetaBadge } from "./SettingsParts";

const badges = [
  ["device", "device"],
  ["synced", "synced"],
  ["assistant", "assistant"],
  ["server", "server"],
  ["nextSession", "next_session"],
  ["restart", "restart"],
] as const;

describe("SettingMetaBadge", () => {
  it.each(badges)("renders %s as visible, localized text", (kind, key) => {
    const label = t(`settings-meta.${key}`);
    const badge = renderToStaticMarkup(<SettingMetaBadge kind={kind} />);
    expect(label).not.toBe(`settings-meta.${key}`);
    expect(badge).toContain(`>${label}</span>`);
    expect(badge).not.toContain("aria-hidden");
    expect(badge).toContain(kind === "restart" ? "text-orange" : "text-ink-2");
  });
});
