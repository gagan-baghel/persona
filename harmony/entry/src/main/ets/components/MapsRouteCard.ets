import type { common } from '@kit.AbilityKit';
import { petalMaps } from '@kit.MapKit';
import type { MapsCardPlace, MapsRouteCardModel, MapsTravelMode } from '../core/MapsRoutePresenter';
import {
  formatRouteDistance,
  formatRouteDuration,
  projectRoutePolylineToViewport
} from '../core/MapsRoutePresenter';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

const MAX_INLINE_ROWS: number = 3;
const MAP_PREVIEW_HEIGHT: number = 112;

@ComponentV2
export struct MapsRouteCard {
  @Require @Param card: MapsRouteCardModel;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private canvasWidth: number = 280;
  private canvasSettings: RenderingContextSettings = new RenderingContextSettings(true);
  private canvasCtx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.canvasSettings);

  private hostContext(): common.Context | undefined {
    try { return this.getUIContext().getHostContext(); }
    catch (_) { return undefined; }
  }

  private modeLabel(mode: MapsTravelMode | undefined): string {
    if (mode === 'walking') return tr('maps_mode_walking');
    if (mode === 'transit') return tr('maps_mode_transit');
    if (mode === 'driving') return tr('maps_mode_driving');
    return '';
  }

  private placeTitle(place: MapsCardPlace, index: number): string {
    if (this.card.kind === 'here') return tr('maps_your_location');
    if (place.name) return place.name;
    if (place.address) return place.address;
    return this.card.kind === 'places'
      ? tr('maps_place_numbered').replace('{n}', String(index + 1))
      : tr('maps_destination');
  }

  private placeSubtitle(place: MapsCardPlace): string {
    if (this.card.kind === 'here') return place.address;
    if (this.card.kind === 'route') {
      const parts: string[] = [];
      const modeText = this.modeLabel(this.card.mode);
      if (modeText) parts.push(modeText);
      if (this.card.expectedSeconds !== undefined) {
        const dur = formatRouteDuration(this.card.expectedSeconds);
        if (dur) parts.push(dur);
      }
      const distVal = this.card.distanceMeters ?? place.distanceMeters;
      if (distVal !== undefined) {
        const dist = formatRouteDistance(distVal);
        if (dist) parts.push(dist);
      }
      if (this.card.routeName) parts.push(this.card.routeName);
      return parts.join(' · ');
    }
    if (this.card.kind === 'handoff') {
      const modeText = this.modeLabel(this.card.mode);
      const opened = tr('maps_opened_in_maps');
      return modeText ? (modeText + ' · ' + opened) : opened;
    }
    const parts: string[] = [];
    if (place.distanceMeters !== undefined) {
      const dist = formatRouteDistance(place.distanceMeters);
      if (dist) parts.push(dist);
    }
    if (place.name && place.address) parts.push(place.address);
    return parts.join(' · ');
  }

  private openInPetalMaps(place: MapsCardPlace): void {
    const context = this.hostContext();
    if (!context) return;
    Haptics.tap();
    try {
      if (!canIUse('SystemCapability.Map.Core')) return;
      const vehicle = this.card.mode === 'walking'
        ? petalMaps.VehicleType.WALKING
        : this.card.mode === 'transit'
          ? petalMaps.VehicleType.TRANSIT
          : petalMaps.VehicleType.DRIVING;
      if (this.card.mode === 'transit') {
        petalMaps.openMapRoutePlan(context, {
          destinationPosition: { latitude: place.latitude, longitude: place.longitude },
          destinationName: place.name || place.address || undefined,
          vehicleType: vehicle
        }).catch(() => {});
      } else {
        petalMaps.openMapNavi(context, {
          destinationPosition: { latitude: place.latitude, longitude: place.longitude },
          destinationName: place.name || place.address || undefined,
          vehicleType: vehicle
        }).catch(() => {});
      }
    } catch (_) { }
  }

  private drawPreview(): void {
    const w = this.canvasWidth;
    const h = MAP_PREVIEW_HEIGHT;
    if (w <= 0 || h <= 0) return;
    const ctx = this.canvasCtx;
    ctx.clearRect(0, 0, w, h);

    // Subtle schematic grid
    ctx.strokeStyle = this.env.dark ? 'rgba(255,255,255,0.06)' : 'rgba(0,0,0,0.06)';
    ctx.lineWidth = 1;
    const step = 28;
    for (let x = step; x < w; x += step) {
      ctx.beginPath();
      ctx.moveTo(x, 0);
      ctx.lineTo(x, h);
      ctx.stroke();
    }
    for (let y = step; y < h; y += step) {
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(w, y);
      ctx.stroke();
    }

    const projected = projectRoutePolylineToViewport(this.card.line, this.card.places, w, h, 20);
    const accent = Colors.interfaceAccent;

    // Draw simplified route polyline
    if (projected.line.length >= 2) {
      ctx.strokeStyle = accent;
      ctx.lineWidth = 3.5;
      ctx.lineCap = 'round';
      ctx.lineJoin = 'round';
      ctx.beginPath();
      ctx.moveTo(projected.line[0].x, projected.line[0].y);
      for (let i = 1; i < projected.line.length; i++) {
        ctx.lineTo(projected.line[i].x, projected.line[i].y);
      }
      ctx.stroke();

      // Origin dot
      const startPt = projected.line[0];
      ctx.fillStyle = this.env.dark ? 'rgba(28,28,30,1)' : 'rgba(255,255,255,1)';
      ctx.beginPath();
      ctx.arc(startPt.x, startPt.y, 6, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = accent;
      ctx.beginPath();
      ctx.arc(startPt.x, startPt.y, 3.5, 0, Math.PI * 2);
      ctx.fill();
    }

    // Draw destination / place pins
    for (let i = 0; i < projected.pins.length; i++) {
      const pin = projected.pins[i];
      ctx.fillStyle = this.env.dark ? 'rgba(28,28,30,1)' : 'rgba(255,255,255,1)';
      ctx.beginPath();
      ctx.arc(pin.x, pin.y, 8, 0, Math.PI * 2);
      ctx.fill();
      ctx.fillStyle = accent;
      ctx.beginPath();
      ctx.arc(pin.x, pin.y, 6, 0, Math.PI * 2);
      ctx.fill();
    }
  }

  @Monitor('card', 'env.dark', 'canvasWidth')
  redrawPreview(): void {
    this.drawPreview();
  }

  @Builder placeRow(place: MapsCardPlace, index: number) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceM }) {
        Stack() {
          if (this.card.kind === 'places') {
            Text(String(index + 1))
              .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('badge'))
              .maxFontScale(Tokens.typeMaxScale('badge'))
              .fontWeight(FontWeight.Bold)
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.onAction)
          } else {
            SymbolGlyph($r('sys.symbol.pin'))
              .fontSize('14vp')
              .fontColor([Colors.onAction])
          }
        }
        .width(24)
        .height(24)
        .borderRadius(12)
        .backgroundColor(Colors.action)
        .accessibilityLevel('no')

        Column({ space: 2 }) {
          Text(this.placeTitle(place, index))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          if (this.placeSubtitle(place)) {
            Text(this.placeSubtitle(place))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (this.card.kind === 'places' || this.card.kind === 'handoff') {
          Button(tr(this.card.kind === 'handoff' ? 'maps_open_in_maps' : 'maps_directions'), {
            type: ButtonType.Capsule,
            buttonStyle: ButtonStyleMode.TEXTUAL
          })
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: 12, right: 12 })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
            .backgroundColor(Colors.selection)
            .onClick(() => this.openInPetalMaps(place))
            .id('maps.card.open.' + this.card.callId + '.' + String(index))
        }
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (this.card.kind === 'route' && index === 0) {
        Button(tr('maps_start_in_maps'), { type: ButtonType.Capsule })
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .onClick(() => this.openInPetalMaps(place))
          .id('maps.card.start.' + this.card.callId)
      }
    }
    .width('100%')
  }

  build() {
    Column({ space: 0 }) {
      Stack({ alignContent: Alignment.TopEnd }) {
        Canvas(this.canvasCtx)
          .width('100%')
          .height(MAP_PREVIEW_HEIGHT)
          .backgroundColor(Colors.control)
          .onReady(() => this.drawPreview())
          .onAreaChange((_old: Area, area: Area) => {
            const w = Number(area.width);
            if (Number.isFinite(w) && w > 0 && Math.abs(w - this.canvasWidth) > 1) {
              this.canvasWidth = w;
            }
          })
          .accessibilityLevel('no')

        if (this.card.kind === 'route' && this.card.expectedSeconds !== undefined) {
          Text(formatRouteDuration(this.card.expectedSeconds))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
            .padding({ left: 10, right: 10, top: 4, bottom: 4 })
            .margin({ top: 8, right: 8 })
            .backgroundColor(Colors.toastSurface)
            .borderRadius(Tokens.radiusCapsule)
        }
      }
      .width('100%')
      .height(MAP_PREVIEW_HEIGHT)
      .clip(true)

      Column({ space: Tokens.spaceS }) {
        ForEach(
          this.card.places.slice(0, MAX_INLINE_ROWS),
          (place: MapsCardPlace, index: number) => {
            this.placeRow(place, index)
          },
          (place: MapsCardPlace, index: number) => [
            this.card.callId,
            String(index),
            place.name,
            place.address,
            String(place.latitude),
            String(place.longitude)
          ].join('|')
        )
        if (this.card.places.length > MAX_INLINE_ROWS) {
          Text(tr('maps_more_places').replace('{count}', String(this.card.places.length - MAX_INLINE_ROWS)))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .padding(Tokens.spaceM)
    }
    .width('100%')
    .margin({ top: Tokens.spaceS, bottom: Tokens.spaceXs })
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.75), color: Colors.divider, radius: PhoneStyle.cardRadius })
    .clip(true)
    .id('chat.maps.card.' + this.card.callId)
  }
}
