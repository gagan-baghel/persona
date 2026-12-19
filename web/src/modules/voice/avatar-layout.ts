// Where a call's talking-head avatar goes on the page and how big it is (docs/assistant/voice.md 5.13,
// docs/design/DESIGN_SYSTEM.md "Live talking-head avatar in web voice calls"). The three display modes the iPhone names
// the same way (Full screen, Side by side, Voice only), the one chosen on this device, and the maths that fits a picture
// of any shape (the service's portrait, an older service's square, a size nobody said yet) into each place. Pure: no
// DOM, no React, so the layout is tested as numbers.
import type { AvatarVideoSize } from "./avatar-wire";

export type { AvatarVideoSize };

/** Full screen: the picture fills the call area. Side by side: beside the conversation (a column on a wide window, a
 *  banner over it on a narrow one). Voice only: no picture, no video (`avatar_view{on:false}`). */
export type AvatarDisplayMode = "full" | "side" | "voice";

export const AVATAR_DISPLAY_MODES: readonly AvatarDisplayMode[] = ["full", "side", "voice"];

/** The display mode chosen on this device (absent: the window's default). */
export const AVATAR_MODE_KEY = "persona.voice.avatar.mode";
/** The Show avatar switch it replaced: "false" there reads as Voice only until a mode is chosen. */
export const AVATAR_ENABLED_KEY = "persona.voice.avatar";

/** The picture's shape (width / height) the page lays out by: the decoded frame's real size once one is drawn, else
 *  the size the extension said to expect, else a square (an older service, or none said yet). */
export function avatarAspect(decoded: AvatarVideoSize | null | undefined, announced: AvatarVideoSize | null | undefined): number {
  for (const s of [decoded, announced]) {
    if (s && s.width > 0 && s.height > 0 && Number.isFinite(s.width / s.height)) return s.width / s.height;
  }
  return 1;
}

/** The mode chosen on this device, or null when none was (the window's default then). */
export function readAvatarMode(storage: Pick<Storage, "getItem"> | null = localStorageOrNull()): AvatarDisplayMode | null {
  try {
    const v = storage?.getItem(AVATAR_MODE_KEY);
    if (v === "full" || v === "side" || v === "voice") return v;
    return storage?.getItem(AVATAR_ENABLED_KEY) === "false" ? "voice" : null;
  } catch {
    return null;
  }
}

/** Keeps `mode` on this device for the next call. */
export function writeAvatarMode(mode: AvatarDisplayMode, storage: Pick<Storage, "setItem"> | null = localStorageOrNull()): void {
  try {
    storage?.setItem(AVATAR_MODE_KEY, mode);
  } catch {
    // storage unavailable: the choice lasts this call
  }
}

function localStorageOrNull(): Storage | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

/** A phone-width page shows the avatar full screen; a wide window beside the conversation. */
export function defaultAvatarMode(narrow: boolean): AvatarDisplayMode {
  return narrow ? "full" : "side";
}

/** The mode the call shows: the one chosen on this device, else the window's default. */
export function shownAvatarMode(chosen: AvatarDisplayMode | null, narrow: boolean): AvatarDisplayMode {
  return chosen ?? defaultAvatarMode(narrow);
}

/** Where the stage draws: `cover` over the whole call area (the controls float over it), `side` a column beside the
 *  conversation, `banner` a strip over the conversation (a narrow page's Side by side, and its Full screen while a card
 *  needs an answer or the keyboard is up), `row` the one-line row of Voice only. */
export type AvatarPlace = "cover" | "side" | "banner" | "row";

export function avatarPlace(mode: AvatarDisplayMode, narrow: boolean, needsRoom: boolean): AvatarPlace {
  if (mode === "voice") return "row";
  if (narrow) return mode === "full" && !needsRoom ? "cover" : "banner";
  return mode === "full" ? "cover" : "side";
}

/** The picture's box inside an area, in the area's pixels: the area clips what goes past its edges, and its own
 *  backdrop (the picture's edge colour) fills what the box leaves. */
export interface PictureBox {
  width: number;
  height: number;
  left: number;
  top: number;
}

/** Filling an area may cut at most this share off the picture's width or height; past it the whole picture shows. */
export const AVATAR_FILL_CROP_MAX = 0.18;
/** A narrow page's banner shows a portrait from its top down to this share of its height: the face and shoulders. */
export const AVATAR_BANNER_SHOWN = 0.58;

function box(width: number, height: number, areaW: number, areaH: number, top?: number): PictureBox {
  return { width, height, left: (areaW - width) / 2, top: top ?? (areaH - height) / 2 };
}

/** Fits a picture of `aspect` into an area, centred: it fills the area when that cuts little off it (a portrait in a
 *  phone's call area), else it shows whole and the area's backdrop fills the sides (a portrait in a wide window, a
 *  square in a tall column). */
export function fillPicture(areaW: number, areaH: number, aspect: number): PictureBox {
  if (!(areaW > 0 && areaH > 0)) return box(0, 0, 0, 0);
  const a = aspect > 0 && Number.isFinite(aspect) ? aspect : 1;
  const coverH = Math.max(areaH, areaW / a);
  const coverW = coverH * a;
  const cut = Math.max(1 - areaW / coverW, 1 - areaH / coverH);
  if (cut <= AVATAR_FILL_CROP_MAX + 1e-9) return box(coverW, coverH, areaW, areaH);
  const fitH = Math.min(areaH, areaW / a);
  return box(fitH * a, fitH, areaW, areaH);
}

/** A banner's picture: a portrait cut from its top down to its face and shoulders (AVATAR_BANNER_SHOWN of its height),
 *  centred across with the backdrop on its sides; a square or wider picture (framed on the face already), or a portrait
 *  the banner can show whole, shows whole and centred. */
export function bannerPicture(areaW: number, areaH: number, aspect: number): PictureBox {
  if (!(areaW > 0 && areaH > 0)) return box(0, 0, 0, 0);
  const a = aspect > 0 && Number.isFinite(aspect) ? aspect : 1;
  if (a >= 1) return fillPicture(areaW, areaH, a);
  let h = areaH / AVATAR_BANNER_SHOWN;
  let w = h * a;
  if (w > areaW) {
    w = areaW;
    h = w / a;
  }
  if (h <= areaH) return box(w, h, areaW, areaH);
  return box(w, h, areaW, areaH, 0);
}

/** The column's share of a wide call area beside the conversation. */
export const AVATAR_SIDE_MIN = 0.3;
export const AVATAR_SIDE_MAX = 0.4;

/** The side column's width in a call area: as wide as the picture is at the column's full height, kept between 30% and
 *  40% of the area (a portrait fills it; a square shows whole in a column 40% wide). */
export function sideColumnWidth(areaW: number, areaH: number, aspect: number): number {
  if (!(areaW > 0 && areaH > 0)) return 0;
  const a = aspect > 0 && Number.isFinite(aspect) ? aspect : 1;
  return Math.round(Math.min(areaW * AVATAR_SIDE_MAX, Math.max(areaW * AVATAR_SIDE_MIN, areaH * a)));
}

/** The small window's picture: this wide, as tall as its shape asks between a square and 9:16 (427 px). */
export const PIP_PICTURE_WIDTH = 240;
export const PIP_PICTURE_MIN_HEIGHT = 240;
export const PIP_PICTURE_MAX_HEIGHT = 427;
/** The row of the window's buttons under the picture. */
export const PIP_CONTROLS_HEIGHT = 56;

/** The Picture-in-Picture window's size for a picture of `aspect`: a portrait window, its picture over a row of buttons. */
export function pipAvatarWindow(aspect: number): { width: number; height: number } {
  const a = aspect > 0 && Number.isFinite(aspect) ? aspect : 1;
  const h = Math.round(Math.min(PIP_PICTURE_MAX_HEIGHT, Math.max(PIP_PICTURE_MIN_HEIGHT, PIP_PICTURE_WIDTH / a)));
  return { width: PIP_PICTURE_WIDTH, height: h + PIP_CONTROLS_HEIGHT };
}
