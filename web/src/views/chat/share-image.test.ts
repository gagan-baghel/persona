// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ForwardChat } from "../../lib/forward";
import type { ShareImageSource } from "../../lib/share-image";
import type { Item } from "../../lib/types";
import { openShareImage, openShareMessage, openShareSelection } from "../shell/chat/share-image";

const mountShareImageMock = vi.hoisted(() => vi.fn());

vi.mock("../shell/chat/ExportImage", () => ({
  mountShareImage: (source: ShareImageSource) => mountShareImageMock(source),
}));

const items: Item[] = [
  { id: "u#1", seq: 1, role: "user", kind: "text", text: "Why does backoff need jitter?", ts: "2026-12-08T10:00:00Z" },
  { id: "a#2", seq: 2, role: "assistant", kind: "text", text: "Jitter prevents synchronized retry storms.", ts: "2026-12-08T10:01:00Z" },
];

const chat: ForwardChat = {
  mid: "m1",
  sid: "s1",
  assistant: true,
  title: "Retry design",
  items,
};

const sampleSnapshot = {
  html: "<p>Jitter prevents synchronized retry storms.</p>",
  hasPartialEdges: false,
  plainText: "Jitter prevents synchronized retry storms.",
};

beforeEach(() => {
  mountShareImageMock.mockReset();
});

describe("share-image selection entry (#26108)", () => {
  it("resolves timestamp and preceding user question for assistant selections via openShareSelection", async () => {
    await openShareSelection(chat, {
      role: "assistant",
      itemId: "a#2",
      speaker: "Persona",
      snapshot: sampleSnapshot,
    });

    expect(mountShareImageMock).toHaveBeenCalledTimes(1);
    const source = mountShareImageMock.mock.calls[0]![0] as ShareImageSource;
    expect(source.kind).toBe("selection");
    if (source.kind === "selection") {
      expect(source.role).toBe("assistant");
      expect(source.speaker).toBe("Persona");
      expect(source.ts).toBe("2026-12-08T10:01:00Z");
      expect(source.question).toMatchObject({ itemId: "u#1", isUser: true, text: "Why does backoff need jitter?" });
      expect(source.snapshot).toBe(sampleSnapshot);
    }
  });

  it("omits question for user selections and works cleanly when chat items are empty", async () => {
    await openShareSelection({ ...chat, items: [] }, {
      role: "assistant",
      itemId: "a#2",
      ts: 1796724060000,
      snapshot: sampleSnapshot,
    });
    const emptyItemsSource = mountShareImageMock.mock.calls[0]![0] as ShareImageSource;
    expect(emptyItemsSource.kind).toBe("selection");
    if (emptyItemsSource.kind === "selection") {
      expect(emptyItemsSource.question).toBeUndefined();
      expect(emptyItemsSource.ts).toBe(1796724060000);
    }

    await openShareSelection(chat, {
      role: "user",
      itemId: "u#1",
      snapshot: sampleSnapshot,
    });
    const userSource = mountShareImageMock.mock.calls[1]![0] as ShareImageSource;
    expect(userSource.kind).toBe("selection");
    if (userSource.kind === "selection") {
      expect(userSource.role).toBe("user");
      expect(userSource.question).toBeUndefined();
      expect(userSource.ts).toBe("2026-12-08T10:00:00Z");
    }

    await openShareImage({
      kind: "selection",
      chat,
      role: "assistant",
      snapshot: sampleSnapshot,
    });
    expect(mountShareImageMock).toHaveBeenCalledTimes(3);
  });

  it("forwards onPickInChat through openShareMessage and openShareSelection", async () => {
    const pickA = vi.fn();
    const pickB = vi.fn();
    await openShareMessage(chat, { itemId: "a#2", text: "Jitter prevents synchronized retry storms.", isUser: false }, { onPickInChat: pickA });
    const msgSource = mountShareImageMock.mock.calls[0]![0] as ShareImageSource;
    expect(msgSource.onPickInChat).toBe(pickA);

    await openShareSelection(chat, { role: "assistant", itemId: "a#2", snapshot: sampleSnapshot, onPickInChat: pickB });
    const selSource = mountShareImageMock.mock.calls[1]![0] as ShareImageSource;
    expect(selSource.onPickInChat).toBe(pickB);
  });
});
