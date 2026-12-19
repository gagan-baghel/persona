// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, expect, it } from "vitest";
import { ComposerField } from "./ComposerField";
import type { InlineDocument } from "../../lib/inline-mentions";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root | undefined;
afterEach(() => {
  act(() => root?.unmount());
  root = undefined;
  document.body.innerHTML = "";
});

// #35531: React kept the textarea's defaultValue (its text child) equal to its value, so every key replaced the text
// node, and Chrome restyled the whole chat for that structural change.
it("updates the field's value without rewriting its text child", () => {
  let set!: (doc: InlineDocument) => void;
  function Field() {
    const [value, setValue] = useState<InlineDocument>(["he"]);
    set = setValue;
    return <ComposerField inputRef={{ current: null }} value={value} label="Message" placeholder="" composerInput onChange={(doc) => setValue(doc)} />;
  }
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root!.render(<Field />));
  const field = host.querySelector("textarea")!;
  const changes: MutationRecord[] = [];
  const observer = new MutationObserver((records) => changes.push(...records));
  observer.observe(field, { childList: true, characterData: true, subtree: true });
  act(() => set(["hel"]));
  act(() => set(["hello"]));
  act(() => set([]));
  changes.push(...observer.takeRecords());
  observer.disconnect();
  expect(field.value).toBe("");
  expect(changes).toHaveLength(0);
  act(() => set(["back"]));
  expect(field.value).toBe("back");
  expect(field.defaultValue).toBe("back");
});
