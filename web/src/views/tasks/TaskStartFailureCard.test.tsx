// @vitest-environment jsdom
// The task page's "Start failed" card (#24265): the code's plain line first, the hub's words only under Details ›
// Original, no Retry where the hub says it cannot help, "Use … instead" where it suggests another launcher, and an
// older hub's card as before. Paths, computer and launcher names are placeholders.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TaskStartFailure } from "../../features/tasks";
import { initI18n } from "../../i18n";
import { TASK_RETRY_LAUNCHER_FEATURE } from "../../lib/start-retry";
import { getState } from "../../lib/store";
import { TaskStartFailureCard } from "./TaskStartFailureCard";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let features: string[];

beforeEach(async () => {
  await initI18n("en");
  features = getState().features;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  Object.assign(getState(), { features });
});

function show(props: { startError: string; failure?: TaskStartFailure | null; retryWith?: string[]; canWrite?: boolean; onRetry?: (launcher?: string) => void }) {
  act(() =>
    root.render(<TaskStartFailureCard canWrite busy={null} onRetry={() => {}} {...props} />),
  );
  return host.querySelector<HTMLElement>('[data-testid="task-start-error"]')!;
}

const text = (card: HTMLElement, id: string) => card.querySelector(`[data-testid="${id}"]`)?.textContent ?? null;
const click = (el: Element | null) => act(() => (el as HTMLElement).click());
// ErrorNotice's Details (or Original) fold: the first folding button, in its row of actions
const fold = (card: HTMLElement) => card.querySelector<HTMLElement>("button[aria-expanded]");

const DIRECTORY_SENTENCE = "The folder /code/app isn’t on box, so the agent didn’t start. Start it again in a folder that exists there, or on another computer.";
const SIGN_IN_SCREEN = "this machine's Claude Code has not been set up yet: it is showing the sign-in screen, run claude once in a terminal there █████████ * ██▄█████▄██";

describe("TaskStartFailureCard", () => {
  it("says a missing directory by its code first, keeps the hub's words under Details › Original, and offers no Retry", () => {
    const card = show({
      startError: DIRECTORY_SENTENCE,
      failure: { code: "directory_missing", args: { directory: "/code/app", launcher: "work" }, machine: "box", retry: false },
    });
    // the shared error notice: a neutral card with the red mark only (DESIGN_SYSTEM "Error notices")
    expect(card.hasAttribute("data-error-notice")).toBe(true);
    expect(card.getAttribute("data-emphasis")).toBeNull();
    expect(text(card, "task-start-error-line")).toBe("Didn't start: The folder isn't on box");
    expect(text(card, "task-start-error-help")).toBe("Ask Persona to start it in a folder that's on that computer, or on another computer.");
    expect(card.querySelector('[data-testid="task-start-retry"]')).toBeNull();
    // the raw words are not on the card until asked for
    expect(card.textContent).not.toContain("/code/app");
    click(fold(card));
    const facts = card.querySelector('[data-testid="task-start-error-facts"]')!;
    expect(facts.textContent).toContain("Computer");
    expect(facts.textContent).toContain("box");
    expect(facts.textContent).toContain("/code/app");
    expect(facts.textContent).not.toContain(DIRECTORY_SENTENCE); // the original is a second fold, closed
    click(card.querySelector('[data-testid="task-start-error-original"] button'));
    expect(card.querySelector("pre")?.textContent).toBe(DIRECTORY_SENTENCE);
  });

  it("says a signed-out launcher in plain words, keeps the captured screen folded, and offers another launcher instead of Retry", () => {
    Object.assign(getState(), { features: [TASK_RETRY_LAUNCHER_FEATURE] });
    const onRetry = vi.fn();
    const card = show({
      startError: SIGN_IN_SCREEN,
      failure: { code: "claude_not_logged_in", args: { launcher: "work" }, machine: "box", retry: false },
      retryWith: ["claude", "work2"],
      onRetry,
    });
    expect(text(card, "task-start-error-line")).toBe("Didn't start: Claude Code isn't signed in on box");
    expect(text(card, "task-start-error-help")).toBe("Sign in on that computer, or use another launcher.");
    expect(card.textContent).not.toContain("█");
    expect(card.querySelector('[data-testid="task-start-retry"]')).toBeNull();
    const instead = card.querySelector('[data-retry-launcher="claude"]');
    expect(instead?.textContent).toBe("Use claude instead");
    click(instead);
    expect(onRetry).toHaveBeenCalledWith("claude");
  });

  it("offers Retry once the hub finds the launcher signed in again, and says so (#24471)", () => {
    const onRetry = vi.fn();
    const card = show({
      startError: SIGN_IN_SCREEN,
      failure: { code: "claude_not_logged_in", args: { launcher: "claude" }, machine: "box", retry: true },
      onRetry,
    });
    expect(text(card, "task-start-error-line")).toBe("Didn't start: Claude Code wasn't signed in on box");
    expect(text(card, "task-start-error-help")).toBe("It's signed in there now, so you can start it again.");
    click(card.querySelector('[data-testid="task-start-retry"]'));
    expect(onRetry).toHaveBeenCalledWith();
  });

  it("offers Retry where the hub says it can help, and only to someone who may write", () => {
    const onRetry = vi.fn();
    let card = show({ startError: "the disk is full", failure: { args: { launcher: "work" }, machine: "box", retry: true }, onRetry });
    expect(text(card, "task-start-error-line")).toBe("Didn't start.");
    expect(text(card, "task-start-error-help")).toBe("What the computer said is under Details.");
    click(card.querySelector('[data-testid="task-start-retry"]'));
    expect(onRetry).toHaveBeenCalledWith();
    card = show({ startError: "the disk is full", failure: { machine: "box", retry: true }, canWrite: false });
    expect(card.querySelector('[data-testid="task-start-retry"]')).toBeNull();
  });

  it("keeps a sentence the hub wrote for people as the line, with nothing more to unfold", () => {
    const sentence = "Still queued after 30 minutes of waiting, so the start is given up. Last reason: box is busy.";
    const card = show({ startError: sentence, failure: { retry: true } });
    expect(text(card, "task-start-error-line")).toBe(`Didn't start: ${sentence}`);
    expect(fold(card)).toBeNull();
  });

  it("names a fold holding only the original Original", () => {
    const card = show({ startError: "claude did not start within 3m0s: the tab's shell printed \"zsh: command not found\"", failure: { retry: true } });
    expect(fold(card)?.textContent).toBe("Original");
    click(fold(card));
    expect(card.querySelector("pre")?.textContent).toContain("zsh: command not found");
  });

  it("keeps an older hub's card as it was: the text's plain cause, and Retry", () => {
    const card = show({ startError: "rpc: connection closed" });
    expect(text(card, "task-start-error-line")).toBe("Didn't start: The connection to this computer dropped");
    expect(card.querySelector('[data-testid="task-start-retry"]')).not.toBeNull();
  });
});
