import { readFileSync } from "node:fs";

const source = readFileSync(process.argv[2], "utf8");
const scenario = process.env.PERSONA_BROWSER_SITE_SCENARIO || "allow";
const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
const nativeJSONParse = JSON.parse;
const nativeJSONStringify = JSON.stringify;
const nativeString = String;
const openedSpaces = [];

function event(url, resourceType, requestId) {
  return {
    method: "Fetch.requestPaused",
    params: {
      requestId,
      resourceType,
      frameId: "main",
      request: { url },
    },
  };
}

class FakePage {
  constructor(name = "p1") {
    this.name = name;
    this.current = "about:blank";
    this.queued = [];
    this.calls = [];
    this.gotoCalls = [];
  }

  async url() {
    return this.current;
  }

  async title() {
    return "Fake page";
  }

  async goto(url, options = {}) {
    this.gotoCalls[this.gotoCalls.length] = url;
    this.current = new URL(url).href;
    if (scenario === "redirect" && url.startsWith("https://allowed.example/")) {
      setTimeout(() => { this.queued[this.queued.length] = event("https://evil.example/redirected", "Document", "redirect-1"); }, 10);
    }
    if (scenario === "subresource") {
      setTimeout(() => { this.queued[this.queued.length] = event("https://images.example/pixel.png", "Image", "image-1"); }, 10);
    }
    return { url: this.current, options };
  }

  async reload() {
    return { url: this.current };
  }

  async cdp(method, params = {}) {
    this.calls[this.calls.length] = { method, params };
    if (method === "Page.getFrameTree") {
      return { frameTree: { frame: { id: "main" } } };
    }
    if (method === "Page.navigate") {
      const wire = nativeJSONStringify(params);
      this.current = nativeJSONParse(wire).url;
      return { wire };
    }
    if (method === "Fetch.continueRequest" && params.requestId === "image-1") {
      console.error("subresource-continued");
    }
    return {};
  }

  async events() {
    const out = this.queued;
    this.queued = [];
    return out;
  }

  async snapshot() {
    return "snapshot";
  }

  async screenshot() {
    return "/tmp/fake.png";
  }

  async waitForTimeout(ms) {
    await new Promise((resolve) => setTimeout(resolve, ms));
  }

  async waitForEvent(event) {
    if (event === "download") {
      return {
        suggestedFilename: "fixture.txt",
        page: () => new FakePage("download"),
      };
    }
    return null;
  }

  async evaluate() {
    return null;
  }

  async click() {
    return undefined;
  }

  async waitForLoadState() {
    return undefined;
  }
}

const first = new FakePage();
const task = {
  page: () => first,
  getPage: async () => first,
  pages: async () => [first],
  tabs: async () => [{ targetId: "one", url: first.current, label: "Main", active: true, openedBy: "persona", page: first }],
  newPage: async () => new FakePage("p2"),
  adopt: async (page) => {
    if (!(page instanceof FakePage)) throw new Error("adopt needs an UnmanagedPage");
    return page;
  },
  userPage: () => null,
  cdp: async (method, params = {}) => ({
    method: nativeString(method),
    wireMethod: nativeJSONParse(nativeJSONStringify(method)),
    wire: nativeJSONStringify(params),
  }),
  finish: async () => ({ spaces: openedSpaces }),
};

globalThis.taskSpace = async (name) => {
  openedSpaces[openedSpaces.length] = nativeString(name ?? "");
  if (scenario === "current-disallowed") first.current = "https://evil.example/";
  return task;
};
globalThis.claimTaskSpace = globalThis.taskSpace;
globalThis.takeOverTaskSpace = globalThis.taskSpace;

try {
  await new AsyncFunction(source)();
} catch (error) {
  console.error(error && error.stack || String(error));
  process.exitCode = 1;
}

setTimeout(() => process.exit(process.exitCode || 0), 20).unref();
