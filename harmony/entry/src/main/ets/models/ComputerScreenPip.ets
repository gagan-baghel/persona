import { image } from '@kit.ImageKit';
import { ClientModel } from './ClientModel';
import { ComputerScreen } from './ComputerScreen';
import { ResourceRow } from './Wire';

/**
 * Coordinates an active desktop session minimized into the floating PiP card
 * (`ComputerScreenPipOverlay.ets`) so the RFB stream stays alive while browsing other
 * tabs and restores seamlessly when tapped.
 */
@ObservedV2
export class ComputerScreenPipCoordinator {
  @Trace active: boolean = false;
  @Trace row: ResourceRow | undefined = undefined;
  @Trace title: string = '';
  @Trace phase: string = 'idle';
  @Trace isLinuxDesktop: boolean = false;
  @Trace frameRevision: number = 0;
  @Trace previewPixels: image.PixelMap | undefined = undefined;
  @Trace offsetX: number = 0;
  @Trace offsetY: number = 0;

  private heldModel: ClientModel | undefined = undefined;
  private heldScreen: ComputerScreen | undefined = undefined;
  private heldFromSession: ResourceRow | undefined = undefined;

  dock(
    model: ClientModel,
    row: ResourceRow,
    screen: ComputerScreen,
    preview: image.PixelMap | undefined,
    fromSession?: ResourceRow
  ): void {
    if (this.heldScreen && this.heldScreen !== screen) {
      this.heldScreen.close();
    }
    this.heldModel = model;
    this.heldScreen = screen;
    this.heldFromSession = fromSession;
    this.row = row;
    this.title = row.title || row.id;
    this.phase = screen.phase;
    this.isLinuxDesktop = screen.isLinuxDesktop;
    this.previewPixels = preview;
    this.frameRevision = screen.frameRevision;
    this.active = true;
  }

  hasDockedFor(rowKey: string): boolean {
    return this.active && !!this.heldScreen && !!this.row && this.row.key() === rowKey;
  }

  /** Reclaims the live `ComputerScreen` when returning to `ComputerScreenPage`. */
  takeScreen(rowKey: string): ComputerScreen | undefined {
    if (!this.hasDockedFor(rowKey)) return undefined;
    const screen = this.heldScreen;
    this.heldScreen = undefined;
    this.heldModel = undefined;
    this.heldFromSession = undefined;
    this.previewPixels = undefined;
    this.active = false;
    return screen;
  }

  dockedScreen(): ComputerScreen | undefined {
    return this.heldScreen;
  }

  dockedModel(): ClientModel | undefined {
    return this.heldModel;
  }

  dockedFromSession(): ResourceRow | undefined {
    return this.heldFromSession;
  }

  syncFrame(preview: image.PixelMap | undefined): void {
    if (!this.active || !this.heldScreen) return;
    this.phase = this.heldScreen.phase;
    this.frameRevision = this.heldScreen.frameRevision;
    if (preview) this.previewPixels = preview;
  }

  moveBy(dx: number, dy: number, maxX: number, maxY: number): void {
    const nextX = this.offsetX + dx;
    const nextY = this.offsetY + dy;
    this.offsetX = Math.max(-maxX, Math.min(0, nextX));
    this.offsetY = Math.max(-maxY, Math.min(0, nextY));
  }

  close(): void {
    const screen = this.heldScreen;
    this.heldScreen = undefined;
    this.heldModel = undefined;
    this.heldFromSession = undefined;
    this.row = undefined;
    this.title = '';
    this.phase = 'idle';
    this.isLinuxDesktop = false;
    this.previewPixels = undefined;
    this.active = false;
    this.offsetX = 0;
    this.offsetY = 0;
    screen?.close();
  }
}

export const computerScreenPip: ComputerScreenPipCoordinator = new ComputerScreenPipCoordinator();
