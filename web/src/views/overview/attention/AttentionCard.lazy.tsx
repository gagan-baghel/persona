import { lazyPage } from "../../../lib/lazy-page";

// Home imports only this tiny registration. The data-aware card, its models and its charts arrive as one
// deferred chunk; ExtensionChart remains independently lazy through OverviewChart/view-sections-lazy.
//
// Deliberately no idle preload option: the card's chunk plus TodosV2AttentionPrefs and attention-signals-runtime
// add ~37 KB to the idle preload tier, which has a fixed byte budget (src/startup-preload.ts IDLE_TIER_BUDGET)
// and was already near its ceiling; marking this card idle made `vite build` fail the startup-preload gate
// (#23881). The card is part of the Overview Home renders, so its chunk loads on first mount like every other
// non-idle lazy card (and via loadPages in tests), with the Suspense fallback covering the chunk fetch.
export const AttentionCard = lazyPage(() => import("./AttentionCard").then((m) => m.AttentionMetricsCard));
