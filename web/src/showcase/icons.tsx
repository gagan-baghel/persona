// Dev only (icons.html, not built): the icon library's overview for review. Each icon in its inventory category, at the
// five sizes it is drawn at (12 and 14 px are most of the web's real uses), with its canonical name and earlier names, in
// a light and a dark column (the dark column is a `.dark` container: the tokens turn with it). A cell's "8×" opens its
// 16 px @1x pixels, eight times larger over a pixel grid. At the end: the three pairs the inventory suggests merging,
// drawn both ways, and every icon beside the circle and square references for weight.
import { StrictMode, useEffect, useRef } from "react";
import { createRoot } from "react-dom/client";
import "../styles.css";
import { DisclosureSection } from "../ui/DisclosureSection";
import { Icon,iconNodes, iconStroke, loadLaterIcons, type CanonicalIconName } from "../ui/icon-library/Icon";
import meta from "../ui/icon-library/icons.json";

type Meta = { name: CanonicalIconName; category: string; aliases: string[]; tags: string[]; filled: "never" | "state" | "always"; hugeicons: string | null };
const ICONS = meta as Meta[];

const CATEGORIES: Record<string, string> = {
  "1.1": "Navigation and layout",
  "1.2": "Actions",
  "1.3": "Arrows and trends",
  "1.4": "Status, alerts and security",
  "1.5": "Objects and content",
  "1.6": "People, devices and connections",
  "1.7": "Development and code",
  "1.8": "Media and calls",
  "1.9": "Home and life",
};
const SIZES = [12, 14, 16, 20, 24];
/** The inventory's three suggested merges, both shapes drawn for the owner to choose. */
const MERGES: [CanonicalIconName, CanonicalIconName, string][] = [
  ["pencil-line", "pencil", "Edit: with its base line, or the plain pencil"],
  ["mesh", "network", "Peers (admin) and the Persona server: a triangle of peers, or a tree from one server"],
  ["check-line", "hand", "Waiting for you: a check over a line, or a raised hand"],
];

const q = new URLSearchParams(location.search);
const only = q.get("theme");

/** An icon as a standalone SVG string at `size`, stroked in `color` (for the pixel view's canvas). */
function svgString(name: CanonicalIconName, size: number, color: string, filled: boolean): string {
  const body = (iconNodes(name) ?? []).map(([tag, attrs]) => `<${tag} ${Object.entries(attrs).map(([k, v]) => `${k}="${v}"`).join(" ")}/>`).join("");
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 24 24" fill="${filled ? color : "none"}" stroke="${color}" stroke-width="${iconStroke(size)}" stroke-linecap="round" stroke-linejoin="round">${body}</svg>`;
}

/** 16 px @1x, eight times larger, over its pixel grid. */
function Pixels({ name }: { name: CanonicalIconName }) {
  const ref = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    const big = ref.current!;
    const color = getComputedStyle(big).color;
    const grid = getComputedStyle(big).getPropertyValue("--line").trim() || "#8884";
    const img = new Image();
    img.onload = () => {
      const small = document.createElement("canvas");
      small.width = small.height = 16;
      small.getContext("2d")!.drawImage(img, 0, 0, 16, 16);
      const g = big.getContext("2d")!;
      g.imageSmoothingEnabled = false;
      g.clearRect(0, 0, 128, 128);
      g.drawImage(small, 0, 0, 128, 128);
      g.strokeStyle = grid;
      g.lineWidth = 1;
      for (let i = 0; i <= 16; i++) {
        g.beginPath(); g.moveTo(i * 8 + 0.5, 0); g.lineTo(i * 8 + 0.5, 128); g.stroke();
        g.beginPath(); g.moveTo(0, i * 8 + 0.5); g.lineTo(128, i * 8 + 0.5); g.stroke();
      }
    };
    img.src = `data:image/svg+xml,${encodeURIComponent(svgString(name, 16, color, false))}`;
  }, [name]);
  return <canvas ref={ref} width={128} height={128} className="mt-2 block text-ink" style={{ width: 128, height: 128 }} data-pixels={name} />;
}

function Cell({ icon }: { icon: Meta }) {
  return (
    <div className="rounded-card border border-line bg-surface px-3 py-2.5" data-icon={icon.name}>
      <div className="flex items-end gap-3 text-ink">
        {SIZES.map((s) => (
          <span key={s} className="flex flex-col items-center gap-1">
            <Icon name={icon.name} size={s} />
            <span className="text-submeta leading-none text-ink-3 tabular-nums">{s}</span>
          </span>
        ))}
        {icon.filled !== "never" && (
          <span className="flex flex-col items-center gap-1 border-l border-line pl-3">
            <Icon name={icon.name} size={16} filled />
            <span className="text-submeta leading-none text-ink-3">{icon.filled === "always" ? "filled" : "on"}</span>
          </span>
        )}
      </div>
      <div className="mt-2 font-mono text-submeta leading-4 text-ink">{icon.name}</div>
      <div className="font-mono text-submeta leading-4 text-ink-2">{icon.hugeicons ? `Hugeicons ${icon.hugeicons}` : "own drawing (svg/)"}</div>
      <div className="min-h-4 font-mono text-submeta leading-4 text-ink-3">{icon.aliases.length ? icon.aliases.join(" · ") : " "}</div>
      <DisclosureSection lazy className="mt-1 text-submeta text-ink-3" headerClassName="flex min-w-0 items-center gap-1 select-none" header="8× (16 px @1x)">
        <Pixels name={icon.name} />
      </DisclosureSection>
    </div>
  );
}

function Column({ dark }: { dark: boolean }) {
  return (
    <section className={`${dark ? "dark " : ""}min-w-0 flex-1 bg-page p-6 text-ink`} data-column={dark ? "dark" : "light"}>
      <h2 className="mb-4 text-meta font-semibold text-ink-2">{dark ? "Dark" : "Light"}</h2>
      {Object.entries(CATEGORIES).map(([cat, title]) => {
        const icons = ICONS.filter((i) => i.category === cat);
        return (
          <div key={cat} className="mb-8">
            <h3 className="mb-3 text-card-title font-semibold">
              {cat} {title} <span className="font-normal text-ink-3">· {icons.length}</span>
            </h3>
            <div className="grid gap-2" style={{ gridTemplateColumns: "repeat(auto-fill, minmax(176px, 1fr))" }}>
              {icons.map((i) => <Cell key={i.name} icon={i} />)}
            </div>
          </div>
        );
      })}
      <div className="mb-8">
        <h3 className="mb-1 text-card-title font-semibold">Suggested merges · for the owner to choose</h3>
        <p className="mb-3 text-label text-ink-3">The inventory marks three pairs; both shapes are drawn, at the sizes they are used.</p>
        <div className="grid gap-2" style={{ gridTemplateColumns: "repeat(auto-fill, minmax(300px, 1fr))" }}>
          {MERGES.map(([a, b, what]) => (
            <div key={a} className="rounded-card border border-line bg-surface p-3">
              <div className="mb-2 text-label text-ink-2">{what}</div>
              {[a, b].map((n) => (
                <div key={n} className="flex items-center gap-3 py-1 text-ink">
                  {[12, 14, 16, 24].map((s) => <Icon key={s} name={n} size={s} />)}
                  <span className="font-mono text-submeta">{n}</span>
                </div>
              ))}
            </div>
          ))}
        </div>
      </div>
      <div>
        <h3 className="mb-1 text-card-title font-semibold">Weight · each icon between circle and square, 24 px</h3>
        <p className="mb-3 text-label text-ink-3">Squint, or blur the page: no icon should stand out lighter or heavier than its neighbours.</p>
        <div className="flex flex-wrap gap-x-4 gap-y-2 text-ink">
          {ICONS.map((i) => (
            <span key={i.name} className="flex items-center gap-1" title={i.name}>
              <Icon name="circle" size={24} />
              <Icon name={i.name} size={24} />
              <Icon name="square" size={24} />
            </span>
          ))}
        </div>
      </div>
    </section>
  );
}

function Overview() {
  const total = ICONS.length;
  const aliases = ICONS.reduce((n, i) => n + i.aliases.length, 0);
  return (
    <main className="min-h-screen bg-page text-ink" style={{ fontFamily: "var(--font-sans, system-ui)" }}>
      <header className="border-b border-line bg-surface px-6 py-5">
        <h1 className="text-xl font-semibold">Persona icon library (Hugeicons) · {total} icons</h1>
        <p className="mt-1 text-label text-ink-3">
          Hugeicons' free icons (MIT), converted at build time: one path per icon, coordinates to 1 decimal, stroke 2 with round caps and joins on the
          root at every size. {total} icons in {Object.keys(CATEGORIES).length} categories, {aliases} earlier names kept as aliases.
        </p>
      </header>
      <div className="flex">
        {only !== "dark" && <Column dark={false} />}
        {only !== "light" && <Column dark />}
      </div>
    </main>
  );
}

void loadLaterIcons().then(() =>
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <Overview />
    </StrictMode>,
  ),
);
