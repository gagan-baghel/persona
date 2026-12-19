// UI version 16 as the web reads it (docs/extensions/extensions.md "UI version 16: header thumbnails"):
// optional header.thumbnail (wide or square cover art, mutually exclusive with avatar), advertised only
// over HTTP extension views while native stream protocol 1 remains unchanged.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { readView, UI_VERSION, uiContext } from "./extension-ui";
import { NATIVE_UI_VERSION } from "./extension-view-cache";

const example = (rel: string) => JSON.parse(readFileSync(new URL(`../../../schema/extension/examples/${rel}`, import.meta.url), "utf8"));
const HUB_PATH = "/api/v1/extensions/media/-/image/eyJhIjoxfQ.c2ln";

describe("UI 16: header thumbnails", () => {
  it("advertises UI v18 across HTTP and native stream views", () => {
    expect(UI_VERSION).toBe(18);
    expect(uiContext().ui_version).toBe(18);
    expect(NATIVE_UI_VERSION).toBe(18);
  });

  it("parses View.v16-header-thumbnail.json completely", () => {
    const view = readView(example("View.v16-header-thumbnail.json"));
    expect(view.sections).toHaveLength(1);
    const header = view.sections[0]?.items[0];
    expect(header).toMatchObject({
      type: "header",
      key: "album",
      title: "Field recordings",
      subtitle: "Sounds of the coast",
      thumbnail: { ref: "coast-cover", aspect: "wide" },
    });
    expect(header?.avatar).toBeUndefined();
  });

  it("reads https url and hub-signed path with wide, square, or omitted aspect", () => {
    const view = readView({
      sections: [{
        items: [
          { type: "header", title: "Wide cover", thumbnail: { url: "https://example.com/wide.jpg", aspect: "wide" } },
          { type: "header", title: "Square cover", thumbnail: { ref: "cover", path: HUB_PATH, aspect: "square" } },
          { type: "header", title: "Default aspect", thumbnail: { url: "https://example.com/default.jpg" } },
          { type: "header", title: "Unknown aspect", thumbnail: { url: "https://example.com/unknown.jpg", aspect: "portrait" } },
        ],
      }],
    });
    const [wide, square, def, unknown] = view.sections[0].items;
    expect(wide.thumbnail).toEqual({ url: "https://example.com/wide.jpg", aspect: "wide" });
    expect(square.thumbnail).toEqual({ ref: "cover", path: HUB_PATH, aspect: "square" });
    expect(def.thumbnail).toEqual({ url: "https://example.com/default.jpg" });
    expect(unknown.thumbnail).toEqual({ url: "https://example.com/unknown.jpg" });
  });

  it("drops unsafe or unreadable header thumbnails without dropping the header", () => {
    const view = readView({
      sections: [{
        items: [
          { type: "header", title: "HTTP", thumbnail: { url: "http://example.com/a.jpg", aspect: "wide" } },
          { type: "header", title: "Creds", thumbnail: { url: "https://user:pass@example.com/a.jpg" } },
          { type: "header", title: "Forged path", thumbnail: { path: "/api/v1/sessions/x/image" } },
          { type: "header", title: "Empty object", thumbnail: {} },
          { type: "header", title: "Wrong type", thumbnail: "not-an-object" },
        ],
      }],
    });
    expect(view.sections[0].items.map((i) => i.title)).toEqual(["HTTP", "Creds", "Forged path", "Empty object", "Wrong type"]);
    for (const item of view.sections[0].items) {
      expect(item.thumbnail).toBeUndefined();
    }
  });

  it("drops header.thumbnail when avatar is also present (mutually exclusive)", () => {
    const view = readView(example("invalid/View.header-avatar-thumbnail.json"));
    const header = view.sections[0]?.items[0];
    expect(header?.type).toBe("header");
    expect(header?.title).toBe("Field recordings");
    expect(header?.avatar).toEqual({ text: "FR" });
    expect(header?.thumbnail).toBeUndefined();
  });
});
