// WebSpatial 2.0 progressive JSX attributes and spatial CSS properties for React 19.
// Keeps React's standard JSX runtime on the first screen while typing `enable-xr` landmarks cleanly.
import type { SpatialTapEvent } from "@webspatial/react-sdk";

declare module "react" {
  interface HTMLAttributes<T> {
    "enable-xr"?: boolean;
    "enable-xr-monitor"?: boolean;
    onSpatialTap?: (event: SpatialTapEvent) => void;
  }

  interface CSSProperties {
    "--xr-background-material"?: "none" | "translucent" | "thin" | "regular" | "thick" | (string & {});
    "--xr-back"?: number | string;
    "--xr-depth"?: number | string;
    "--xr-z-index"?: number | string;
  }
}

declare global {
  interface CSSStyleDeclaration {
    "--xr-background-material"?: string;
    "--xr-back"?: number | string;
    "--xr-depth"?: number | string;
    "--xr-z-index"?: number | string;
  }

  interface Window {
    __WebSpatial__?: unknown;
    __XR_ENV__?: unknown;
  }
}

export {};
