// A model's reference price in the model panel (docs/web/web.md "Quota and prices"), in figures: a row says input /
// output per one million tokens ("$4 / $20", in words for its tooltip and a screen reader) in the room its name and
// buttons leave; the details (the columns' effort column, the setup flyout) list every figure the price states, or say
// that the price is unknown. A provider's Default row stands for whatever the provider runs, not a model of its own, so
// it says nothing about a price.
import { Fragment } from "react";
import { t } from "../../i18n";
import { knownPrice, priceAmount, priceLines, priceShort, type PanelModel, type PanelPrice, type PriceLine, type PriceLineKind } from "../../lib/model-panel";
import { cx } from "../atoms";

const LABELS: Record<PriceLineKind, () => string> = {
  input: () => t("ui-modelpanel.price_input"),
  output: () => t("ui-modelpanel.price_output"),
  cache_read: () => t("ui-modelpanel.price_cache_read"),
  cache_write: () => t("ui-modelpanel.price_cache_write"),
  cache_write_5m: () => t("ui-modelpanel.price_cache_write_5m"),
  cache_write_1h: () => t("ui-modelpanel.price_cache_write_1h"),
};

/** The row's figures in words: "Per 1M tokens: input $4, output $20". */
export const priceWords = (price: PanelPrice) => t("ui-modelpanel.price_words", { input: priceAmount(price.input), output: priceAmount(price.output) });

/** A row's "$4 / $20" at its right, before what a pick applies or its route, in the room the name and the buttons
 *  leave; nothing when the price is unknown (the details say so) and nothing on a provider's Default row. */
export function RowPrice({ model }: { model: PanelModel }) {
  if (model.providerDefault) return null;
  const price = knownPrice(model.price);
  if (!price) return null;
  const words = priceWords(price);
  return (
    // the price gives way first: its box starts at no width and takes only the room left over (flex-1), so the name
    // never truncates for it; one line high, the figures wrap under that line, out of sight, when they don't fit there
    // whole, so they are never cut either (the empty first item keeps the line). The details still say them.
    <span data-row-price-room className="flex h-5 min-w-0 flex-1 flex-wrap justify-end overflow-hidden">
      <span aria-hidden className="h-5 w-0" />
      <span data-row-price title={words} className="shrink-0 text-submeta leading-5 whitespace-nowrap text-ink-3 tabular-nums">
        <span aria-hidden>{priceShort(price)}</span>
        <span className="sr-only">{words}</span>
      </span>
    </span>
  );
}

/** The whole breakdown per one million tokens, one figure a line; "Price unknown" when there is none. */
export function PriceDetails({ model, className }: { model: PanelModel; className?: string }) {
  if (model.providerDefault) return null;
  const price = knownPrice(model.price);
  if (!price) {
    return (
      <div data-price-unknown className={className}>
        <span className="text-ink-3">{t("ui-modelpanel.price_unknown")}</span>
      </div>
    );
  }
  const lines = priceLines(price);
  // cache writes that cost differently for 5 minutes and 1 hour: a heading over a list of their own, outside the first
  // one, as a heading is no term of a list that pairs each term with its figure (priceLines puts them last)
  const at = lines.findIndex((line) => line.amount === undefined);
  return (
    <div data-model-price className={className}>
      <div className="text-ink-3">{t("ui-modelpanel.price_per_million")}</div>
      <PriceList lines={at < 0 ? lines : lines.slice(0, at)} />
      {at >= 0 && (
        <>
          <div data-price-heading className="min-w-0 text-ink-3">{LABELS[lines[at].kind]()}</div>
          <PriceList lines={lines.slice(at + 1)} indent />
        </>
      )}
    </div>
  );
}

/** Figures as a definition list: the term, and its amount right-aligned. */
function PriceList({ lines, indent }: { lines: readonly PriceLine[]; indent?: boolean }) {
  return (
    <dl className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 tabular-nums">
      {lines.map((line) => (
        <Fragment key={line.kind}>
          <dt className={cx("min-w-0 text-ink-3", indent && "pl-3")}>{LABELS[line.kind]()}</dt>
          <dd className="text-right font-medium whitespace-nowrap text-ink">{line.amount}</dd>
        </Fragment>
      ))}
    </dl>
  );
}
