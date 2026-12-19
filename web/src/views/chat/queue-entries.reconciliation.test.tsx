// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { withQuoteBlock } from "../../lib/drafts";
import type { Session } from "../../lib/types";
import { useQueueEntries, type QueueCandidate } from "./queue-entries";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const quoted = withQuoteBlock(Array.from({ length: 5 }, (_, i) => ({ text: `Synthetic quote ${i + 1}`, comment: { body: `Synthetic note ${i + 1}` } })), "Apply these changes");

it.each([false, true])("claims a queued quote reply when the push arrives before dispatch metadata (older equal row: %s)", async (older) => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const accepted = vi.fn();
  const before = older ? [quoted] : [];
  const source = [...before, quoted];
  const session = { machine_id: "hub", session_id: "example", queued: source } as Session;
  let pending: QueueCandidate[] = [{ id: "sent-1", raw: quoted }];
  function Probe() {
    const { rows } = useQueueEntries(session, pending, undefined, accepted);
    return <>{rows.map((row) => <span key={row.id} data-id={row.id}>{row.raw}</span>)}</>;
  }
  try {
    await act(async () => root.render(<Probe />));
    expect(accepted).not.toHaveBeenCalled();
    pending = [{ ...pending[0], before }];
    await act(async () => root.render(<Probe />));
    expect(accepted).toHaveBeenCalledExactlyOnceWith(["sent-1"]);
    expect(host.querySelectorAll('[data-id="sent-1"]')).toHaveLength(1);
    if (older) expect(host.firstElementChild?.getAttribute("data-id")).toMatch(/^server:/);
    pending = [];
    await act(async () => root.render(<Probe />));
    expect(accepted).toHaveBeenCalledTimes(1);
  } finally {
    await act(async () => root.unmount());
  }
});

it("does not mistake an older equal queue row for the new send when dispatch metadata arrives late", async () => {
  const root = createRoot(document.createElement("div"));
  const accepted = vi.fn();
  const source = [quoted];
  const session = { machine_id: "hub", session_id: "example", queued: source } as Session;
  let pending: QueueCandidate[] = [{ id: "new-send", raw: quoted }];
  function Probe() { useQueueEntries(session, pending, undefined, accepted); return null; }
  try {
    await act(async () => root.render(<Probe />));
    pending = [{ ...pending[0], before: [quoted] }];
    await act(async () => root.render(<Probe />));
    expect(accepted).not.toHaveBeenCalled();
  } finally { await act(async () => root.unmount()); }
});

it("does not assign one pending id to two equal queue rows before its removal renders", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const accepted = vi.fn();
  let session = { machine_id: "hub", session_id: "example", queued: [quoted] } as Session;
  const pending: QueueCandidate[] = [{ id: "one-send", raw: quoted, before: [] }];
  function Probe() {
    const { rows } = useQueueEntries(session, pending, undefined, accepted);
    return <>{rows.map((row) => <span key={row.id} data-id={row.id} />)}</>;
  }
  try {
    await act(async () => root.render(<Probe />));
    expect(accepted).toHaveBeenCalledExactlyOnceWith(["one-send"]);
    session = { ...session, queued: [quoted, quoted] };
    await act(async () => root.render(<Probe />));
    expect(host.querySelectorAll('[data-id="one-send"]')).toHaveLength(1);
    expect(host.querySelectorAll('[data-id^="server:"]')).toHaveLength(1);
    expect(accepted).toHaveBeenCalledTimes(1);
  } finally { await act(async () => root.unmount()); }
});
