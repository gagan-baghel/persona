/** @jsxImportSource @webspatial/react-sdk */
// Lazy-loaded WebSpatial 2.0 runtime bridge for PICO Space Pro (PICO OS 6).
// Ordinary 2D browsers pass children through with zero overhead and never load `@webspatial/react-sdk` or `spatial.css`.
import { lazy, Suspense, useEffect, useState, type ComponentType, type ReactNode } from "react";
import { t } from "../i18n";
import { getToken } from "../lib/api";
import { COLLAPSED_KEY, getLayout, setSidebarCollapsed } from "../lib/layout";
import { isWebSpatialRuntime, setSpatialDemoActive, setSpatialDocumentState, useSpatialDemo } from "../lib/spatial";
import "./spatial.css";

const SpatialCockpitDemo = lazy(() =>
  import("./SpatialCockpitDemo").then((m) => ({ default: m.SpatialCockpitDemo })),
);

type SpatialBootComponent = ComponentType<{
  children: ReactNode;
  onReady?: () => void;
  onError?: (error: unknown) => void;
}>;

interface LoadedWebSpatialSdk {
  SpatialBoot: SpatialBootComponent;
  useSpatialReady: () => boolean;
  bootSpatial?: () => Promise<void>;
}

let cachedSdk: LoadedWebSpatialSdk | null = null;

/** Preloads `@webspatial/react-sdk` before initial render when running inside a spatial runtime. */
export async function preloadWebSpatialSdk(): Promise<LoadedWebSpatialSdk | null> {
  if (!isWebSpatialRuntime()) return null;
  if (cachedSdk) return cachedSdk;
  try {
    const mod = await import("@webspatial/react-sdk");
    const sdk: LoadedWebSpatialSdk = {
      SpatialBoot: mod.SpatialBoot,
      useSpatialReady: mod.useSpatialReady,
      bootSpatial: mod.bootSpatial,
    };
    cachedSdk = sdk;
    try {
      await sdk.bootSpatial?.();
    } catch {
      // Allow <SpatialBoot> to drive readiness or fall back cleanly on boot errors.
    }
    return sdk;
  } catch {
    return null;
  }
}

/** Test helper to clear the cached dynamic SDK module between isolated runs. */
export function resetSpatialBridgeForTest(): void {
  cachedSdk = null;
}

function SpatialReadySync({ useSpatialReady, children }: { useSpatialReady: () => boolean; children: ReactNode }) {
  const ready = useSpatialReady();
  useEffect(() => {
    setSpatialDocumentState(true, ready);
  }, [ready]);
  return <>{children}</>;
}

function SpatialBody({ children }: { children: ReactNode }) {
  const demo = useSpatialDemo();
  const signedIn = Boolean(getToken());
  if (demo) {
    return (
      <Suspense fallback={null}>
        <SpatialCockpitDemo onExit={() => setSpatialDemoActive(false)} />
      </Suspense>
    );
  }
  return (
    <>
      {children}
      {!signedIn && (
        <div className="sp-bottom-ornament" data-spatial-demo-launcher enable-xr>
          <button
            type="button"
            className="sp-pill-btn"
            data-spatial-try-demo
            onClick={() => setSpatialDemoActive(true)}
          >
            {t("spatial.try_demo_button")}
          </button>
        </div>
      )}
    </>
  );
}

/**
 * Wraps the app in WebSpatial's `<SpatialBoot>` when a WebSpatial runtime is detected, syncing spatial
 * readiness onto `document.documentElement` (`data-spatial="true"` + `html.is-spatial`), defaulting to the
 * collapsed leading vertical rail unless the user saved a sidebar preference, and loading spatial styles lazily.
 * In ordinary 2D browsers, renders `children` directly with zero overhead.
 */
export function SpatialBridge({ children }: { children: ReactNode }) {
  const spatial = isWebSpatialRuntime();
  const [sdk, setSdk] = useState<LoadedWebSpatialSdk | null>(() => (spatial ? cachedSdk : null));
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!spatial) return;
    const root = document.documentElement;
    const hadClass = root.classList.contains("is-spatial");
    const prevSpatial = root.dataset.spatial;
    setSpatialDocumentState(true, false);

    // Default to the calm collapsed leading vertical rail in spatial mode without writing to 2D browser localStorage.
    let collapsedTransiently = false;
    const prevCollapsed = getLayout().sidebarCollapsed;
    try {
      if (!prevCollapsed && (typeof localStorage === "undefined" || localStorage.getItem(COLLAPSED_KEY) === null)) {
        setSidebarCollapsed(true, { persist: false });
        collapsedTransiently = true;
      }
    } catch {
      if (!prevCollapsed) {
        setSidebarCollapsed(true, { persist: false });
        collapsedTransiently = true;
      }
    }

    let live = true;
    if (!cachedSdk) {
      void preloadWebSpatialSdk().then((loaded) => {
        if (!live) return;
        if (loaded) setSdk(loaded);
        else setFailed(true);
      });
    }

    return () => {
      live = false;
      if (collapsedTransiently) {
        setSidebarCollapsed(prevCollapsed, { persist: false });
      }
      if (hadClass || prevSpatial === "true") {
        if (prevSpatial !== undefined) root.dataset.spatial = prevSpatial;
        else delete root.dataset.spatial;
        delete root.dataset.spatialReady;
        root.classList.toggle("is-spatial", hadClass);
      } else {
        setSpatialDocumentState(false);
      }
    };
  }, [spatial]);

  if (!spatial) return <>{children}</>;
  if (failed) return <SpatialBody>{children}</SpatialBody>;
  if (!sdk) return null;

  const { SpatialBoot, useSpatialReady } = sdk;
  return (
    <SpatialBoot onError={() => setFailed(true)}>
      <SpatialReadySync useSpatialReady={useSpatialReady}>
        <SpatialBody>{children}</SpatialBody>
      </SpatialReadySync>
    </SpatialBoot>
  );
}

export { SpatialBridge as SpatialShell };
