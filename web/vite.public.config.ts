import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { defineConfig, normalizePath, type Plugin } from "vite";

// Vite module IDs use forward slashes, including on Windows.
const root = normalizePath(fileURLToPath(new URL("./public-share", import.meta.url)));
const source = normalizePath(fileURLToPath(new URL("./src", import.meta.url)));
const nodeModules = normalizePath(fileURLToPath(new URL("./node_modules", import.meta.url)));
const paletteID = "\0virtual:public-share-palette";

// Explicit allowlist of pure Markdown parsing and syntax-highlighting packages permitted in the isolated public viewer.
const allowedPackages = new Set([
  "ccount",
  "debug",
  "decode-named-character-reference",
  "devlop",
  "escape-string-regexp",
  "get-east-asian-width",
  "highlight.js",
  "lowlight",
  "mdast-util-find-and-replace",
  "mdast-util-from-markdown",
  "mdast-util-gfm",
  "mdast-util-gfm-autolink-literal",
  "mdast-util-gfm-footnote",
  "mdast-util-gfm-strikethrough",
  "mdast-util-gfm-table",
  "mdast-util-gfm-task-list-item",
  "mdast-util-to-string",
  "micromark",
  "micromark-core-commonmark",
  "micromark-extension-cjk-friendly",
  "micromark-extension-cjk-friendly-util",
  "micromark-extension-gfm",
  "micromark-extension-gfm-autolink-literal",
  "micromark-extension-gfm-footnote",
  "micromark-extension-gfm-strikethrough",
  "micromark-extension-gfm-table",
  "micromark-extension-gfm-task-list-item",
  "micromark-factory-destination",
  "micromark-factory-label",
  "micromark-factory-space",
  "micromark-factory-title",
  "micromark-factory-whitespace",
  "micromark-util-character",
  "micromark-util-chunked",
  "micromark-util-classify-character",
  "micromark-util-combine-extensions",
  "micromark-util-decode-numeric-character-reference",
  "micromark-util-decode-string",
  "micromark-util-edit-map",
  "micromark-util-html-tag-name",
  "micromark-util-normalize-identifier",
  "micromark-util-resolve-all",
  "micromark-util-subtokenize",
  "micromark-util-symbol",
  "ms",
  "unist-util-is",
  "unist-util-stringify-position",
  "unist-util-visit-parents",
]);

function allowedNodeModule(id: string): boolean {
  const clean = id.replace(/^\0/, "").split("?")[0];
  if (!clean.startsWith(`${nodeModules}/`)) return false;
  const rel = clean.slice(nodeModules.length + 1);
  const parts = rel.split("/");
  const pkg = parts[0]?.startsWith("@") ? `${parts[0]}/${parts[1] ?? ""}` : parts[0] ?? "";
  return allowedPackages.has(pkg);
}

const palette: Plugin = {
  name: "public-share-palette",
  resolveId(id) {
    if (id === "virtual:public-share-palette") return `${paletteID}.css`;
  },
  load(id) {
    if (id !== `${paletteID}.css`) return;
    const css = readFileSync(`${source}/styles.css`, "utf8");
    const roles = [
      "page",
      "surface",
      "inset",
      "hover",
      "hover-2",
      "field",
      "ink",
      "ink-2",
      "ink-3",
      "line",
      "line-strong",
      "accent",
      "accent-ink",
      "ai",
      "green",
      "orange",
      "red",
      "shadow-hairline",
      "shadow-card",
      "shadow-raised",
    ];
    return [":root", ".dark"]
      .map((selector) => {
        const block = css.split(`${selector} {`)[1]?.split("}")[0];
        if (!block) throw new Error("Missing design-system palette");
        return `${selector}{${roles
          .map((role) => {
            const match = new RegExp(`--${role}:([^;]+);`).exec(block);
            if (!match) throw new Error(`Missing design-system role ${role}`);
            return `--${role}:${match[1]};`;
          })
          .join("")}}`;
      })
      .join("\n");
  },
};

// Positive transitive allowlist, enforced on actual emitted chunks (including any dynamic import).
const isolation: Plugin = {
  name: "public-share-isolation",
  generateBundle(_, bundle) {
    const modules = new Set<string>();
    for (const entry of Object.values(bundle)) {
      if (entry.type !== "chunk") continue;
      for (const id of entry.moduleIds) {
        const allowed =
          id.startsWith(`${root}/`) ||
          id === `${source}/ui/share-tokens.css` ||
          /^.*\/src\/i18n\/locales\/(en|zh-Hans|ja)\/(public-share|ui-disclosure)\.json$/.test(id) ||
          id.startsWith(paletteID) ||
          id === "\0vite/modulepreload-polyfill.js" ||
          id === "\0vite/preload-helper.js" ||
          id === "\0rolldown/runtime.js" ||
          allowedNodeModule(id);
        if (!allowed) this.error(`Public viewer imported a module outside its isolated graph: ${id}`);
        const normalized = id
          .replace(/^\0/, "")
          .replace(root, "public-share")
          .replace(source, "src")
          .replace(nodeModules, "node_modules");
        modules.add(normalized);
      }
      if ([...entry.imports, ...entry.dynamicImports].some((name) => !name.startsWith("share-assets/"))) {
        this.error("Public viewer import left its asset namespace");
      }
    }
    if (Object.keys(bundle).some((name) => name !== "index.html" && !name.startsWith("share-assets/"))) {
      this.error("Public viewer emitted a non-public artifact");
    }
    this.emitFile({ type: "asset", fileName: "share-assets/graph.json", source: JSON.stringify({ modules: [...modules].sort() }) });
  },
};

export default defineConfig({
  root,
  publicDir: false,
  base: "/",
  plugins: [palette, isolation],
  server: {
    host: "127.0.0.1",
    fs: { allow: [fileURLToPath(new URL(".", import.meta.url))] },
    proxy: {
      "/api/public/agent-shares/": {
        target: process.env.PERSONA_SHARE_FIXTURE_ORIGIN || "http://127.0.0.1:18661",
        changeOrigin: false,
      },
    },
  },
  build: {
    outDir: "../dist/public-share",
    emptyOutDir: true,
    target: "es2022",
    sourcemap: false,
    rolldownOptions: {
      output: {
        entryFileNames: "share-assets/[name]-[hash].js",
        chunkFileNames: "share-assets/[name]-[hash].js",
        assetFileNames: "share-assets/[name]-[hash][extname]",
      },
    },
  },
});
