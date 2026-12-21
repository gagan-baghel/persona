// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AgyProfileWizard } from "./AgyProfileWizard";

const { add, read, copy } = vi.hoisted(() => ({ add: vi.fn(), read: vi.fn(), copy: vi.fn() }));
vi.mock("../../i18n", () => ({ t: (key: string) => key }));
vi.mock("../../lib/agy-profiles", async (original) => ({
  ...await original<typeof import("../../lib/agy-profiles")>(),
  addAgyProfile: add,
  loadAgyProfiles: read,
}));
vi.mock("../../ui/atoms", async (original) => ({
  ...await original<typeof import("../../ui/atoms")>(),
  copyText: copy,
}));

const profile = {
  id: "work", launcher: "agy@work", signed_in: false,
  login_command: "personad node agy-profile login work",
  headless_login_command: "personad node agy-profile login work --no-browser",
};
const changed = vi.fn();
const close = vi.fn();
let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.useFakeTimers();
  vi.clearAllMocks();
  add.mockResolvedValue({ profiles: [profile] });
  read.mockResolvedValue({ profiles: [{ ...profile, signed_in: true }] });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

const dialog = () => document.querySelector("[role=dialog]")!;

it("validates IDs, copies either login command, and waits for verified node status", async () => {
  await act(async () => root.render(<AgyProfileWizard mid="box" onChange={changed} onClose={close} />));
  const field = dialog().querySelector<HTMLInputElement>("[data-add-id]")!;
  const next = dialog().querySelector<HTMLButtonElement>('button[type="submit"]')!;
  const setID = (value: string) => act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(field, value);
    field.dispatchEvent(new Event("input", { bubbles: true }));
  });
  setID("Work!");
  expect(next.disabled).toBe(true);
  setID("work");
  expect(dialog().querySelector("output")?.textContent).toBe("agy@work");
  await act(async () => next.click());
  expect(add).toHaveBeenCalledWith("box", { id: "work", display_name: undefined });
  expect(dialog().textContent).toContain("agy-profile-login.sign_in");
  expect(dialog().querySelector("code")?.textContent).toBe(profile.login_command);
  act(() => dialog().querySelector<HTMLButtonElement>("[role=switch]")!.click());
  expect(dialog().querySelector("code")?.textContent).toBe(profile.headless_login_command);
  act(() => Array.from(dialog().querySelectorAll("button")).find((button) => button.textContent === "agy-profile-login.copy")!.click());
  expect(copy).toHaveBeenCalledWith(profile.headless_login_command, expect.any(Object));
  expect(read).not.toHaveBeenCalled();
  await act(async () => vi.advanceTimersByTimeAsync(3000));
  expect(read).toHaveBeenCalledWith("box", expect.any(AbortSignal));
  expect(dialog().textContent).toContain("agy-profile-login.verify");
  expect(changed).toHaveBeenLastCalledWith({ profiles: [{ ...profile, signed_in: true }] });
});

it("ignores late addAgyProfile resolution after unmounting", async () => {
  let resolveAdd!: (value: { profiles: (typeof profile)[] }) => void;
  add.mockReturnValueOnce(new Promise((resolve) => { resolveAdd = resolve; }));
  await act(async () => root.render(<AgyProfileWizard mid="box" onChange={changed} onClose={close} />));
  const field = dialog().querySelector<HTMLInputElement>("[data-add-id]")!;
  const next = dialog().querySelector<HTMLButtonElement>('button[type="submit"]')!;
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(field, "work");
    field.dispatchEvent(new Event("input", { bubbles: true }));
  });
  act(() => next.click());
  expect(add).toHaveBeenCalledWith("box", { id: "work", display_name: undefined });
  act(() => root.unmount());
  await act(async () => resolveAdd({ profiles: [profile] }));
  expect(changed).not.toHaveBeenCalled();
});
