// @vitest-environment jsdom
// An open page picks up a new web build (#4331): the shell's entry script tells the build; the page reloads by itself
// only when nothing would be lost, else it says so once and reloads at the next quiet moment.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  appTooOldCoordinator, CHECK_GAP_MS, hasDraft, hasOverlay, hasVerifiedSavedDraft, holdReload, isNewBuild,
  KEEP_SHELL_MESSAGE, mayReload, newVersionChecker, PREPARE_MAX_MS, prepareShell, QUIET_MS, reloadHeld,
  runningEntry, shellEntry, shellFingerprint, type Calm,
} from "./new-version";
import { KEEP_SHELL_MESSAGE as WORKER_KEEP_SHELL_MESSAGE } from "./sw-shell";

const shell = (entry: string, css = "styles-CCCC.css") =>
  `<!doctype html><html><head><base href="/"><script type="module" crossorigin src="./assets/${entry}"></script><link rel="modulepreload" crossorigin href="./assets/react-AAAA.js"><link rel="stylesheet" href="./assets/${css}"></head><body><div id="root"></div></body></html>`;

describe("the shell's build", () => {
  it("is the entry script it loads", () => {
    expect(shellEntry(shell("index-B1.js"))).toBe("/assets/index-B1.js");
    expect(shellEntry('<script src="/x.js"></script><script type=module src="/assets/index-Z.js"></script>')).toBe("/assets/index-Z.js");
  });

  it("is unknown for a page that is not the app's (a sign-in page) or a dev server", () => {
    expect(shellEntry("<html><body><form>Sign in</form></body></html>")).toBeNull();
    expect(shellEntry('<script type="module" src="/src/main.tsx"></script>')).toBeNull();
  });

  it("is new only when both sides are known and differ", () => {
    expect(isNewBuild("/assets/index-A.js", "/assets/index-B.js")).toBe(true);
    expect(isNewBuild("/assets/index-A.js", "/assets/index-A.js")).toBe(false);
    expect(isNewBuild("/assets/index-A.js", null)).toBe(false);
    expect(isNewBuild(null, "/assets/index-B.js")).toBe(false);
  });

  it("this page runs is read from its own module script", () => {
    document.head.innerHTML = '<script type="module" crossorigin src="./assets/index-RUN.js"></script>';
    expect(runningEntry(document)).toBe("/assets/index-RUN.js");
    document.head.innerHTML = "";
  });
});

describe("whether the page may reload itself", () => {
  const calm = (o: Partial<Calm> = {}): Calm => ({ hidden: false, draft: false, overlay: false, quietMs: QUIET_MS, ...o });
  it("yes when left alone or in the background", () => {
    expect(mayReload(calm())).toBe(true);
    expect(mayReload(calm({ hidden: true, quietMs: 0 }))).toBe(true);
  });
  it("not while in use, with a draft or with a dialog open, even in the background", () => {
    expect(mayReload(calm({ quietMs: QUIET_MS - 1 }))).toBe(false);
    expect(mayReload(calm({ draft: true }))).toBe(false);
    expect(mayReload(calm({ draft: true, hidden: true }))).toBe(false);
    expect(mayReload(calm({ overlay: true, hidden: true }))).toBe(false);
    // #22594: something live a reload would end (a meeting recording) holds it, however idle the page looks
    expect(mayReload(calm({ held: "录音结束后再加载", hidden: true }))).toBe(false);
  });
});

describe("the page's drafts and dialogs", () => {
  it("a text field with something typed is a draft; an empty one, focused or not, is none", () => {
    document.body.innerHTML = '<textarea id="c"></textarea><input id="s" type="search">';
    const c = document.getElementById("c") as HTMLTextAreaElement;
    c.focus();
    expect(hasDraft(document)).toBe(false);
    c.value = "half a sentence";
    expect(hasDraft(document)).toBe(true);
    c.value = "";
    (document.getElementById("s") as HTMLInputElement).value = "query";
    expect(hasDraft(document)).toBe(true);
    document.body.innerHTML = '<div contenteditable="true">note</div>';
    expect(hasDraft(document)).toBe(true);
    document.body.innerHTML = '<input type="checkbox" checked><input type="text" readonly value="x">';
    expect(hasDraft(document)).toBe(false);
  });

  it("a dialog or a menu counts as open", () => {
    document.body.innerHTML = "<main></main>";
    expect(hasOverlay(document)).toBe(false);
    document.body.innerHTML = '<div role="dialog" aria-modal="true"></div>';
    expect(hasOverlay(document)).toBe(true);
    document.body.innerHTML = '<div role="menu"></div>';
    expect(hasOverlay(document)).toBe(true);
    document.body.innerHTML = "";
  });
});

describe("the checker", () => {
  function setup(o: { served?: string | Error; calm?: Partial<Calm>; prepare?: () => Promise<unknown> } = {}) {
    const log: string[] = [];
    let now = 1_000_000;
    let served: string | Error = o.served ?? shell("index-A.js");
    let calm: Calm = { hidden: false, draft: false, overlay: false, quietMs: QUIET_MS, ...o.calm };
    const c = newVersionChecker({
      running: () => "/assets/index-A.js",
      fetchShell: async () => {
        log.push("fetch");
        if (served instanceof Error) throw served;
        return served;
      },
      prepare: o.prepare,
      calm: () => calm,
      reload: () => log.push("reload"),
      notify: (reloadNow, held) => {
        log.push(held ? `notify: ${held}` : "notify");
        reloadLater = reloadNow;
      },
      now: () => now,
    });
    let reloadLater: (() => void) | undefined;
    return {
      c,
      log,
      serve: (s: string | Error) => (served = s),
      setCalm: (x: Partial<Calm>) => (calm = { ...calm, ...x }),
      wait: (ms: number) => (now += ms),
      click: () => reloadLater?.(),
    };
  }

  it("while something live holds it, says so in the holder's words and reloads once it is let go (#22594)", async () => {
    const t = setup({ served: shell("index-B.js"), calm: { held: "录音结束后再加载", hidden: true } });
    await t.c.check(true);
    t.c.tick();
    expect(t.log).toEqual(["fetch", "notify: 录音结束后再加载"]);
    t.setCalm({ held: undefined });
    t.c.tick();
    expect(t.log).toEqual(["fetch", "notify: 录音结束后再加载", "reload"]);
  });

  it("does nothing while the hub serves the same build", async () => {
    const t = setup();
    await t.c.check(true);
    expect(t.log).toEqual(["fetch"]);
    expect(t.c.waiting()).toBe(false);
  });

  it("reloads at once when a new build is served and the page is idle", async () => {
    const t = setup({ served: shell("index-B.js") });
    await t.c.check(true);
    expect(t.log).toEqual(["fetch", "reload"]);
  });

  it("over a draft says so once instead, then reloads when the draft is gone and the page is quiet", async () => {
    const t = setup({ served: shell("index-B.js"), calm: { draft: true } });
    await t.c.check(true);
    t.c.tick();
    await t.c.check(true);
    expect(t.log).toEqual(["fetch", "notify"]);
    t.setCalm({ draft: false, quietMs: 1_000 });
    t.c.tick();
    expect(t.log).toEqual(["fetch", "notify"]);
    t.setCalm({ quietMs: QUIET_MS });
    t.c.tick();
    t.c.tick();
    expect(t.log).toEqual(["fetch", "notify", "reload"]);
  });

  it("notices a build that changed only its stylesheet, against the shell first served for this page's own build", async () => {
    const t = setup();
    await t.c.check(true);
    expect(t.c.waiting()).toBe(false);
    t.serve(shell("index-A.js", "styles-NEW.css"));
    await t.c.check(true);
    expect(t.log).toEqual(["fetch", "fetch", "reload"]);
    expect(shellFingerprint(shell("index-A.js"))).toBe("/assets/index-A.js /assets/react-AAAA.js /assets/styles-CCCC.css");
    expect(shellFingerprint("<html>sign in</html>")).toBe("");
  });

  it("reloads from the notice's button whenever the user wants", async () => {
    const t = setup({ served: shell("index-B.js"), calm: { overlay: true } });
    await t.c.check(true);
    t.click();
    expect(t.log).toEqual(["fetch", "notify", "reload"]);
  });

  it("asks again only after a gap unless forced, and keeps quiet when the hub can't be reached or answers with another page", async () => {
    const t = setup({ served: new Error("offline") });
    await t.c.check();
    await t.c.check();
    expect(t.log).toEqual(["fetch"]);
    t.wait(CHECK_GAP_MS);
    t.serve("<html>sign in</html>");
    await t.c.check();
    await t.c.check(true);
    expect(t.log).toEqual(["fetch", "fetch", "fetch"]);
    expect(t.c.waiting()).toBe(false);
  });

  describe("preparing a new build", () => {
    beforeEach(() => vi.useFakeTimers());
    afterEach(() => vi.useRealTimers());

    function pendingPreparation() {
      let finish!: () => void;
      const pending = new Promise<void>((resolve) => { finish = resolve; });
      return { prepare: vi.fn(() => pending), finish };
    }

    it("waits quietly for preparation before reloading an idle page once", async () => {
      const { prepare, finish } = pendingPreparation();
      const t = setup({ served: shell("index-B.js"), prepare });
      await t.c.check(true);
      t.c.tick();
      expect(t.log).toEqual(["fetch"]);
      finish();
      await vi.advanceTimersByTimeAsync(0);
      expect(t.log).toEqual(["fetch", "reload"]);
      await vi.advanceTimersByTimeAsync(PREPARE_MAX_MS);
      expect(t.log).toEqual(["fetch", "reload"]);
    });

    it("reloads at the preparation deadline when preparation never finishes", async () => {
      const { prepare } = pendingPreparation();
      const t = setup({ served: shell("index-B.js"), prepare });
      await t.c.check(true);
      await vi.advanceTimersByTimeAsync(PREPARE_MAX_MS - 1);
      expect(t.log).toEqual(["fetch"]);
      await vi.advanceTimersByTimeAsync(1);
      expect(t.log).toEqual(["fetch", "reload"]);
    });

    it("reloads when preparation rejects", async () => {
      const t = setup({ served: shell("index-B.js"), prepare: vi.fn().mockRejectedValue(new Error("unavailable")) });
      await t.c.check(true);
      await vi.advanceTimersByTimeAsync(0);
      expect(t.log).toEqual(["fetch", "reload"]);
    });

    it("shows the notice over a draft and reloads on click while preparation is pending", async () => {
      const { prepare, finish } = pendingPreparation();
      const t = setup({ served: shell("index-B.js"), calm: { draft: true }, prepare });
      await t.c.check(true);
      expect(t.log).toEqual(["fetch", "notify"]);
      t.click();
      expect(t.log).toEqual(["fetch", "notify", "reload"]);
      finish();
      await vi.advanceTimersByTimeAsync(0);
      expect(t.log).toEqual(["fetch", "notify", "reload"]);
    });

    it("prepares only once across repeated and overlapping forced checks", async () => {
      const { prepare } = pendingPreparation();
      const t = setup({ served: shell("index-B.js"), prepare });
      await Promise.all([t.c.check(true), t.c.check(true)]);
      await t.c.check(true);
      await t.c.check(true);
      expect(prepare).toHaveBeenCalledTimes(1);
    });

    it("prepares a new build that changed only its stylesheet", async () => {
      const { prepare } = pendingPreparation();
      const t = setup({ prepare });
      await t.c.check(true);
      expect(prepare).not.toHaveBeenCalled();
      t.serve(shell("index-A.js", "styles-NEW.css"));
      await t.c.check(true);
      expect(prepare).toHaveBeenCalledTimes(1);
      expect(t.log).toEqual(["fetch", "fetch"]);
    });
  });
});

describe("asking the service worker to prepare the shell", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("uses the same message type as the worker", () => {
    expect(KEEP_SHELL_MESSAGE).toBe(WORKER_KEEP_SHELL_MESSAGE);
  });

  it("ends immediately without a service worker", async () => {
    vi.stubGlobal("navigator", {});
    await expect(prepareShell()).resolves.toBeUndefined();
  });

  it("asks the active worker after checking for an update and ends on any reply", async () => {
    const postMessage = vi.fn((_message: unknown, _ports: MessagePort[]) => {});
    const update = vi.fn().mockImplementation(async () => {
      registration.active = { postMessage };
      throw new Error("offline");
    });
    const registration = { update, active: null as { postMessage: typeof postMessage } | null };
    const getRegistration = vi.fn().mockResolvedValue(registration);
    vi.stubGlobal("navigator", { serviceWorker: { getRegistration } });
    const prepared = vi.fn();
    const pending = prepareShell().then(prepared);
    await vi.waitFor(() => expect(postMessage).toHaveBeenCalledTimes(1));
    expect(getRegistration).toHaveBeenCalledOnce();
    expect(update).toHaveBeenCalledBefore(postMessage);
    const [[message, ports]] = postMessage.mock.calls;
    expect(message).toEqual({ type: "persona.keep-shell" });
    expect(ports).toHaveLength(1);
    expect(ports[0]).toBeInstanceOf(MessagePort);
    expect(prepared).not.toHaveBeenCalled();
    ports[0].postMessage({ ok: false });
    await pending;
    expect(prepared).toHaveBeenCalledOnce();
  });
});

// #22594: a meeting recorded in the page holds its reloads; the toast says why in the holder's words.
describe("holding the reload", () => {
  it("is the newest hold's words until each is let go", () => {
    expect(reloadHeld()).toBeUndefined();
    const a = holdReload(() => "a");
    const b = holdReload(() => "b");
    expect(reloadHeld()).toBe("b");
    b();
    expect(reloadHeld()).toBe("a");
    a();
    expect(reloadHeld()).toBeUndefined();
  });
});

describe("old-tab app_too_old draft protection", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
    sessionStorage.clear();
    document.head.innerHTML = "";
    document.body.innerHTML = "";
  });

  function rejectedPage(entry: string) {
    document.head.innerHTML = `<script type="module" src="./assets/${entry}"></script>`;
    const reload = vi.fn();
    const notify = vi.fn();
    const guard = appTooOldCoordinator({
      calm: () => ({ hidden: true, draft: false, overlay: false, quietMs: 0 }),
      draftSaved: () => false,
      reload, notify,
    });
    guard.trigger();
    return { ...guard, reload, notify };
  }

  it("limits automatic recovery across pages of the same build and leaves manual reload available", () => {
    vi.useFakeTimers();
    expect(rejectedPage("index-A.js").reload).toHaveBeenCalledOnce();
    vi.advanceTimersByTime(QUIET_MS + 1);
    const repeated = rejectedPage("index-A.js");
    expect(repeated.notify).toHaveBeenCalledOnce();
    vi.advanceTimersByTime(6 * 60_000);
    repeated.tick();
    repeated.trigger();
    expect(repeated.reload).not.toHaveBeenCalled();
    repeated.notify.mock.calls[0][0]();
    expect(repeated.reload).toHaveBeenCalledOnce();
    expect(rejectedPage("index-A.js").reload).toHaveBeenCalledOnce();
    expect(rejectedPage("index-B.js").reload).toHaveBeenCalledOnce();
  });

  it("offers a manual reload when the tab cannot persist a reload marker", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("storage blocked"); });
    const page = rejectedPage("index-A.js");
    expect(page.reload).not.toHaveBeenCalled();
    expect(page.notify).toHaveBeenCalledOnce();
  });

  function fakeStorage(entries: Record<string, string>) {
    const map = new Map(Object.entries(entries));
    return {
      get length() { return map.size; },
      key: (i: number) => [...map.keys()][i] ?? null,
      getItem: (k: string) => map.get(k) ?? null,
    };
  }

  it("promises a saved draft only when every non-empty editable field is verified in persistent draft storage", () => {
    document.body.innerHTML = '<textarea id="composer">unsent reply</textarea>';
    expect(hasVerifiedSavedDraft(document, null)).toBe(false);
    expect(hasVerifiedSavedDraft(document, fakeStorage({ "other.key": "unsent reply" }))).toBe(false);
    expect(hasVerifiedSavedDraft(document, fakeStorage({ "persona.draft:assistant": "different text" }))).toBe(false);
    expect(hasVerifiedSavedDraft(document, fakeStorage({ "persona.draft:assistant": "unsent reply" }))).toBe(true);

    // A second unpersisted text field prevents claiming all unsent text is saved.
    document.body.innerHTML = '<textarea id="composer">unsent reply</textarea><input type="text" value="unsaved note">';
    expect(hasVerifiedSavedDraft(document, fakeStorage({ "persona.draft:assistant": "unsent reply" }))).toBe(false);
    expect(hasVerifiedSavedDraft(document, fakeStorage({
      "persona.draft:assistant": "unsent reply",
      "draft:notes": "unsaved note",
    }))).toBe(true);
  });

  it("reuses mayReload() so active editors, drafts, overlays, and holds are never force-reloaded", () => {
    const log: string[] = [];
    let calm: Calm = { hidden: false, draft: true, overlay: false, quietMs: 0 };
    let saved = true;
    let reloadNow: (() => void) | undefined;
    const coord = appTooOldCoordinator({
      calm: () => calm,
      draftSaved: () => saved,
      reload: () => log.push("reload"),
      notify: (reload, info) => {
        reloadNow = reload;
        log.push(`notify:saved=${info.draftSaved}:held=${info.held ?? ""}`);
      },
    });

    coord.trigger();
    coord.tick();
    expect(log).toEqual(["notify:saved=true:held="]);

    // Clearing the draft while still active still waits for quietMs >= QUIET_MS.
    calm = { ...calm, draft: false, quietMs: QUIET_MS - 1 };
    coord.tick();
    expect(log).toEqual(["notify:saved=true:held="]);

    // Once quiet and clear, reloads automatically once.
    calm = { ...calm, quietMs: QUIET_MS };
    coord.tick();
    coord.tick();
    expect(log).toEqual(["notify:saved=true:held=", "reload"]);

    // Explicit click on a held/unverified draft reloads immediately when the user chooses.
    const log2: string[] = [];
    saved = false;
    calm = { hidden: false, draft: true, overlay: false, quietMs: 0, held: "Recording in progress" };
    const coord2 = appTooOldCoordinator({
      calm: () => calm,
      draftSaved: () => saved,
      reload: () => log2.push("reload"),
      notify: (reload, info) => {
        reloadNow = reload;
        log2.push(`notify:saved=${info.draftSaved}:held=${info.held ?? ""}`);
      },
    });
    coord2.trigger();
    expect(log2).toEqual(["notify:saved=false:held=Recording in progress"]);
    reloadNow?.();
    expect(log2).toEqual(["notify:saved=false:held=Recording in progress", "reload"]);
  });
});
