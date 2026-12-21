// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../i18n";
import {
  QUOTA_RECHECK_COOLDOWN_MS,
  QUOTA_RECHECK_DONE_CLEAR_MS,
  QUOTA_RECHECK_FAILED_CLEAR_MS,
  QuotaRecheckButton,
} from "./QuotaRecheckButton";
let host: HTMLDivElement;
let root: Root;
beforeEach(() => { vi.useFakeTimers(); host = document.createElement("div"); document.body.append(host); root = createRoot(host); });
afterEach(() => { act(() => root.unmount()); host.remove(); vi.useRealTimers(); });
it("queries once, renders inline feedback that auto-clears, and permits a new check after 30 seconds", async () => {
  const check = vi.fn(async () => {});
  act(() => root.render(<QuotaRecheckButton onCheck={check} />));
  const wrap = host.querySelector<HTMLElement>("[data-quota-recheck]")!;
  const button = host.querySelector("button")!;
  expect(wrap.className).toContain("inline-flex");
  expect(wrap.className).toContain("items-center");
  await act(async () => { button.click(); button.click(); });
  expect(check).toHaveBeenCalledTimes(1);
  expect(button.disabled).toBe(true);
  const status = host.querySelector<HTMLElement>("[role=status]")!;
  expect(status.textContent).toBe(t("ui-modelpanel.quota_check_done"));
  expect(status.className).not.toContain("block");
  act(() => vi.advanceTimersByTime(QUOTA_RECHECK_DONE_CLEAR_MS));
  expect(host.querySelector("[role=status]")).toBeNull();
  expect(button.disabled).toBe(true);
  act(() => vi.advanceTimersByTime(QUOTA_RECHECK_COOLDOWN_MS - QUOTA_RECHECK_DONE_CLEAR_MS));
  expect(button.disabled).toBe(false);
  await act(async () => button.click());
  expect(check).toHaveBeenCalledTimes(2);
});
it("reports a failed query inline in warning tone and auto-clears it", async () => {
  act(() => root.render(<QuotaRecheckButton onCheck={async () => { throw new Error("offline"); }} />));
  await act(async () => host.querySelector("button")!.click());
  const status = host.querySelector<HTMLElement>("[role=status]")!;
  expect(status.textContent).toBe(t("ui-modelpanel.quota_check_failed"));
  expect(status.className).toContain("text-orange");
  act(() => vi.advanceTimersByTime(QUOTA_RECHECK_FAILED_CLEAR_MS));
  expect(host.querySelector("[role=status]")).toBeNull();
});
