// @vitest-environment jsdom
// Recording detail post-meeting owner-private review: chronological explanations + private Q&As,
// the filter, and clicking timestamps jumps to the matching transcript line.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { KBDetail } from "../../lib/kb";
import { RecordingCompanionReview } from "./RecordingCompanionReview";
import { recordingView } from "./recording-view";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

function makeDetail(overrides: Partial<KBDetail> = {}): KBDetail {
  return {
    kind: "recordings",
    id: "rec-1",
    path: "recordings/rec-1",
    meta: {
      kind: "meeting",
      started_at: "2026-12-24T10:00:00Z",
      duration: 600,
      complete: true,
    },
    segments: [
      { start: 10, end: 25, text: "First we discuss KV-Cache pressure." },
      { start: 65, end: 80, text: "Then PagedAttention allocates fixed blocks." },
    ],
    explanations: [
      {
        id: "exp_2",
        term: "PagedAttention",
        at: 68,
        clock: "10:01",
        explanation: "Manages attention KV cache in non-contiguous blocks.",
        created_at: "2026-12-24T10:01:08Z",
      },
      {
        id: "exp_1",
        term: "KV-Cache",
        at: 12,
        clock: "10:00",
        explanation: "Stores key and value tensors from earlier tokens during decoding.",
        created_at: "2026-12-24T10:00:12Z",
      },
    ],
    private_asks: [
      {
        id: "ask_1",
        question: "Why does KV cache grow linearly with sequence length?",
        ref_explanation_id: "exp_1",
        ref_term: "KV-Cache",
        ref_at: 15,
        state: "answered",
        answer: "Each new token appends one key and one value vector per layer.",
        model: "fast-direct",
        asked_at: "2026-12-24T10:00:30Z",
      },
    ],
    ...overrides,
  };
}

describe("RecordingCompanionReview", () => {
  it("renders nothing when a recording has no explanations or private asks", async () => {
    const detail = makeDetail({ explanations: [], private_asks: [] });
    const rec = recordingView(detail.kind, detail.meta, detail.segments)!;
    await act(async () => {
      root.render(<RecordingCompanionReview detail={detail} rec={rec} onJump={() => {}} />);
    });
    expect(host.querySelector('[data-testid="recording-companion-review"]')).toBeNull();
  });

  it("renders a chronological timeline, supports filtering, and jumps to the nearest transcript line", async () => {
    const detail = makeDetail();
    const rec = recordingView(detail.kind, detail.meta, detail.segments)!;
    const jumped: string[] = [];
    const onJump = vi.fn((id: string) => {
      jumped.push(id);
    });

    await act(async () => {
      root.render(<RecordingCompanionReview detail={detail} rec={rec} onJump={onJump} />);
    });

    const items = [...host.querySelectorAll('[data-testid="companion-review-item"]')];
    expect(items).toHaveLength(3);
    // Chronological order: KV-Cache (12s) -> ask_1 (ref_at 15s) -> PagedAttention (68s).
    expect(items.map((el) => el.getAttribute("data-kind"))).toEqual(["explanation", "ask", "explanation"]);
    expect(items[0].textContent).toContain("KV-Cache");
    expect(items[1].textContent).toContain("Why does KV cache grow linearly");
    expect(items[2].textContent).toContain("PagedAttention");

    // Click timestamp on PagedAttention (at 68s -> jumps to segment starting at 65s).
    const jumpBtn = items[2].querySelector("button") as HTMLButtonElement;
    expect(jumpBtn).not.toBeNull();
    await act(async () => {
      jumpBtn.click();
    });
    expect(jumped).toEqual(["recording-line-65"]);

    // One choice out of three: a radio group with one keyboard stop, where the arrows move the choice.
    const filter = host.querySelector<HTMLElement>('[role="radiogroup"]')!;
    const radios = [...filter.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
    expect(radios.map((el) => [el.dataset.testid, el.getAttribute("aria-checked"), el.tabIndex])).toEqual([
      ["companion-review-tab-all", "true", 0],
      ["companion-review-tab-explanations", "false", -1],
      ["companion-review-tab-asks", "false", -1],
    ]);
    await act(async () => {
      radios[0].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true }));
    });
    expect(document.activeElement).toBe(radios[1]);
    expect(radios[1].getAttribute("aria-checked")).toBe("true");
    expect(host.querySelectorAll('[data-testid="companion-review-item"]')).toHaveLength(2);

    // Filter to Private Q&A only.
    await act(async () => {
      (host.querySelector('[data-testid="companion-review-tab-asks"]') as HTMLButtonElement).click();
    });
    const askOnly = [...host.querySelectorAll('[data-testid="companion-review-item"]')];
    expect(askOnly).toHaveLength(1);
    expect(askOnly[0].getAttribute("data-kind")).toBe("ask");

    // Filter to Explanations only.
    await act(async () => {
      (host.querySelector('[data-testid="companion-review-tab-explanations"]') as HTMLButtonElement).click();
    });
    const expOnly = [...host.querySelectorAll('[data-testid="companion-review-item"]')];
    expect(expOnly).toHaveLength(2);
    expect(expOnly.every((el) => el.getAttribute("data-kind") === "explanation")).toBe(true);
  });

  it("renders main_chat asks with a main-chat link instead of forever pending", async () => {
    const detail = makeDetail({
      explanations: [],
      private_asks: [
        {
          id: "ask_main_1",
          question: "Check my roadmap doc",
          mode: "main_chat",
          state: "answered",
          conversation: { machine_id: "m1", session_id: "s-main" },
          client_msg_id: "just-me-ask_main_1",
          asked_at: "2026-12-24T10:02:00Z",
        },
      ],
    });
    const rec = recordingView(detail.kind, detail.meta, detail.segments)!;

    await act(async () => {
      root.render(<RecordingCompanionReview detail={detail} rec={rec} onJump={() => {}} />);
    });

    const item = host.querySelector('[data-testid="companion-review-item"]') as HTMLElement;
    expect(item).not.toBeNull();
    expect(item.textContent).toContain("Check my roadmap doc");
    expect(item.textContent).not.toContain("Waiting for answer");
    expect(item.querySelector('[data-testid="companion-review-open-chat"]')).not.toBeNull();
  });
});
