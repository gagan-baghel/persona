import { fileURLToPath } from "node:url";
import { build, normalizePath } from "vite";
import { describe, expect, it } from "vitest";

const configFile = fileURLToPath(new URL("../vite.review.config.ts", import.meta.url));
const buildReview = (plugins = []) => build({ configFile, logLevel: "silent", plugins, build: { write: false } });

describe("public review viewer build isolation", () => {
  it("builds the allowed graph and records portable paths", async () => {
    const { output } = await buildReview();
    const graph = output.find((entry) => entry.fileName === "review-assets/graph.json");
    expect(graph?.type).toBe("asset");
    const { modules } = JSON.parse(graph.source);
    expect(modules).toContain("public-review/main.ts");
    expect(modules).toContain("src/ui/share-tokens.css");
    expect(modules).toContain("src/i18n/locales/en/public-review.json");
    expect(modules).toContain("src/i18n/locales/ja/public-review.json");
    expect(modules).toContain("src/i18n/locales/zh-Hans/public-review.json");
    expect(modules.every((id) => !id.includes("\\") && !/^(?:[A-Za-z]:|\/)/.test(id))).toBe(true);
    expect(output.every((entry) => entry.fileName === "index.html" || entry.fileName.startsWith("review-assets/"))).toBe(true);
  });

  it("rejects any module outside the public review viewer's allowed graph", async () => {
    const forbidden = "\0private-review-client-test";
    const injection = {
      name: "inject-private-review-client-test",
      transform(code, id) {
        if (normalizePath(id).endsWith("/public-review/main.ts")) return `import "virtual:private-review-client-test";\n${code}`;
      },
      resolveId(id) { if (id === "virtual:private-review-client-test") return forbidden; },
      load(id) { if (id === forbidden) return "globalThis.__privateReviewClientTest = true;"; },
    };
    await expect(buildReview([injection])).rejects.toThrow(`Public review viewer imported a module outside its isolated graph: ${forbidden}`);
  });
});
