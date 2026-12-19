import { LengthMetricsUnit } from '@kit.ArkUI';
import { common } from '@kit.AbilityKit';
import { util } from '@kit.ArkTS';
import { uniformTypeDescriptor } from '@kit.ArkData';
import { fileIo, fileUri } from '@kit.CoreFileKit';
import { image } from '@kit.ImageKit';
import { systemShare } from '@kit.ShareKit';
import {
  ANNOTATION_ACTIVE_PILL_BG,
  ANNOTATION_CROP_CORNER,
  ANNOTATION_CROP_CORNER_WIDTH,
  ANNOTATION_CROP_LINE,
  ANNOTATION_CROP_MINIMUM,
  ANNOTATION_DEFAULT_WIDTH_INDEX,
  ANNOTATION_DIM_FILL,
  ANNOTATION_EXPORT_BG,
  ANNOTATION_HALO_DARK,
  ANNOTATION_HALO_LIGHT,
  ANNOTATION_IDLE_PILL_BG,
  ANNOTATION_INKS,
  ANNOTATION_STROKE_WIDTHS,
  ANNOTATION_SWATCH_IDLE_BORDER,
  ANNOTATION_TEXT_SIZES,
  ANNOTATION_THIRDS_STROKE,
  ANNOTATION_WHITE,
  AnnotationHistory,
  CROP_ASPECT_RATIOS,
  annotationInkHex,
  cloneAnnotationState,
  computeArrowHead,
  computeEditorLayout,
  createInitialAnnotationState,
  cropAspectRatioValue,
  cropPixelRect,
  dragCropRect,
  hitTestCropHandle,
  imagePixelToScreen,
  isDarkAnnotationInk,
  isFrameUnchanged,
  resetFrameState,
  reshapeCropState,
  screenToImagePixel,
  turnLeftState,
  turnPoint,
  turnedSize
} from '../core/ImageAnnotation';
import type {
  AnnotationMark,
  AnnotationPoint,
  AnnotationRect,
  AnnotationSize,
  AnnotationTool,
  CropAspectRatio,
  CropHandle,
  EditorLayout,
  ImageAnnotationState,
  NormalizedRect
} from '../core/ImageAnnotation';
import {
  BarrelToolSwitchState,
  DEFAULT_SHAPE_HOLD_MS,
  PalmRejectionFilter,
  PenStrokeSession,
  classifyInputSource,
  findArrowTipPoint,
  hitTestMarksForEraser,
  normalizeEventTimestampMs,
  normalizePenPressure,
  recognizeInstantShape,
  shouldTriggerShapeHold
} from '../core/PenkitStroke';
import type {
  PenSample,
  RecognizedShape,
  RecognizedShapeKind,
  ShapeBounds2D,
  StrokePoint
} from '../core/PenkitStroke';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { NativePenkitSession } from '../platform/NativePenkit';
import type { NativeRecognizedShapeEvent } from '../platform/NativePenkit';

const MAX_DECODE_EDGE: number = 2048;
const MAX_IMAGE_PIXELS: number = 40000000;

interface ActiveCropDrag {
  handle: CropHandle;
  startCrop: NormalizedRect;
  startX: number;
  startY: number;
}

@ComponentV2
export struct ImageAnnotationEditor {
  @Require @Param sourceBytes: ArrayBuffer;
  @Param sourceName: string = 'image.png';
  @Param sourceMime: string = 'image/png';
  @Param initialState: ImageAnnotationState | undefined = undefined;
  @Event onCancel: () => void = () => {};
  @Event onDone: (pngBytes: ArrayBuffer, mime: string, name: string) => void =
    (_pngBytes: ArrayBuffer, _mime: string, _name: string) => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private tool: AnnotationTool = 'box';
  @Local private inkIndex: number = 0;
  @Local private widthIndex: number = ANNOTATION_DEFAULT_WIDTH_INDEX;
  @Local private state: ImageAnnotationState = createInitialAnnotationState();
  @Local private canUndo: boolean = false;
  @Local private canRedo: boolean = false;
  @Local private loading: boolean = true;
  @Local private pixelsReady: boolean = false;
  @Local private exporting: boolean = false;
  @Local private loadFailed: boolean = false;
  @Local private textInputOpen: boolean = false;
  @Local private pendingText: string = '';
  @Local private smartShapesEnabled: boolean = true;
  @Local private palmRejectionEnabled: boolean = false;
  @Local private stylusDetected: boolean = false;
  @Local private penkitStatusText: string = '';

  private history: AnnotationHistory = new AnnotationHistory();
  private penkit: NativePenkitSession | undefined = undefined;
  private palmFilter: PalmRejectionFilter = new PalmRejectionFilter(false);
  private strokeSession: PenStrokeSession = new PenStrokeSession();
  private barrelSwitch: BarrelToolSwitchState = new BarrelToolSwitchState('pen');
  private predictedTail: AnnotationPoint | undefined = undefined;
  private eraserCursor: AnnotationPoint | undefined = undefined;
  private eraseBeforeState: ImageAnnotationState | undefined = undefined;
  private erasedAnyInStroke: boolean = false;
  private shapeHoldTimer: number = -1;
  private holdAnchorWallMs: number = 0;
  private statusClearTimer: number = -1;
  private activeStrokeSnapped: boolean = false;
  private canvasSettings: RenderingContextSettings = new RenderingContextSettings(true);
  private canvasContext: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.canvasSettings);
  private canvasReady: boolean = false;
  private canvasWidth: number = 0;
  private canvasHeight: number = 0;

  private pixels: image.PixelMap | undefined = undefined;
  private pixelWidth: number = 0;
  private pixelHeight: number = 0;
  private mounted: boolean = false;
  private decodeTicket: number = 0;

  private draftMark: AnnotationMark | undefined = undefined;
  private cropDrag: ActiveCropDrag | undefined = undefined;
  private panStartX: number = 0;
  private panStartY: number = 0;
  private pendingTextAnchor: AnnotationPoint | undefined = undefined;

  aboutToAppear(): void {
    this.mounted = true;
    if (this.initialState) {
      this.state = cloneAnnotationState(this.initialState);
    } else {
      this.state = createInitialAnnotationState();
    }
    this.history.clear();
    this.syncHistoryFlags();
    this.palmFilter.stylusOnlyMode = this.palmRejectionEnabled;
    this.barrelSwitch.syncExternalTool(this.tool);
    this.penkit = new NativePenkitSession();
    this.penkit.subscribeBarrelEvents(
      (ts: number): void => this.handleBarrelDoubleTap(ts),
      (ts: number): void => this.handleBarrelSqueeze(ts)
    );
    void this.decodeSource();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.commitPendingEraseHistory();
    this.clearShapeHoldTimer();
    this.clearStatusTimer();
    this.penkit?.release();
    this.penkit = undefined;
    this.strokeSession.reset();
    this.predictedTail = undefined;
    this.eraserCursor = undefined;
    this.eraseBeforeState = undefined;
    this.decodeTicket++;
    this.pixelsReady = false;
    this.pixels?.release();
    this.pixels = undefined;
    this.pixelWidth = 0;
    this.pixelHeight = 0;
  }

  @Monitor('sourceBytes') sourceChanged(): void {
    if (!this.mounted) return;
    this.state = this.initialState ? cloneAnnotationState(this.initialState) : createInitialAnnotationState();
    this.history.clear();
    this.syncHistoryFlags();
    this.draftMark = undefined;
    this.cropDrag = undefined;
    this.textInputOpen = false;
    this.pendingText = '';
    this.pendingTextAnchor = undefined;
    void this.decodeSource();
  }

  private async decodeSource(): Promise<void> {
    const ticket = ++this.decodeTicket;
    this.loading = true;
    this.loadFailed = false;
    this.pixelsReady = false;
    const oldPixels = this.pixels;
    this.pixels = undefined;
    this.pixelWidth = 0;
    this.pixelHeight = 0;
    oldPixels?.release();

    if (!this.sourceBytes || this.sourceBytes.byteLength <= 0) {
      if (ticket === this.decodeTicket && this.mounted) {
        this.loading = false;
        this.loadFailed = true;
      }
      return;
    }

    let source: image.ImageSource | undefined;
    try {
      source = image.createImageSource(this.sourceBytes);
      const info = await source.getImageInfo();
      if (!this.mounted || ticket !== this.decodeTicket) return;
      const w = info.size.width;
      const h = info.size.height;
      if (!Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0 || w * h > MAX_IMAGE_PIXELS) {
        throw new Error('image_invalid');
      }
      const factor = Math.min(1, MAX_DECODE_EDGE / Math.max(w, h));
      const targetW = Math.max(1, Math.round(w * factor));
      const targetH = Math.max(1, Math.round(h * factor));
      const decoded = await source.createPixelMap({
        desiredSize: { width: targetW, height: targetH }
      });
      if (!this.mounted || ticket !== this.decodeTicket) {
        await decoded.release();
        return;
      }
      this.pixels = decoded;
      this.pixelWidth = targetW;
      this.pixelHeight = targetH;
      this.pixelsReady = true;
      this.loading = false;
      this.redraw();
    } catch (_) {
      if (this.mounted && ticket === this.decodeTicket) {
        this.loading = false;
        this.loadFailed = true;
      }
    } finally {
      await source?.release();
    }
  }

  private imageSize(): AnnotationSize {
    return { width: this.pixelWidth, height: this.pixelHeight };
  }

  private currentLayout(): EditorLayout {
    return computeEditorLayout(
      { width: this.canvasWidth, height: this.canvasHeight },
      this.imageSize(),
      this.state,
      this.tool
    );
  }

  private syncHistoryFlags(): void {
    this.canUndo = this.history.canUndo;
    this.canRedo = this.history.canRedo;
  }

  private commitNextState(next: ImageAnnotationState): void {
    this.history.record(this.state);
    this.state = cloneAnnotationState(next);
    this.syncHistoryFlags();
    this.redraw();
  }

  private commitPendingEraseHistory(): void {
    if (this.erasedAnyInStroke && this.eraseBeforeState) {
      this.history.record(this.eraseBeforeState);
      this.syncHistoryFlags();
    }
    this.eraseBeforeState = undefined;
    this.erasedAnyInStroke = false;
    this.eraserCursor = undefined;
  }

  private undoAction(): void {
    if (this.exporting) return;
    this.commitPendingEraseHistory();
    if (!this.history.canUndo) return;
    const prev = this.history.undo(this.state);
    if (!prev) return;
    this.state = prev;
    this.syncHistoryFlags();
    Haptics.selection();
    this.redraw();
  }

  private redoAction(): void {
    if (!this.history.canRedo || this.exporting) return;
    const next = this.history.redo(this.state);
    if (!next) return;
    this.state = next;
    this.syncHistoryFlags();
    Haptics.selection();
    this.redraw();
  }

  private selectTool(nextTool: AnnotationTool): void {
    if (this.tool === nextTool) return;
    this.commitPendingEraseHistory();
    this.tool = nextTool;
    this.barrelSwitch.syncExternalTool(nextTool);
    this.clearShapeHoldTimer();
    this.strokeSession.reset();
    this.draftMark = undefined;
    this.predictedTail = undefined;
    this.activeStrokeSnapped = false;
    this.cropDrag = undefined;
    if (nextTool !== 'text') {
      this.textInputOpen = false;
      this.pendingText = '';
      this.pendingTextAnchor = undefined;
    }
    Haptics.selection();
    this.redraw();
  }

  private clearShapeHoldTimer(): void {
    if (this.shapeHoldTimer !== -1) {
      clearTimeout(this.shapeHoldTimer);
      this.shapeHoldTimer = -1;
    }
  }

  private clearStatusTimer(): void {
    if (this.statusClearTimer !== -1) {
      clearTimeout(this.statusClearTimer);
      this.statusClearTimer = -1;
    }
  }

  private showPenkitStatus(text: string): void {
    if (!this.mounted || !text) return;
    this.clearStatusTimer();
    this.penkitStatusText = text;
    this.statusClearTimer = setTimeout(() => {
      this.statusClearTimer = -1;
      if (this.mounted) this.penkitStatusText = '';
    }, 1500);
  }

  private toggleSmartShapes(): void {
    this.smartShapesEnabled = !this.smartShapesEnabled;
    Haptics.tick();
  }

  private togglePalmRejection(): void {
    this.palmRejectionEnabled = !this.palmRejectionEnabled;
    this.palmFilter.stylusOnlyMode = this.palmRejectionEnabled;
    Haptics.tick();
  }

  private handleBarrelDoubleTap(timestampMs: number): void {
    if (!this.mounted || this.exporting || !this.pixelsReady) return;
    this.stylusDetected = true;
    const switched = this.barrelSwitch.handleDoubleTap(timestampMs);
    if (!switched.switched) return;
    this.commitPendingEraseHistory();
    const nextTool: AnnotationTool = switched.nextMode === 'eraser'
      ? 'eraser'
      : (switched.nextTool === 'box' || switched.nextTool === 'arrow' ? switched.nextTool : 'pen');
    this.tool = nextTool;
    this.clearShapeHoldTimer();
    this.strokeSession.reset();
    this.draftMark = undefined;
    this.predictedTail = undefined;
    Haptics.tick();
    this.showPenkitStatus(tr(nextTool === 'eraser' ? 'penkit_switched_eraser' : 'penkit_switched_pen'));
    this.redraw();
  }

  private handleBarrelSqueeze(timestampMs: number): void {
    if (!this.mounted || this.exporting || !this.pixelsReady) return;
    this.stylusDetected = true;
    this.handleBarrelDoubleTap(timestampMs);
  }

  private shapeSnappedLabel(kind: RecognizedShapeKind): string {
    switch (kind) {
      case 'line':
        return tr('penkit_shape_snapped_line');
      case 'rectangle':
        return tr('penkit_shape_snapped_rect');
      case 'ellipse':
        return tr('penkit_shape_snapped_ellipse');
      case 'arrow':
        return tr('penkit_shape_snapped_arrow');
    }
  }

  private applyRecognizedShapeToDraft(shape: RecognizedShape, layout: EditorLayout): void {
    const mark = this.draftMark;
    if (!mark || mark.kind !== 'pen' || this.activeStrokeSnapped) return;
    const imgSize = this.imageSize();
    const mappedPoints: AnnotationPoint[] = [];
    for (let i = 0; i < shape.points.length; i++) {
      mappedPoints.push(screenToImagePixel(layout, shape.points[i], imgSize, this.state.turns));
    }
    if (mappedPoints.length < 2) return;
    if (shape.kind === 'rectangle') {
      mark.kind = 'box';
    } else if (shape.kind === 'arrow') {
      mark.kind = 'arrow';
    } else if (shape.kind === 'ellipse') {
      mark.kind = 'ellipse';
    } else {
      mark.kind = 'line';
    }
    mark.points = mappedPoints;
    mark.widths = undefined;
    this.predictedTail = undefined;
    this.activeStrokeSnapped = true;
    Haptics.tick();
    this.showPenkitStatus(this.shapeSnappedLabel(shape.kind));
    this.redraw();
  }

  private handleNativeShapeRecognized(event: NativeRecognizedShapeEvent): void {
    if (!this.mounted || !this.smartShapesEnabled || !this.draftMark || this.activeStrokeSnapped) return;
    const rawPts: AnnotationPoint[] = this.strokeSession.smoothedPoints.map(
      (pt: StrokePoint): AnnotationPoint => ({ x: pt.x, y: pt.y })
    );
    if (rawPts.length < 4) return;
    const layout = this.currentLayout();
    const fallback = recognizeInstantShape(rawPts);
    if (fallback && fallback.kind === event.kind) {
      this.applyRecognizedShapeToDraft(
        {
          kind: event.kind,
          points: fallback.points,
          bounds: fallback.bounds,
          confidence: 0.96,
          source: 'native'
        },
        layout
      );
      return;
    }
    // Construct crisp geometry directly from stroke endpoints/bounds for the native shape kind
    const first = rawPts[0];
    const last = rawPts[rawPts.length - 1];
    let minX = first.x;
    let maxX = first.x;
    let minY = first.y;
    let maxY = first.y;
    for (let i = 1; i < rawPts.length; i++) {
      if (rawPts[i].x < minX) minX = rawPts[i].x;
      if (rawPts[i].x > maxX) maxX = rawPts[i].x;
      if (rawPts[i].y < minY) minY = rawPts[i].y;
      if (rawPts[i].y > maxY) maxY = rawPts[i].y;
    }
    const bounds: ShapeBounds2D = { x: minX, y: minY, width: maxX - minX, height: maxY - minY };
    const points: AnnotationPoint[] = event.kind === 'arrow'
      ? [first, findArrowTipPoint(rawPts)]
      : event.kind === 'line'
        ? [first, last]
        : [{ x: minX, y: minY }, { x: maxX, y: maxY }];
    this.applyRecognizedShapeToDraft(
      {
        kind: event.kind,
        points: points,
        bounds: bounds,
        confidence: 0.94,
        source: 'native'
      },
      layout
    );
  }

  private armShapeHoldTimer(): void {
    this.clearShapeHoldTimer();
    if (!this.smartShapesEnabled || this.tool !== 'pen' || this.activeStrokeSnapped) return;
    this.holdAnchorWallMs = Date.now();
    this.shapeHoldTimer = setTimeout(() => {
      this.shapeHoldTimer = -1;
      if (!this.mounted || !this.smartShapesEnabled || !this.draftMark || this.activeStrokeSnapped) return;
      const pts: AnnotationPoint[] = this.strokeSession.smoothedPoints.map(
        (pt: StrokePoint): AnnotationPoint => ({ x: pt.x, y: pt.y })
      );
      const wallElapsed = Math.max(0, Date.now() - this.holdAnchorWallMs);
      if (!shouldTriggerShapeHold(pts, wallElapsed, DEFAULT_SHAPE_HOLD_MS)) return;
      const recognized = recognizeInstantShape(pts);
      if (recognized) {
        this.applyRecognizedShapeToDraft(recognized, this.currentLayout());
      }
    }, DEFAULT_SHAPE_HOLD_MS + 30);
  }

  private buildPenSample(event: TouchEvent, touch: TouchObject): PenSample {
    const source = classifyInputSource(event.sourceTool);
    const rawPressure = typeof event.pressure === 'number' && event.pressure > 0
      ? event.pressure
      : (typeof touch.pressure === 'number' ? touch.pressure : 0);
    const contactArea = Math.max(
      typeof touch.width === 'number' && Number.isFinite(touch.width) ? touch.width : 0,
      typeof touch.height === 'number' && Number.isFinite(touch.height) ? touch.height : 0
    );
    const tsMs = normalizeEventTimestampMs(event.timestamp, Date.now());
    return {
      x: touch.x,
      y: touch.y,
      timestampMs: tsMs,
      pressure: normalizePenPressure(rawPressure, source),
      tiltX: typeof event.tiltX === 'number' && Number.isFinite(event.tiltX) ? event.tiltX : 0,
      tiltY: typeof event.tiltY === 'number' && Number.isFinite(event.tiltY) ? event.tiltY : 0,
      source: source,
      contactArea: contactArea,
      touchId: touch.id
    };
  }

  private eraseAtImagePoint(imagePt: AnnotationPoint, scale: number): void {
    const strokeVp = ANNOTATION_STROKE_WIDTHS[this.widthIndex] || ANNOTATION_STROKE_WIDTHS[1];
    const eraserRadiusImg = Math.max(14, strokeVp * 3.2) / Math.max(scale, 1e-6);
    const hitIds = hitTestMarksForEraser(this.state.marks, imagePt, eraserRadiusImg);
    if (hitIds.length === 0) return;
    if (!this.eraseBeforeState) {
      this.eraseBeforeState = cloneAnnotationState(this.state);
    }
    const remaining: AnnotationMark[] = [];
    for (let i = 0; i < this.state.marks.length; i++) {
      if (!hitIds.includes(this.state.marks[i].id)) {
        remaining.push(this.state.marks[i]);
      }
    }
    if (remaining.length !== this.state.marks.length) {
      this.state.marks = remaining;
      this.erasedAnyInStroke = true;
      Haptics.tick();
    }
  }

  private handleCanvasTouch(event: TouchEvent): void {
    if (!this.pixels || this.exporting) return;
    const touch = event.changedTouches && event.changedTouches.length > 0
      ? event.changedTouches[0]
      : (event.touches && event.touches.length > 0 ? event.touches[0] : undefined);
    if (!touch) return;

    const sample = this.buildPenSample(event, touch);
    if (sample.source === 'pen' && !this.stylusDetected) {
      this.stylusDetected = true;
    }

    // Track palm rejection on touch-down/move; always allow TouchType.Up/Cancel to close active strokes cleanly.
    if (event.type === TouchType.Down || event.type === TouchType.Move) {
      const decision = this.palmFilter.evaluate(sample);
      if (!decision.accept) {
        if (event.type === TouchType.Down && decision.reason === 'palm_area') {
          this.showPenkitStatus(tr('penkit_palm_ignored'));
        }
        return;
      }
    }

    if (sample.source === 'pen') {
      this.penkit?.boostFrame(event.type);
    }

    // Direct low-latency touch handling for Pen and Eraser tools (works smoothly for both M-Pencil and finger).
    if (this.tool !== 'pen' && this.tool !== 'eraser') return;

    const layout = this.currentLayout();
    const imgSize = this.imageSize();
    const scale = Math.max(layout.scale, 1e-6);

    if (event.type === TouchType.Down) {
      if (this.strokeSession.isActive) {
        // Ignore secondary non-pen touches (e.g. resting palm) while a stroke is active.
        if (sample.source !== 'pen' || sample.touchId === this.strokeSession.touchId) {
          return;
        }
        // Finalize any prior stroke cleanly before beginning a new stylus stroke.
        if (this.tool === 'eraser') {
          this.commitPendingEraseHistory();
        } else if (this.draftMark && this.draftMark.points.length >= 2) {
          const priorNext = cloneAnnotationState(this.state);
          priorNext.marks.push(this.draftMark);
          this.draftMark = undefined;
          this.commitNextState(priorNext);
        }
        this.strokeSession.reset();
      }
      if (this.textInputOpen) {
        this.textInputOpen = false;
      }
      this.clearShapeHoldTimer();
      this.activeStrokeSnapped = false;
      this.predictedTail = undefined;
      const startPt = this.strokeSession.begin(sample);
      const imagePt = screenToImagePixel(layout, { x: startPt.x, y: startPt.y }, imgSize, this.state.turns);

      if (this.tool === 'eraser') {
        this.eraserCursor = { x: startPt.x, y: startPt.y };
        this.eraseBeforeState = undefined;
        this.erasedAnyInStroke = false;
        this.eraseAtImagePoint(imagePt, scale);
        this.redraw();
        return;
      }

      const strokeVp = ANNOTATION_STROKE_WIDTHS[this.widthIndex] || ANNOTATION_STROKE_WIDTHS[1];
      this.draftMark = {
        id: util.generateRandomUUID(),
        kind: 'pen',
        ink: this.inkIndex,
        width: strokeVp / scale,
        points: [imagePt],
        widths: [startPt.widthFactor]
      };
      if (this.smartShapesEnabled) {
        this.penkit?.processTouchForInstantShape(event);
      }
      this.redraw();
      return;
    }

    if (event.type === TouchType.Move) {
      if (!this.strokeSession.isActive) return;
      if (this.strokeSession.touchId !== -1 && sample.touchId !== this.strokeSession.touchId) return;
      const nextPt = this.strokeSession.push(sample, 1.0);
      if (this.tool === 'eraser') {
        this.eraserCursor = { x: sample.x, y: sample.y };
        const imagePt = screenToImagePixel(layout, { x: sample.x, y: sample.y }, imgSize, this.state.turns);
        this.eraseAtImagePoint(imagePt, scale);
        this.redraw();
        return;
      }

      if (this.smartShapesEnabled && !this.activeStrokeSnapped) {
        this.penkit?.processTouchForInstantShape(event);
      }
      const mark = this.draftMark;
      if (!mark || this.activeStrokeSnapped) return;
      if (nextPt) {
        const imagePt = screenToImagePixel(layout, { x: nextPt.x, y: nextPt.y }, imgSize, this.state.turns);
        mark.points.push(imagePt);
        if (!mark.widths) mark.widths = [];
        mark.widths.push(nextPt.widthFactor);
      }
      const predicted = this.penkit
        ? this.penkit.predictPoint(event, this.strokeSession.rawSamples)
        : undefined;
      this.predictedTail = predicted
        ? screenToImagePixel(layout, { x: predicted.x, y: predicted.y }, imgSize, this.state.turns)
        : undefined;
      if (this.smartShapesEnabled) {
        // Inline hold-at-end check prevents 240Hz micro-jitter Move events from starving Smart Shape snapping.
        const smoothedPts: AnnotationPoint[] = this.strokeSession.smoothedPoints.map(
          (pt: StrokePoint): AnnotationPoint => ({ x: pt.x, y: pt.y })
        );
        if (shouldTriggerShapeHold(smoothedPts, this.strokeSession.holdDurationMs(sample.timestampMs), DEFAULT_SHAPE_HOLD_MS)) {
          const recognized = recognizeInstantShape(smoothedPts);
          if (recognized) {
            this.clearShapeHoldTimer();
            this.applyRecognizedShapeToDraft(recognized, layout);
            return;
          }
        }
        if (this.shapeHoldTimer === -1 || this.strokeSession.lastPushMovedHoldAnchor) {
          this.armShapeHoldTimer();
        }
      }
      this.redraw();
      return;
    }

    if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
      if (!this.strokeSession.isActive) return;
      const matchesActive = this.strokeSession.touchId === -1 || sample.touchId === this.strokeSession.touchId;
      if (event.type === TouchType.Up && !matchesActive) return;
      if (event.type === TouchType.Cancel && !matchesActive && event.touches && event.touches.length > 0) return;

      this.clearShapeHoldTimer();
      this.predictedTail = undefined;
      if (this.tool === 'eraser') {
        this.commitPendingEraseHistory();
        this.strokeSession.reset();
        this.redraw();
        return;
      }

      if (this.smartShapesEnabled && !this.activeStrokeSnapped) {
        this.penkit?.processTouchForInstantShape(event);
      }
      const mark = this.draftMark;
      this.draftMark = undefined;
      this.strokeSession.reset();
      this.activeStrokeSnapped = false;
      if (mark && mark.points.length >= 2) {
        const next = cloneAnnotationState(this.state);
        next.marks.push(mark);
        this.commitNextState(next);
      } else {
        this.redraw();
      }
    }
  }

  private rotateLeftAction(): void {
    if (!this.pixels || this.exporting) return;
    Haptics.tap();
    this.commitNextState(turnLeftState(this.state));
  }

  private resetFrameAction(): void {
    if (!this.pixels || this.exporting || isFrameUnchanged(this.state)) return;
    Haptics.tap();
    this.commitNextState(resetFrameState(this.state));
  }

  private selectShapeAction(shape: CropAspectRatio): void {
    if (!this.pixels || this.exporting) return;
    Haptics.selection();
    this.commitNextState(reshapeCropState(this.state, shape, this.imageSize()));
  }

  private clearMarksAction(): void {
    if (!this.pixels || this.exporting || this.state.marks.length === 0) return;
    Haptics.tap();
    const next = cloneAnnotationState(this.state);
    next.marks = [];
    this.commitNextState(next);
  }

  private applyTextMark(): void {
    const clean = this.pendingText.trim();
    const anchor = this.pendingTextAnchor;
    this.textInputOpen = false;
    this.pendingText = '';
    this.pendingTextAnchor = undefined;
    if (!clean || !anchor || !this.pixels) return;
    const layout = this.currentLayout();
    const scale = Math.max(layout.scale, 1e-6);
    const fontSizeVp = ANNOTATION_TEXT_SIZES[this.widthIndex] || ANNOTATION_TEXT_SIZES[1];
    const strokeVp = ANNOTATION_STROKE_WIDTHS[this.widthIndex] || ANNOTATION_STROKE_WIDTHS[1];
    const mark: AnnotationMark = {
      id: util.generateRandomUUID(),
      kind: 'text',
      ink: this.inkIndex,
      width: strokeVp / scale,
      points: [{ x: anchor.x, y: anchor.y }],
      text: clean,
      fontSize: fontSizeVp / scale
    };
    const next = cloneAnnotationState(this.state);
    next.marks.push(mark);
    Haptics.tap();
    this.commitNextState(next);
  }

  private gesturePoint(event: GestureEvent): AnnotationPoint {
    if (event.fingerList && event.fingerList.length > 0) {
      const finger = event.fingerList[0];
      if (Number.isFinite(finger.localX) && Number.isFinite(finger.localY)) {
        return { x: finger.localX, y: finger.localY };
      }
    }
    return { x: this.panStartX + event.offsetX, y: this.panStartY + event.offsetY };
  }

  private handleTapGesture(event: GestureEvent): void {
    if (this.tool !== 'text' || !this.pixels || this.exporting) return;
    let pt: AnnotationPoint = { x: this.canvasWidth / 2, y: this.canvasHeight / 2 };
    if (event.fingerList && event.fingerList.length > 0) {
      const finger = event.fingerList[0];
      if (Number.isFinite(finger.localX) && Number.isFinite(finger.localY)) {
        pt = { x: finger.localX, y: finger.localY };
      }
    }
    const layout = this.currentLayout();
    this.pendingTextAnchor = screenToImagePixel(layout, pt, this.imageSize(), this.state.turns);
    this.pendingText = '';
    this.textInputOpen = true;
    try {
      this.getUIContext().getFocusController().requestFocus('image.editor.text.input');
    } catch (_) {}
  }

  private handlePanStart(event: GestureEvent): void {
    if (!this.pixels || this.exporting) return;
    // Pen and eraser tools run on direct low-latency `onTouch` so stylus prediction & palm rejection work cleanly.
    if (this.tool === 'pen' || this.tool === 'eraser') return;
    if (this.palmRejectionEnabled && this.tool !== 'crop') {
      const source = classifyInputSource(event.sourceTool);
      if (source === 'finger') return;
    }
    if (this.textInputOpen) {
      this.textInputOpen = false;
    }
    const pt = this.gesturePoint(event);
    this.panStartX = pt.x;
    this.panStartY = pt.y;
    const layout = this.currentLayout();

    if (this.tool === 'crop') {
      const handle = hitTestCropHandle(pt, layout.crop);
      if (!handle) {
        this.cropDrag = undefined;
        return;
      }
      this.cropDrag = {
        handle: handle,
        startCrop: {
          x: this.state.crop.x,
          y: this.state.crop.y,
          width: this.state.crop.width,
          height: this.state.crop.height
        },
        startX: pt.x,
        startY: pt.y
      };
      this.redraw();
      return;
    }

    if (this.tool === 'text') return;

    const imagePt = screenToImagePixel(layout, pt, this.imageSize(), this.state.turns);
    const scale = Math.max(layout.scale, 1e-6);
    const strokeVp = ANNOTATION_STROKE_WIDTHS[this.widthIndex] || ANNOTATION_STROKE_WIDTHS[1];
    this.draftMark = {
      id: util.generateRandomUUID(),
      kind: this.tool,
      ink: this.inkIndex,
      width: strokeVp / scale,
      points: [imagePt]
    };
    this.redraw();
  }

  private handlePanUpdate(event: GestureEvent): void {
    if (!this.pixels || this.exporting) return;
    if (this.tool === 'pen' || this.tool === 'eraser') return;
    const pt = this.gesturePoint(event);
    const layout = this.currentLayout();

    if (this.tool === 'crop') {
      const drag = this.cropDrag;
      if (!drag || layout.picture.width <= 0 || layout.picture.height <= 0) return;
      const dx = (pt.x - drag.startX) / layout.picture.width;
      const dy = (pt.y - drag.startY) / layout.picture.height;
      const minNorm: AnnotationSize = {
        width: ANNOTATION_CROP_MINIMUM / layout.picture.width,
        height: ANNOTATION_CROP_MINIMUM / layout.picture.height
      };
      const pixelRatio = cropAspectRatioValue(this.state.shape, turnedSize(this.imageSize(), this.state.turns));
      const normRatio = pixelRatio !== undefined && layout.picture.width > 0
        ? (pixelRatio * layout.picture.height) / layout.picture.width
        : undefined;
      this.state.crop = dragCropRect(drag.startCrop, drag.handle, { width: dx, height: dy }, minNorm, normRatio);
      this.redraw();
      return;
    }

    const mark = this.draftMark;
    if (!mark) return;
    const imagePt = screenToImagePixel(layout, pt, this.imageSize(), this.state.turns);
    if (mark.points.length === 1) {
      mark.points.push(imagePt);
    } else {
      mark.points[1] = imagePt;
    }
    this.redraw();
  }

  private handlePanEnd(): void {
    if (this.tool === 'pen' || this.tool === 'eraser') return;
    if (this.tool === 'crop') {
      const drag = this.cropDrag;
      this.cropDrag = undefined;
      if (drag) {
        const changed =
          Math.abs(this.state.crop.x - drag.startCrop.x) > 1e-6 ||
          Math.abs(this.state.crop.y - drag.startCrop.y) > 1e-6 ||
          Math.abs(this.state.crop.width - drag.startCrop.width) > 1e-6 ||
          Math.abs(this.state.crop.height - drag.startCrop.height) > 1e-6;
        if (changed) {
          const before = cloneAnnotationState(this.state);
          before.crop = drag.startCrop;
          this.history.record(before);
          this.syncHistoryFlags();
        }
      }
      this.redraw();
      return;
    }

    const mark = this.draftMark;
    this.draftMark = undefined;
    if (mark && mark.points.length >= 2) {
      const next = cloneAnnotationState(this.state);
      next.marks.push(mark);
      this.commitNextState(next);
    } else {
      this.redraw();
    }
  }

  private applyTurnTransform(ctx: CanvasRenderer, size: AnnotationSize, turns: number): void {
    const normalized = ((Math.trunc(turns) % 4) + 4) % 4;
    if (normalized === 1) {
      ctx.translate(size.height, 0);
      ctx.rotate(Math.PI / 2);
    } else if (normalized === 2) {
      ctx.translate(size.width, size.height);
      ctx.rotate(Math.PI);
    } else if (normalized === 3) {
      ctx.translate(0, size.width);
      ctx.rotate(-Math.PI / 2);
    }
  }

  private drawMarks(
    ctx: CanvasRenderer,
    marks: AnnotationMark[],
    mapPoint: (p: AnnotationPoint) => AnnotationPoint,
    scale: number,
    fontUnit: string
  ): void {
    ctx.lineCap = 'round';
    ctx.lineJoin = 'round';
    for (let i = 0; i < marks.length; i++) {
      const mark = marks[i];
      const colorHex = annotationInkHex(mark.ink);
      const strokeW = Math.max(1, mark.width * scale);

      if (mark.kind === 'text') {
        if (!mark.text || mark.points.length === 0) continue;
        const anchor = mapPoint(mark.points[0]);
        const fontPx = Math.max(12, Math.round((mark.fontSize ?? 24) * scale));
        ctx.font = 'bold ' + String(fontPx) + fontUnit + ' sans-serif';
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        ctx.strokeStyle = isDarkAnnotationInk(mark.ink) ? ANNOTATION_HALO_LIGHT : ANNOTATION_HALO_DARK;
        ctx.lineWidth = Math.max(3, Math.round(fontPx * 0.18));
        ctx.strokeText(mark.text, anchor.x, anchor.y);
        ctx.fillStyle = colorHex;
        ctx.fillText(mark.text, anchor.x, anchor.y);
        continue;
      }

      if (mark.points.length < 2) continue;
      ctx.strokeStyle = colorHex;
      ctx.lineWidth = strokeW;

      if (mark.kind === 'box') {
        const p0 = mapPoint(mark.points[0]);
        const p1 = mapPoint(mark.points[mark.points.length - 1]);
        const rx = Math.min(p0.x, p1.x);
        const ry = Math.min(p0.y, p1.y);
        const rw = Math.abs(p1.x - p0.x);
        const rh = Math.abs(p1.y - p0.y);
        ctx.strokeRect(rx, ry, rw, rh);
        continue;
      }

      if (mark.kind === 'line') {
        const p0 = mapPoint(mark.points[0]);
        const p1 = mapPoint(mark.points[mark.points.length - 1]);
        ctx.beginPath();
        ctx.moveTo(p0.x, p0.y);
        ctx.lineTo(p1.x, p1.y);
        ctx.stroke();
        continue;
      }

      if (mark.kind === 'ellipse') {
        if (mark.points.length === 2) {
          const p0 = mapPoint(mark.points[0]);
          const p1 = mapPoint(mark.points[1]);
          const cx = (p0.x + p1.x) / 2;
          const cy = (p0.y + p1.y) / 2;
          const rx = Math.max(1, Math.abs(p1.x - p0.x) / 2);
          const ry = Math.max(1, Math.abs(p1.y - p0.y) / 2);
          ctx.beginPath();
          ctx.ellipse(cx, cy, rx, ry, 0, 0, Math.PI * 2);
          ctx.stroke();
        } else {
          const mappedEllipse: AnnotationPoint[] = [];
          for (let j = 0; j < mark.points.length; j++) {
            mappedEllipse.push(mapPoint(mark.points[j]));
          }
          ctx.beginPath();
          ctx.moveTo(mappedEllipse[0].x, mappedEllipse[0].y);
          for (let j = 1; j < mappedEllipse.length; j++) {
            ctx.lineTo(mappedEllipse[j].x, mappedEllipse[j].y);
          }
          ctx.closePath();
          ctx.stroke();
        }
        continue;
      }

      if (mark.kind === 'arrow') {
        const p0 = mapPoint(mark.points[0]);
        const p1 = mapPoint(mark.points[mark.points.length - 1]);
        ctx.beginPath();
        ctx.moveTo(p0.x, p0.y);
        ctx.lineTo(p1.x, p1.y);
        const head = computeArrowHead(p0, p1, strokeW);
        if (head) {
          ctx.moveTo(head.left.x, head.left.y);
          ctx.lineTo(head.tip.x, head.tip.y);
          ctx.lineTo(head.right.x, head.right.y);
        }
        ctx.stroke();
        continue;
      }

      // Smooth pen stroke with optional pressure/velocity width modulation
      const mapped: AnnotationPoint[] = [];
      for (let j = 0; j < mark.points.length; j++) {
        mapped.push(mapPoint(mark.points[j]));
      }
      const hasVarWidth = mark.widths !== undefined && mark.widths.length === mapped.length && mapped.length >= 2;
      if (hasVarWidth && mark.widths) {
        const widths = mark.widths;
        for (let j = 1; j < mapped.length; j++) {
          const prev = mapped[j - 1];
          const curr = mapped[j];
          const factor = (widths[j - 1] + widths[j]) * 0.5;
          ctx.lineWidth = Math.max(1, strokeW * factor);
          ctx.beginPath();
          ctx.moveTo(prev.x, prev.y);
          ctx.lineTo(curr.x, curr.y);
          ctx.stroke();
        }
        continue;
      }
      ctx.beginPath();
      ctx.moveTo(mapped[0].x, mapped[0].y);
      if (mapped.length === 2) {
        ctx.lineTo(mapped[1].x, mapped[1].y);
      } else {
        for (let j = 1; j < mapped.length - 1; j++) {
          const midX = (mapped[j].x + mapped[j + 1].x) / 2;
          const midY = (mapped[j].y + mapped[j + 1].y) / 2;
          ctx.quadraticCurveTo(mapped[j].x, mapped[j].y, midX, midY);
        }
        const last = mapped[mapped.length - 1];
        ctx.lineTo(last.x, last.y);
      }
      ctx.stroke();
    }
  }

  private drawCropOverlay(ctx: CanvasRenderer, frame: AnnotationRect): void {
    const w = this.canvasWidth;
    const h = this.canvasHeight;
    const minX = frame.x;
    const minY = frame.y;
    const maxX = frame.x + frame.width;
    const maxY = frame.y + frame.height;

    // Dim exterior with 4 surrounding rectangles
    ctx.fillStyle = ANNOTATION_DIM_FILL;
    if (minY > 0) ctx.fillRect(0, 0, w, minY);
    if (maxY < h) ctx.fillRect(0, maxY, w, h - maxY);
    if (minX > 0 && maxY > minY) ctx.fillRect(0, minY, minX, maxY - minY);
    if (maxX < w && maxY > minY) ctx.fillRect(maxX, minY, w - maxX, maxY - minY);

    // Frame outline
    ctx.strokeStyle = ANNOTATION_WHITE;
    ctx.lineWidth = ANNOTATION_CROP_LINE;
    ctx.strokeRect(minX, minY, frame.width, frame.height);

    // Rule of thirds while dragging
    if (this.cropDrag) {
      ctx.strokeStyle = ANNOTATION_THIRDS_STROKE;
      ctx.lineWidth = ANNOTATION_CROP_LINE;
      ctx.beginPath();
      for (let i = 1; i <= 2; i++) {
        const gx = minX + (frame.width * i) / 3;
        const gy = minY + (frame.height * i) / 3;
        ctx.moveTo(gx, minY);
        ctx.lineTo(gx, maxY);
        ctx.moveTo(minX, gy);
        ctx.lineTo(maxX, gy);
      }
      ctx.stroke();
    }

    // Corner L-brackets
    const corner = Math.min(ANNOTATION_CROP_CORNER, frame.width / 2, frame.height / 2);
    ctx.strokeStyle = ANNOTATION_WHITE;
    ctx.lineWidth = ANNOTATION_CROP_CORNER_WIDTH;
    ctx.lineCap = 'square';
    ctx.lineJoin = 'miter';
    ctx.beginPath();
    // Top-left
    ctx.moveTo(minX + corner, minY);
    ctx.lineTo(minX, minY);
    ctx.lineTo(minX, minY + corner);
    // Top-right
    ctx.moveTo(maxX - corner, minY);
    ctx.lineTo(maxX, minY);
    ctx.lineTo(maxX, minY + corner);
    // Bottom-left
    ctx.moveTo(minX + corner, maxY);
    ctx.lineTo(minX, maxY);
    ctx.lineTo(minX, maxY - corner);
    // Bottom-right
    ctx.moveTo(maxX - corner, maxY);
    ctx.lineTo(maxX, maxY);
    ctx.lineTo(maxX, maxY - corner);
    ctx.stroke();
  }

  private redraw(): void {
    if (!this.canvasReady || this.canvasWidth <= 0 || this.canvasHeight <= 0) return;
    const ctx = this.canvasContext;
    ctx.clearRect(0, 0, this.canvasWidth, this.canvasHeight);
    if (!this.pixels || this.pixelWidth <= 0 || this.pixelHeight <= 0) return;

    const layout = this.currentLayout();
    const imgSize = this.imageSize();

    ctx.save();
    ctx.beginPath();
    ctx.rect(layout.visible.x, layout.visible.y, layout.visible.width, layout.visible.height);
    ctx.clip();

    ctx.save();
    ctx.translate(layout.picture.x, layout.picture.y);
    ctx.scale(layout.scale, layout.scale);
    this.applyTurnTransform(ctx, imgSize, this.state.turns);
    ctx.drawImage(this.pixels, 0, 0, imgSize.width, imgSize.height);
    ctx.restore();

    const marksToDraw: AnnotationMark[] = this.draftMark
      ? this.state.marks.concat([this.draftMark])
      : this.state.marks;
    this.drawMarks(
      ctx,
      marksToDraw,
      (p: AnnotationPoint): AnnotationPoint => imagePixelToScreen(layout, p, imgSize, this.state.turns),
      layout.scale,
      'vp'
    );

    // Low-latency predicted ink preview tail while actively dragging a pen stroke
    if (this.draftMark && this.draftMark.kind === 'pen' && this.predictedTail && this.draftMark.points.length > 0) {
      const lastImg = this.draftMark.points[this.draftMark.points.length - 1];
      const p0 = imagePixelToScreen(layout, lastImg, imgSize, this.state.turns);
      const p1 = imagePixelToScreen(layout, this.predictedTail, imgSize, this.state.turns);
      const lastFactor = this.draftMark.widths && this.draftMark.widths.length > 0
        ? this.draftMark.widths[this.draftMark.widths.length - 1]
        : 1;
      ctx.save();
      ctx.strokeStyle = annotationInkHex(this.draftMark.ink);
      ctx.lineWidth = Math.max(1, this.draftMark.width * layout.scale * lastFactor);
      ctx.lineCap = 'round';
      ctx.globalAlpha = 0.72;
      ctx.beginPath();
      ctx.moveTo(p0.x, p0.y);
      ctx.lineTo(p1.x, p1.y);
      ctx.stroke();
      ctx.restore();
    }

    ctx.restore();

    if (this.tool === 'eraser' && this.eraserCursor) {
      const strokeVp = ANNOTATION_STROKE_WIDTHS[this.widthIndex] || ANNOTATION_STROKE_WIDTHS[1];
      const ringR = Math.max(14, strokeVp * 3.2);
      ctx.save();
      ctx.strokeStyle = ANNOTATION_WHITE;
      ctx.lineWidth = 1.5;
      ctx.beginPath();
      ctx.arc(this.eraserCursor.x, this.eraserCursor.y, ringR, 0, Math.PI * 2);
      ctx.stroke();
      ctx.restore();
    }

    if (this.tool === 'crop') {
      this.drawCropOverlay(ctx, layout.crop);
    }
  }

  private async renderExportPng(): Promise<ArrayBuffer> {
    if (!this.pixels || this.pixelWidth <= 0 || this.pixelHeight <= 0) {
      throw new Error('image_unavailable');
    }
    const imgSize = this.imageSize();
    const out = cropPixelRect(this.state, imgSize);
    const outW = Math.max(1, Math.min(MAX_DECODE_EDGE, Math.round(out.width)));
    const outH = Math.max(1, Math.min(MAX_DECODE_EDGE, Math.round(out.height)));

    const offscreen = new OffscreenCanvasRenderingContext2D(
      outW,
      outH,
      new RenderingContextSettings(true),
      LengthMetricsUnit.PX
    );
    offscreen.fillStyle = ANNOTATION_EXPORT_BG;
    offscreen.fillRect(0, 0, outW, outH);

    offscreen.save();
    offscreen.translate(-out.x, -out.y);

    offscreen.save();
    this.applyTurnTransform(offscreen, imgSize, this.state.turns);
    offscreen.drawImage(this.pixels, 0, 0, imgSize.width, imgSize.height);
    offscreen.restore();

    this.drawMarks(
      offscreen,
      this.state.marks,
      (p: AnnotationPoint): AnnotationPoint => turnPoint(p, imgSize, this.state.turns),
      1,
      'px'
    );
    offscreen.restore();

    const outPixels = offscreen.getPixelMap(0, 0, outW, outH);
    const packer = image.createImagePacker();
    try {
      const pngBytes = await packer.packToData(outPixels, { format: 'image/png', quality: 100 });
      if (!pngBytes || pngBytes.byteLength <= 0) throw new Error('image_export_failed');
      return pngBytes;
    } finally {
      await packer.release();
      await outPixels.release();
    }
  }

  private outputFileName(): string {
    const base = (this.sourceName || 'annotated').replace(/\.[a-zA-Z0-9]+$/, '').trim() || 'annotated';
    return base + '.png';
  }

  private async shareAction(): Promise<void> {
    if (!this.pixels || this.exporting) return;
    const host = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    if (!host) return;
    this.exporting = true;
    let tempPath = '';
    let shared = false;
    try {
      const pngBytes = await this.renderExportPng();
      const dir = host.cacheDir + '/annotated-share';
      if (!fileIo.accessSync(dir)) fileIo.mkdirSync(dir, true);
      tempPath = dir + '/' + util.generateRandomUUID() + '.png';
      const file = fileIo.openSync(tempPath, fileIo.OpenMode.CREATE | fileIo.OpenMode.WRITE_ONLY | fileIo.OpenMode.TRUNC);
      try {
        fileIo.writeSync(file.fd, pngBytes);
      } finally {
        fileIo.closeSync(file.fd);
      }
      const sharedData = new systemShare.SharedData({
        utd: uniformTypeDescriptor.UniformDataType.PNG,
        uri: fileUri.getUriFromPath(tempPath)
      });
      await new systemShare.ShareController(sharedData).show(host, {});
      shared = true;
    } catch (_) {
      toastCenter.error(tr('image_editor_export_failed'));
    } finally {
      if (!shared && tempPath) {
        try { fileIo.unlinkSync(tempPath); } catch (_) {}
      }
      if (this.mounted) this.exporting = false;
    }
  }

  private async doneAction(): Promise<void> {
    if (!this.pixels || this.exporting) return;
    const uiContext = this.getUIContext();
    const outName = this.outputFileName();
    this.exporting = true;
    let pngBytes: ArrayBuffer | undefined = undefined;
    try {
      pngBytes = await this.renderExportPng();
      Haptics.success();
    } catch (_) {
      toastCenter.error(tr('image_editor_export_failed'));
    } finally {
      if (this.mounted) this.exporting = false;
    }
    if (!pngBytes || !this.mounted) return;
    const exportedBytes = pngBytes;
    uiContext.runScopedTask(() => {
      this.onDone(exportedBytes, 'image/png', outName);
    });
  }

  private shapeLabel(shape: CropAspectRatio): string {
    switch (shape) {
      case 'free':
        return tr('image_editor_shape_free');
      case 'original':
        return tr('image_editor_shape_original');
      case 'square':
        return tr('image_editor_shape_square');
      default:
        return shape;
    }
  }

  private toolTitle(tool: AnnotationTool): string {
    switch (tool) {
      case 'box':
        return tr('image_editor_tool_box');
      case 'arrow':
        return tr('image_editor_tool_arrow');
      case 'pen':
        return tr('image_editor_tool_pen');
      case 'eraser':
        return tr('penkit_tool_eraser');
      case 'text':
        return tr('image_editor_tool_text');
      case 'crop':
        return tr('image_editor_tool_crop');
    }
  }

  private toolSymbol(tool: AnnotationTool): Resource {
    switch (tool) {
      case 'box':
        return $r('sys.symbol.rectangle');
      case 'arrow':
        return $r('sys.symbol.arrow_up_right');
      case 'pen':
        return $r('sys.symbol.scribble');
      case 'eraser':
        return $r('sys.symbol.xmark_circle_fill');
      case 'text':
        return $r('sys.symbol.textformat');
      case 'crop':
        return $r('sys.symbol.crop');
    }
  }

  private isTopActionEnabled(kind: 'cancel' | 'undo' | 'redo' | 'save'): boolean {
    if (this.exporting) return false;
    switch (kind) {
      case 'cancel':
        return true;
      case 'undo':
        return this.canUndo;
      case 'redo':
        return this.canRedo;
      case 'save':
        return this.pixelsReady;
    }
  }

  @Builder topIconButton(
    glyph: Resource,
    label: string,
    kind: 'cancel' | 'undo' | 'redo' | 'save',
    id: string,
    action: () => void
  ) {
    Button({ type: ButtonType.Circle }) {
      SymbolGlyph(glyph)
        .fontSize('19vp')
        .fontColor([Color.White])
    }
    .width(44)
    .height(44)
    .padding(0)
    .backgroundColor(Colors.photoViewerControl)
    .enabled(this.isTopActionEnabled(kind))
    .opacity(this.isTopActionEnabled(kind) ? 1 : 0.36)
    .accessibilityText(label)
    .onClick(action)
    .id(id)
  }

  @Builder shapeMenu() {
    Menu() {
      ForEach(CROP_ASPECT_RATIOS.slice(), (ratio: CropAspectRatio) => {
        MenuItem({ content: this.shapeLabel(ratio) })
          .selected(this.state.shape === ratio)
          .onClick(() => this.selectShapeAction(ratio))
      }, (ratio: CropAspectRatio) => ratio)
    }
  }

  @Builder topBar() {
    Row({ space: Tokens.spaceS }) {
      this.topIconButton($r('sys.symbol.xmark'), tr('cancel'), 'cancel', 'image.editor.cancel', () => this.onCancel())
      Blank()
      this.topIconButton($r('sys.symbol.undo'), tr('undo'), 'undo', 'image.editor.undo', () => this.undoAction())
      this.topIconButton($r('sys.symbol.redo'), tr('image_editor_redo'), 'redo', 'image.editor.redo', () => this.redoAction())
      this.topIconButton($r('sys.symbol.share'), tr('image_editor_share'), 'save', 'image.editor.save', () => {
        void this.shareAction();
      })
      Button(tr('done'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
        .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.onAction)
        .backgroundColor(Colors.action)
        .enabled(this.pixelsReady && !this.exporting)
        .opacity(this.pixelsReady && !this.exporting ? 1 : 0.45)
        .onClick(() => { void this.doneAction(); })
        .id('image.editor.done')
    }
    .width('100%')
    .padding({ left: Tokens.inset, right: Tokens.inset, top: Tokens.gap, bottom: Tokens.gap })
    .alignItems(VerticalAlign.Center)
  }

  @Builder inlineTextBar() {
    if (this.textInputOpen) {
      Row({ space: Tokens.spaceS }) {
        TextInput({ text: this.pendingText, placeholder: tr('image_editor_text_placeholder') })
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Color.White)
          .placeholderColor(ANNOTATION_SWATCH_IDLE_BORDER)
          .backgroundColor(ANNOTATION_IDLE_PILL_BG)
          .borderRadius(Tokens.radiusControl)
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .enterKeyType(EnterKeyType.Done)
          .onChange((value: string) => { this.pendingText = value; })
          .onSubmit(() => this.applyTextMark())
          .id('image.editor.text.input')

        Button(tr('image_editor_text_apply'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .enabled(this.pendingText.trim().length > 0)
          .onClick(() => this.applyTextMark())
          .id('image.editor.text.apply')
      }
      .width('100%')
      .padding({ left: Tokens.inset, right: Tokens.inset, bottom: Tokens.spaceS })
      .alignItems(VerticalAlign.Center)
    }
  }

  @Builder optionsRow() {
    if (this.tool === 'crop') {
      Row({ space: Tokens.spaceS }) {
        Button({ type: ButtonType.Capsule }) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph($r('sys.symbol.rotate_left'))
              .fontSize('17vp')
              .fontColor([Color.White])
            Text(tr('image_editor_rotate'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Color.White)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .backgroundColor(Colors.photoViewerControl)
        .enabled(this.pixelsReady && !this.exporting)
        .onClick(() => this.rotateLeftAction())
        .id('image.editor.rotate')

        Button({ type: ButtonType.Capsule }) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph($r('sys.symbol.aspectratio'))
              .fontSize('17vp')
              .fontColor([Color.White])
            Text(this.shapeLabel(this.state.shape))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Color.White)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .backgroundColor(Colors.photoViewerControl)
        .enabled(this.pixelsReady && !this.exporting)
        .bindMenu(this.shapeMenu())
        .accessibilityText(tr('image_editor_aspect'))
        .id('image.editor.shape')

        Blank()

        Button(tr('image_editor_reset'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .fontColor(Color.White)
          .backgroundColor(Colors.photoViewerControl)
          .enabled(this.pixelsReady && !this.exporting && !isFrameUnchanged(this.state))
          .opacity(!isFrameUnchanged(this.state) ? 1 : 0.36)
          .onClick(() => this.resetFrameAction())
          .id('image.editor.reset')
      }
      .width('100%')
      .padding({ left: Tokens.inset, right: Tokens.inset })
      .alignItems(VerticalAlign.Center)
    } else {
      Row({ space: Tokens.spaceS }) {
        Scroll() {
          Row({ space: Tokens.spaceXs }) {
            ForEach([0, 1, 2, 3, 4, 5], (idx: number) => {
              Button({ type: ButtonType.Circle }) {
                Circle()
                  .width(22)
                  .height(22)
                  .fill(ANNOTATION_INKS[idx])
                  .stroke(this.inkIndex === idx ? ANNOTATION_WHITE : ANNOTATION_SWATCH_IDLE_BORDER)
                  .strokeWidth(this.inkIndex === idx ? 2.5 : 1)
              }
              .width(26)
              .height(26)
              .padding(0)
              .backgroundColor(Color.Transparent)
              .responseRegion(ButtonStyles.touchRegion(26))
              .accessibilityText(tr('image_editor_ink_' + String(idx)))
              .onClick(() => {
                this.inkIndex = idx;
                Haptics.selection();
              })
              .id('image.editor.ink.' + String(idx))
            }, (idx: number) => 'ink-' + String(idx))
          }
        }
        .layoutWeight(1)
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Off)

        Row({ space: Tokens.spaceXs }) {
          ForEach([0, 1, 2], (wIdx: number) => {
            Button({ type: ButtonType.Circle }) {
              Circle()
                .width(wIdx === 0 ? 5 : wIdx === 1 ? 9 : 13)
                .height(wIdx === 0 ? 5 : wIdx === 1 ? 9 : 13)
                .fill(ANNOTATION_WHITE)
            }
            .width(28)
            .height(28)
            .padding(0)
            .backgroundColor(this.widthIndex === wIdx ? ANNOTATION_ACTIVE_PILL_BG : ANNOTATION_IDLE_PILL_BG)
            .responseRegion(ButtonStyles.touchRegion(28))
            .accessibilityText(tr('image_editor_width_' + String(wIdx)))
            .onClick(() => {
              this.widthIndex = wIdx;
              Haptics.selection();
            })
            .id('image.editor.width.' + String(wIdx))
          }, (wIdx: number) => 'width-' + String(wIdx))
        }
      }
      .width('100%')
      .padding({ left: Tokens.inset, right: Tokens.inset })
      .alignItems(VerticalAlign.Center)
    }
  }

  @Builder penkitBar() {
    if (this.tool === 'pen' || this.tool === 'eraser' || this.stylusDetected) {
      Scroll() {
        Row({ space: Tokens.spaceXs }) {
          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.wand_and_stars'))
                .fontSize('15vp')
                .fontColor([this.smartShapesEnabled ? Colors.onAction : Color.White])
              Text(tr('penkit_smart_shapes'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(this.smartShapesEnabled ? Colors.onAction : Color.White)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(this.smartShapesEnabled ? Colors.action : Colors.photoViewerControl)
          .enabled(this.pixelsReady && !this.exporting)
          .accessibilityText(tr('penkit_smart_shapes'))
          .onClick(() => this.toggleSmartShapes())
          .id('image.editor.penkit.shapes')

          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.hand_raised_fingers_spread'))
                .fontSize('15vp')
                .fontColor([this.palmRejectionEnabled ? Colors.onAction : Color.White])
              Text(tr('penkit_palm_rejection'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(this.palmRejectionEnabled ? Colors.onAction : Color.White)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(this.palmRejectionEnabled ? Colors.action : Colors.photoViewerControl)
          .enabled(this.pixelsReady && !this.exporting)
          .accessibilityText(tr('penkit_palm_rejection'))
          .onClick(() => this.togglePalmRejection())
          .id('image.editor.penkit.palm')

          if (this.stylusDetected) {
            Button({ type: ButtonType.Capsule }) {
              Row({ space: Tokens.spaceXs }) {
                SymbolGlyph($r('sys.symbol.square_and_pencil'))
                  .fontSize('15vp')
                  .fontColor([Color.White])
                Text(tr('penkit_stylus_active') + ' · ' + this.toolTitle(this.tool))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Color.White)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.photoViewerControl)
            .enabled(this.pixelsReady && !this.exporting)
            .onClick(() => this.handleBarrelDoubleTap(Date.now()))
            .id('image.editor.penkit.mode')
          }
        }
      }
      .width('100%')
      .padding({ left: Tokens.inset, right: Tokens.inset })
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
    }
  }

  @Builder toolsRow() {
    Row({ space: Tokens.spaceS }) {
      Scroll() {
        Row({ space: Tokens.spaceXs }) {
          ForEach(['box', 'arrow', 'pen', 'eraser', 'text', 'crop'], (item: AnnotationTool) => {
            Button({ type: ButtonType.Capsule }) {
              Row({ space: Tokens.spaceXs }) {
                SymbolGlyph(this.toolSymbol(item))
                  .fontSize('17vp')
                  .fontColor([this.tool === item ? Colors.onAction : Color.White])
                Text(this.toolTitle(item))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(this.tool === item ? Colors.onAction : Color.White)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(this.tool === item ? Colors.action : Colors.photoViewerControl)
            .enabled(this.pixelsReady && !this.exporting)
            .accessibilityText(this.toolTitle(item))
            .onClick(() => this.selectTool(item))
            .id('image.editor.tool.' + item)
          }, (item: AnnotationTool) => item)
        }
      }
      .layoutWeight(1)
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)

      Button({ type: ButtonType.Circle }) {
        SymbolGlyph($r('sys.symbol.trash'))
          .fontSize('19vp')
          .fontColor([Color.White])
      }
      .width(44)
      .height(44)
      .padding(0)
      .backgroundColor(Colors.photoViewerControl)
      .enabled(this.pixelsReady && !this.exporting && this.state.marks.length > 0)
      .opacity(this.state.marks.length > 0 ? 1 : 0.36)
      .accessibilityText(tr('clear'))
      .onClick(() => this.clearMarksAction())
      .id('image.editor.clear')
    }
    .width('100%')
    .padding({ left: Tokens.inset, right: Tokens.inset })
    .alignItems(VerticalAlign.Center)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      this.topBar()

      Stack() {
        Canvas(this.canvasContext)
          .width('100%')
          .height('100%')
          .onReady(() => {
            this.canvasReady = true;
            this.redraw();
          })
          .onAreaChange((_old: Area, area: Area) => {
            const w = Number(area.width);
            const h = Number(area.height);
            if (Number.isFinite(w) && Number.isFinite(h) && w > 0 && h > 0) {
              this.canvasWidth = w;
              this.canvasHeight = h;
              this.penkit?.configureInstantShape(
                w,
                h,
                DEFAULT_SHAPE_HOLD_MS,
                (ev: NativeRecognizedShapeEvent): void => this.handleNativeShapeRecognized(ev)
              );
              this.redraw();
            }
          })
          .onTouch((event: TouchEvent) => this.handleCanvasTouch(event))
          .gesture(
            GestureGroup(
              GestureMode.Exclusive,
              PanGesture({ fingers: 1, distance: 1 })
                .onActionStart((event: GestureEvent) => this.handlePanStart(event))
                .onActionUpdate((event: GestureEvent) => this.handlePanUpdate(event))
                .onActionEnd(() => this.handlePanEnd()),
              TapGesture()
                .onAction((event: GestureEvent) => this.handleTapGesture(event))
            )
          )
          .id('image.editor.canvas')

        if (this.penkitStatusText) {
          Text(this.penkitStatusText)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Color.White)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .borderRadius(Tokens.radiusCapsule)
            .backgroundColor(Colors.photoViewerControl)
            .position({ x: Tokens.inset, y: Tokens.spaceS })
            .id('image.editor.penkit.status')
        }

        if (this.loading || this.exporting) {
          LoadingProgress()
            .width(30)
            .height(30)
            .color(Color.White)
        } else if (this.loadFailed) {
          Text(tr('preview_unavailable'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Color.White)
        }
      }
      .width('100%')
      .layoutWeight(1)
      .clip(true)

      this.inlineTextBar()
      this.penkitBar()
      this.optionsRow()
      this.toolsRow()
    }
    .width('100%')
    .height('100%')
    .padding({ top: Tokens.gap, bottom: Tokens.inset })
    .backgroundColor(Colors.photoViewerBackdrop)
    .id('image.editor.surface')
  }
}
