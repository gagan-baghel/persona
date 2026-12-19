// Pure helpers for the Markdown rehype plugin (ui/markdown-rehype.ts), which also runs in the Markdown worker. A
// DOM/React-free copy of the two small helpers in ui/PathLinks.tsx: kept apart so the worker can import them without
// pulling PathLinks' React/UI graph (which also keeps the first-screen chunk graph unchanged).

// A command option's value is meaningful as written, even when it links to a file.
export function optionValue(text: string) {
  return /(?:^|\s)-{1,2}[a-zA-Z][\w-]*(?:=|\s+)["'`]?$/.test(text);
}

// Compare suffixes on directory boundaries. Keep the original separators in the label, including Windows backslashes.
export function pathNames(paths: string[]) {
  const all = [...new Set(paths)].map((path) => [path, path.replaceAll("\\", "/")] as const);
  return new Map(all.map(([path, normalized]) => {
    let at = normalized.lastIndexOf("/") + 1;
    while (at > 0 && all.some(([other, candidate]) => other !== path && `/${candidate}`.endsWith(`/${normalized.slice(at)}`))) {
      at = at > 1 ? normalized.lastIndexOf("/", at - 2) + 1 : 0;
    }
    return [path, path.slice(at)];
  }));
}
