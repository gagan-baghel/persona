// @vitest-environment jsdom
// Settings › Assistant › Meetings' transcription rows (M12): the service is Built-In or an installed transcription
// contribution of this manager (a missing one says so); the glossary shows how many terms, and its editor adds (no
// repeat, at most the hub's 200), removes and saves the list, closing only once the hub took it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { MeetingGlossaryRow, MeetingServiceRow } from "./MeetingTranscriptionRows";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
const flush = async () => { for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); }); };
const q = <T extends Element>(sel: string) => document.querySelector<T>(sel);
const type = (input: HTMLInputElement, value: string) => act(() => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
});

beforeEach(async () => {
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("the meeting transcription service", () => {
  it("offers Built-In and this manager's transcription contributions, and says when the saved one is gone", () => {
    const change = vi.fn();
    const services = [
      { id: "voice", name: "Voice", contributes: { transcription: ["gpt-live"] } },
      { id: "asr", name: "Speech Co", manager: "assistant", contributes: { transcription: ["fast", "accurate"] } },
      { id: "other", name: "Elsewhere", manager: "work", contributes: { transcription: ["x"] } },
    ];
    act(() => root.render(<MeetingServiceRow value="" services={services} manager="assistant" disabled={false} onChange={change} />));
    const select = q<HTMLSelectElement>('[data-testid="meeting-service"]')!;
    expect([...select.options].map((o) => [o.value, o.textContent])).toEqual([
      ["", t("settings-assistantsettings.meeting_service_built_in")], ["voice/gpt-live", "Voice"], ["asr/fast", "Speech Co · fast"], ["asr/accurate", "Speech Co · accurate"],
    ]);
    act(() => {
      select.value = "asr/fast";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(change).toHaveBeenCalledWith("asr/fast");
    act(() => root.render(<MeetingServiceRow value="gone/x" services={services} manager="assistant" disabled={false} onChange={change} />));
    expect(q<HTMLSelectElement>('[data-testid="meeting-service"]')!.selectedOptions[0]?.textContent).toBe(t("settings-assistantsettings.dictation_service_missing"));
  });
});

describe("the meeting glossary", () => {
  it("adds without repeats, removes and saves the list, closing once the hub took it", async () => {
    let ok = false;
    const save = vi.fn(async () => ok);
    act(() => root.render(<MeetingGlossaryRow terms={["Persona"]} disabled={false} onSave={save} />));
    expect(q('[data-testid="meeting-glossary-count"]')!.textContent).toBe(t("settings-assistantsettings.meeting_glossary_count", { count: 1 }));
    act(() => q<HTMLButtonElement>('[data-testid="meeting-glossary-edit"]')!.click());
    const input = q<HTMLInputElement>('[data-testid="meeting-glossary-input"]')!;
    for (const term of ["Kubernetes", "persona", "  OKR  "]) {
      type(input, term);
      act(() => input.form!.requestSubmit());
    }
    expect([...document.querySelectorAll('[data-testid="meeting-glossary-terms"] li')].map((li) => li.textContent)).toEqual(["Persona", "Kubernetes", "OKR"]);
    act(() => (document.querySelector(`[aria-label="${t("settings-assistantsettings.meeting_glossary_remove", { term: "Persona" })}"]`) as HTMLButtonElement).click());
    act(() => q<HTMLButtonElement>('[data-testid="meeting-glossary-save"]')!.click());
    await flush();
    expect(save).toHaveBeenCalledWith(["Kubernetes", "OKR"]);
    expect(q('[data-testid="meeting-glossary-terms"]')).not.toBeNull(); // the hub refused: still open
    ok = true;
    act(() => q<HTMLButtonElement>('[data-testid="meeting-glossary-save"]')!.click());
    await flush();
    expect(q('[data-testid="meeting-glossary-terms"]')).toBeNull();
  });

  it("says None without terms", () => {
    act(() => root.render(<MeetingGlossaryRow terms={[]} disabled={false} onSave={async () => true} />));
    expect(q('[data-testid="meeting-glossary-count"]')!.textContent).toBe(t("settings-assistantsettings.meeting_glossary_none"));
  });
});
