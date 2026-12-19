import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { defineConfig, normalizePath, type Plugin } from "vite";

// Vite module IDs use forward slashes, including on Windows.
const root = normalizePath(fileURLToPath(new URL("./public-review", import.meta.url)));
const source = normalizePath(fileURLToPath(new URL("./src", import.meta.url)));
const paletteID = "\0virtual:public-review-palette";

const palette: Plugin = {
  name: "public-review-palette",
  resolveId(id) {
    if (id === "virtual:public-review-palette") return `${paletteID}.css`;
  },
  load(id) {
    if (id !== `${paletteID}.css`) return;
    const css = readFileSync(`${source}/styles.css`, "utf8");
    const roles = ["page", "canvas", "surface", "inset", "field", "hover", "ink", "ink-2", "ink-3", "line", "line-strong", "accent", "accent-ink", "accent-tint", "ai", "orange", "red", "green", "shadow-hairline", "shadow-overlay"];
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
  name: "public-review-isolation",
  generateBundle(_, bundle) {
    const modules = new Set<string>();
    for (const entry of Object.values(bundle)) {
      if (entry.type !== "chunk") continue;
      for (const id of entry.moduleIds) {
        const allowed =
          id.startsWith(`${root}/`) ||
          id === `${source}/ui/share-tokens.css` ||
          /^.*\/src\/i18n\/locales\/(en|zh-Hans|ja)\/public-review\.json$/.test(id) ||
          id.startsWith(paletteID) ||
          id === "\0vite/modulepreload-polyfill.js" ||
          id === "\0vite/preload-helper.js" ||
          id === "\0rolldown/runtime.js";
        if (!allowed) this.error(`Public review viewer imported a module outside its isolated graph: ${id}`);
        modules.add(id.replace(/^\0/, "").replace(root, "public-review").replace(source, "src"));
      }
      if ([...entry.imports, ...entry.dynamicImports].some((name) => !name.startsWith("review-assets/"))) {
        this.error("Public review viewer import left its asset namespace");
      }
    }
    if (Object.keys(bundle).some((name) => name !== "index.html" && !name.startsWith("review-assets/"))) {
      this.error("Public review viewer emitted a non-public artifact");
    }
    this.emitFile({ type: "asset", fileName: "review-assets/graph.json", source: JSON.stringify({ modules: [...modules].sort() }) });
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
      "/api/public/reviews/": {
        target: process.env.PERSONA_REVIEW_FIXTURE_ORIGIN || "http://127.0.0.1:18660",
        changeOrigin: false,
      },
    },
  },
  build: {
    outDir: "../dist/public-review",
    emptyOutDir: true,
    target: "es2022",
    sourcemap: false,
    rolldownOptions: {
      output: {
        entryFileNames: "review-assets/[name]-[hash].js",
        chunkFileNames: "review-assets/[name]-[hash].js",
        assetFileNames: "review-assets/[name]-[hash][extname]",
      },
    },
  },
});
