/**
 * Pure TypeScript Trackpad pointer controller and Mac modifier/shortcut key tables
 * aligned with `apple/Modules/ScreenShare/VNCScreenView.swift` and `VNCKeyboard.swift`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export type ScreenInputMode = 'mouse' | 'trackpad' | 'phone';

export interface ScreenModifierKey {
  readonly id: string;
  readonly label: string;
  readonly keysym: number;
  readonly labelKey: string;
}

export interface ScreenShortcutKey {
  readonly id: string;
  readonly label: string;
  readonly keysym: number;
  readonly modifiers: readonly number[];
  readonly labelKey: string;
}

export const KEYSYM_COMMAND: number = 0xffeb;
export const KEYSYM_OPTION: number = 0xffe9;
export const KEYSYM_CONTROL: number = 0xffe3;
export const KEYSYM_SHIFT: number = 0xffe1;
export const KEYSYM_ESCAPE: number = 0xff1b;
export const KEYSYM_TAB: number = 0xff09;
export const KEYSYM_RETURN: number = 0xff0d;
export const KEYSYM_BACKSPACE: number = 0xff08;
export const KEYSYM_LEFT: number = 0xff51;
export const KEYSYM_UP: number = 0xff52;
export const KEYSYM_RIGHT: number = 0xff53;
export const KEYSYM_DOWN: number = 0xff54;

export const MAC_MODIFIER_KEYS: readonly ScreenModifierKey[] = [
  { id: 'cmd', label: '⌘', keysym: KEYSYM_COMMAND, labelKey: 'screen_mod_command' },
  { id: 'opt', label: '⌥', keysym: KEYSYM_OPTION, labelKey: 'screen_mod_option' },
  { id: 'ctrl', label: '⌃', keysym: KEYSYM_CONTROL, labelKey: 'screen_mod_control' },
  { id: 'shift', label: '⇧', keysym: KEYSYM_SHIFT, labelKey: 'screen_mod_shift' }
];

export const MAC_SHORTCUT_KEYS: readonly ScreenShortcutKey[] = [
  { id: 'escape', label: 'Esc', keysym: KEYSYM_ESCAPE, modifiers: [], labelKey: 'computer_screen_key_escape' },
  { id: 'tab', label: 'Tab', keysym: KEYSYM_TAB, modifiers: [], labelKey: 'computer_screen_key_tab' },
  { id: 'copy', label: '⌘C', keysym: 0x63, modifiers: [KEYSYM_COMMAND], labelKey: 'screen_key_copy' },
  { id: 'paste', label: '⌘V', keysym: 0x76, modifiers: [KEYSYM_COMMAND], labelKey: 'screen_key_paste' },
  { id: 'undo', label: '⌘Z', keysym: 0x7a, modifiers: [KEYSYM_COMMAND], labelKey: 'screen_key_undo' },
  { id: 'switch', label: '⌘Tab', keysym: KEYSYM_TAB, modifiers: [KEYSYM_COMMAND], labelKey: 'screen_key_switch' },
  { id: 'spotlight', label: '⌘Space', keysym: 0x20, modifiers: [KEYSYM_COMMAND], labelKey: 'screen_key_spotlight' },
  { id: 'left', label: '←', keysym: KEYSYM_LEFT, modifiers: [], labelKey: 'computer_screen_key_left' },
  { id: 'up', label: '↑', keysym: KEYSYM_UP, modifiers: [], labelKey: 'computer_screen_key_up' },
  { id: 'down', label: '↓', keysym: KEYSYM_DOWN, modifiers: [], labelKey: 'computer_screen_key_down' },
  { id: 'right', label: '→', keysym: KEYSYM_RIGHT, modifiers: [], labelKey: 'computer_screen_key_right' },
  { id: 'return', label: '↵', keysym: KEYSYM_RETURN, modifiers: [], labelKey: 'computer_screen_key_return' }
];

export const LINUX_SHORTCUT_KEYS: readonly ScreenShortcutKey[] = [
  { id: 'escape', label: 'Esc', keysym: KEYSYM_ESCAPE, modifiers: [], labelKey: 'computer_screen_key_escape' },
  { id: 'tab', label: 'Tab', keysym: KEYSYM_TAB, modifiers: [], labelKey: 'computer_screen_key_tab' },
  { id: 'copy', label: '⌃C', keysym: 0x63, modifiers: [KEYSYM_CONTROL], labelKey: 'screen_key_copy' },
  { id: 'paste', label: '⌃V', keysym: 0x76, modifiers: [KEYSYM_CONTROL], labelKey: 'screen_key_paste' },
  { id: 'undo', label: '⌃Z', keysym: 0x7a, modifiers: [KEYSYM_CONTROL], labelKey: 'screen_key_undo' },
  { id: 'switch', label: '⌥Tab', keysym: KEYSYM_TAB, modifiers: [KEYSYM_OPTION], labelKey: 'screen_key_switch' },
  { id: 'left', label: '←', keysym: KEYSYM_LEFT, modifiers: [], labelKey: 'computer_screen_key_left' },
  { id: 'up', label: '↑', keysym: KEYSYM_UP, modifiers: [], labelKey: 'computer_screen_key_up' },
  { id: 'down', label: '↓', keysym: KEYSYM_DOWN, modifiers: [], labelKey: 'computer_screen_key_down' },
  { id: 'right', label: '→', keysym: KEYSYM_RIGHT, modifiers: [], labelKey: 'computer_screen_key_right' },
  { id: 'return', label: '↵', keysym: KEYSYM_RETURN, modifiers: [], labelKey: 'computer_screen_key_return' }
];

export function combineModifiers(base: readonly number[], held: readonly number[]): number[] {
  const out: number[] = [];
  for (const mod of base) {
    if (!out.includes(mod)) out.push(mod);
  }
  for (const mod of held) {
    if (!out.includes(mod)) out.push(mod);
  }
  return out;
}

export interface TrackpadPointerEvent {
  readonly x: number;
  readonly y: number;
  readonly buttons: number;
}

const TAP_MOVE_THRESHOLD_VP: number = 6;
const TAP_MAX_DURATION_MS: number = 300;
const TAP_DRAG_WINDOW_MS: number = 320;
const TRACKPAD_GAIN: number = 1.35;

/**
 * Relative-motion Trackpad gesture state machine:
 * - One-finger move moves virtual pointer `(pointerX, pointerY)` in normalized `[0, 1]` coords.
 * - One-finger tap sends left click (button 1 down -> up) at virtual pointer.
 * - Two-finger quick tap sends right click (button 4 down -> up) at virtual pointer.
 * - Tap then touch down within 320ms and drag sends button 1 held drag until release.
 * - `centerPointer()` resets pointer to `(0.5, 0.5)` and emits move packet.
 */
export class ScreenTrackpad {
  pointerX: number = 0.5;
  pointerY: number = 0.5;
  dragging: boolean = false;

  private activeTouch: boolean = false;
  private startX: number = 0;
  private startY: number = 0;
  private lastX: number = 0;
  private lastY: number = 0;
  private downAt: number = 0;
  private moved: boolean = false;
  private lastTapAt: number = 0;
  private twoFingerDownAt: number = 0;
  private twoFingerStartX: number = 0;
  private twoFingerStartY: number = 0;
  private twoFingerMoved: boolean = false;
  private twoFingerActive: boolean = false;

  reset(): void {
    this.pointerX = 0.5;
    this.pointerY = 0.5;
    this.cancel();
  }

  cancel(): void {
    this.dragging = false;
    this.activeTouch = false;
    this.moved = false;
    this.twoFingerActive = false;
    this.twoFingerMoved = false;
  }

  centerPointer(): TrackpadPointerEvent {
    this.pointerX = 0.5;
    this.pointerY = 0.5;
    this.dragging = false;
    return { x: this.pointerX, y: this.pointerY, buttons: 0 };
  }

  private clamp(v: number): number {
    return Math.min(0.9999, Math.max(0, v));
  }

  touch(
    kind: string,
    x: number,
    y: number,
    fingerCount: number,
    viewWidth: number,
    viewHeight: number,
    now: number = Date.now()
  ): TrackpadPointerEvent[] {
    if (kind === 'cancel') {
      const wasDragging = this.dragging;
      this.cancel();
      return wasDragging ? [{ x: this.pointerX, y: this.pointerY, buttons: 0 }] : [];
    }
    if (fingerCount >= 2) {
      const out: TrackpadPointerEvent[] = [];
      if (this.dragging) {
        this.dragging = false;
        out.push({ x: this.pointerX, y: this.pointerY, buttons: 0 });
      }
      this.activeTouch = false;
      if (!this.twoFingerActive) {
        this.twoFingerActive = true;
        this.twoFingerDownAt = now;
        this.twoFingerStartX = x;
        this.twoFingerStartY = y;
        this.twoFingerMoved = false;
      } else if (Math.hypot(x - this.twoFingerStartX, y - this.twoFingerStartY) >= TAP_MOVE_THRESHOLD_VP) {
        this.twoFingerMoved = true;
      }
      return out;
    }

    if (this.twoFingerActive) {
      const shouldRightClick = !this.twoFingerMoved && (now - this.twoFingerDownAt) <= TAP_MAX_DURATION_MS;
      this.twoFingerActive = false;
      this.twoFingerMoved = false;
      if (kind === 'up' && shouldRightClick) {
        return [
          { x: this.pointerX, y: this.pointerY, buttons: 4 },
          { x: this.pointerX, y: this.pointerY, buttons: 0 }
        ];
      }
      return [];
    }

    if (kind === 'down') {
      this.activeTouch = true;
      this.startX = x;
      this.startY = y;
      this.lastX = x;
      this.lastY = y;
      this.downAt = now;
      this.moved = false;
      if (this.lastTapAt > 0 && (now - this.lastTapAt) <= TAP_DRAG_WINDOW_MS) {
        this.dragging = true;
        this.lastTapAt = 0;
        return [{ x: this.pointerX, y: this.pointerY, buttons: 1 }];
      }
      return [];
    }

    if (kind === 'move' && this.activeTouch) {
      const dx = x - this.lastX;
      const dy = y - this.lastY;
      this.lastX = x;
      this.lastY = y;
      if (!this.moved && Math.hypot(x - this.startX, y - this.startY) >= TAP_MOVE_THRESHOLD_VP) {
        this.moved = true;
      }
      if (viewWidth > 0 && viewHeight > 0 && (dx !== 0 || dy !== 0)) {
        this.pointerX = this.clamp(this.pointerX + (dx / viewWidth) * TRACKPAD_GAIN);
        this.pointerY = this.clamp(this.pointerY + (dy / viewHeight) * TRACKPAD_GAIN);
        return [{ x: this.pointerX, y: this.pointerY, buttons: this.dragging ? 1 : 0 }];
      }
      return [];
    }

    if (kind === 'up' && this.activeTouch) {
      this.activeTouch = false;
      if (this.dragging) {
        this.dragging = false;
        return [{ x: this.pointerX, y: this.pointerY, buttons: 0 }];
      }
      if (!this.moved && (now - this.downAt) <= TAP_MAX_DURATION_MS) {
        this.lastTapAt = now;
        return [
          { x: this.pointerX, y: this.pointerY, buttons: 1 },
          { x: this.pointerX, y: this.pointerY, buttons: 0 }
        ];
      }
      return [];
    }
    return [];
  }
}
