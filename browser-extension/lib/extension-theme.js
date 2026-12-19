// Install Persona Web's Warm light and default dark tokens (web/src/styles.css)
// inside the popup document and each Shadow DOM root.
(() => {
  const css = `
    :root, :host {
      color-scheme: light;
      --ext-canvas: #f0ede4;
      --ext-page: #f9f8f4;
      --ext-surface: #fffefb;
      --ext-inset: #f6f4ee;
      --ext-field: #efece4;
      --ext-hover: #ebe8df;
      --ext-line: #e3dfd4;
      --ext-line-strong: #d2cdc0;
      --ext-ink: #1f1e1b;
      --ext-ink-2: #55524b;
      --ext-ink-3: #5f5b53;
      --ext-accent: #0285ff;
      --ext-accent-ink: #0160c2;
      --ext-green: #0e6e34;
      --ext-green-tint: #e8f5ed;
      --ext-orange: #9c4700;
      --ext-needs: #007aff;
      --ext-ai: #5347cc;
      --ext-danger: #b42b33;
      --ext-danger-fill: #bd3038;
      --ext-shadow-raised: 0 0 0 1px #00000012, 0 4px 12px -2px #00000012;
      --ext-shadow-overlay: 0 0 0 1px #00000014, 0 12px 32px -4px #0000001f;
      --ext-radius-chip: 6px;
      --ext-radius-control: 8px;
      --ext-radius-card: 14px;
      --ext-radius-pill: 999px;
      --ext-border: 1px solid var(--ext-line);
      --ext-focus: 2px solid var(--ext-accent);
      --ext-action: var(--ext-accent-ink);
      --ext-action-text: #fff;
      --ext-action-hover: color-mix(in srgb, var(--ext-action) 88%, var(--ext-ink));
      --ext-accent-tint: color-mix(in srgb, var(--ext-accent) 10%, var(--ext-surface));
      --ext-danger-tint: color-mix(in srgb, var(--ext-danger) 8%, var(--ext-surface));
      --ext-danger-line: color-mix(in srgb, var(--ext-danger) 25%, var(--ext-line));
      --ext-font: Inter, -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Hiragino Sans GB", ui-sans-serif, system-ui, sans-serif;
      --ext-mono: "JetBrains Mono", "SF Mono", ui-monospace, Menlo, Consolas, monospace;
    }
    @media (prefers-color-scheme: dark) {
      :root, :host {
        color-scheme: dark;
        --ext-canvas: #0b0b0c;
        --ext-page: #111113;
        --ext-surface: #161618;
        --ext-inset: #101012;
        --ext-field: #1b1b1e;
        --ext-hover: #1e1e21;
        --ext-line: #202024;
        --ext-line-strong: #2e2e33;
        --ext-ink: #f5f5f7;
        --ext-ink-2: #a3a3ab;
        --ext-ink-3: #92929b;
        --ext-accent: #3d9aff;
        --ext-accent-ink: #7ec0ff;
        --ext-green: #67d894;
        --ext-green-tint: #3dbb7224;
        --ext-orange: #f0a66c;
        --ext-needs: #0a84ff;
        --ext-ai: #a39aff;
        --ext-danger: #ff929a;
        --ext-action-text: var(--ext-page);
        --ext-shadow-raised: 0 0 0 1px #ffffff14, 0 4px 14px #00000073;
        --ext-shadow-overlay: 0 0 0 1px #ffffff17, 0 12px 32px -4px #00000099;
      }
    }
    *, *::before, *::after { box-sizing: border-box; }
    [hidden] { display: none !important; }
    :is(button, input, select, textarea):focus-visible {
      outline: var(--ext-focus);
      outline-offset: 2px;
    }
    .persona-crosshair::before {
      content: "";
      display: block;
      width: 14px;
      height: 14px;
      border: 1.5px solid currentColor;
      border-radius: 50%;
      background: radial-gradient(circle, currentColor 2px, transparent 2.5px);
    }
  `;

  function apply(root, additional = "") {
    const doc = root.ownerDocument || root;
    const style = doc.createElement("style");
    style.textContent = additional + css;
    (root.head || root).append(style);
  }

  globalThis.PersonaExtensionTheme = { apply };
})();
