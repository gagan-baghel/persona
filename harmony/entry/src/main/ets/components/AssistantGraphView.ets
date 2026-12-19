import { url } from '@kit.ArkTS';
import type { ExtensionPresentation } from '../core/ExtensionPresentation';
import type { ExtensionViewRecord } from '../core/ExtensionViewTree';
import {
  decodeGraphComponent, graphEdgeKey, graphStepSelection, layoutGraph
} from '../core/ViewGraphRender';
import type {
  GraphComponent, GraphEdge, GraphFrame, GraphNode, GraphNodeFact,
  GraphNodeLink, GraphPoint, GraphRenderLayout, GraphStepSelection
} from '../core/ViewGraphRender';
import { resolveBindableColor, resolveBindableString, resolveBindableTone } from '../core/ViewExpr';
import { resolveV14CanvasStrokeHex, resolveV14SemanticHex } from '../core/ViewV14Render';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { extensionIcon } from '../design/ExtensionIcons';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

interface GraphBounds { x: number; y: number; width: number; height: number; }

interface GraphEdgeShape {
  edge: GraphEdge;
  bounds: GraphBounds;
  path: string;
  labelX: number;
  labelY: number;
}

function graphLinkAllowed(address: string): boolean {
  if (address.length > 2000 || !address.startsWith('https://') || /[\s\\]/.test(address)) return false;
  try {
    const parsed: url.URL = url.URL.parseURL(address);
    return parsed.protocol === 'https:' && !!parsed.hostname && !parsed.username && !parsed.password;
  } catch (_) { return false; }
}

function renderKey(parts: string[]): string {
  return parts.map((part: string): string => String(part.length) + ':' + part).join('');
}

function graphNodeRecord(graph: GraphComponent, id: string): GraphNode | undefined {
  return graph.nodes.find((node: GraphNode): boolean => node.id === id);
}

const GRAPH_PADDING = 28;
const EDGE_ARROW = 6;

@ComponentV2
export struct AssistantGraphView {
  @Require @Param item: ExtensionViewRecord;
  @Param model: ExtensionPresentation | undefined = undefined;
  @Param revision: number = 0;
  @Param compact: boolean = false;
  @Param readOnly: boolean = false;
  @Event onLink: (address: string) => void = (_address: string): void => {};
  @Event onAction: (action: ExtensionViewRecord, title: string) => void =
    (_action: ExtensionViewRecord, _title: string): void => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private folds: string[] | undefined = undefined;
  @Local private stepIndex: number = 0;
  @Local private inspectedId: string = '';
  @Local private inspectOpen: boolean = false;
  @Local private viewportWidth: number = 0;
  @Local private viewportHeight: number = 0;
  private scroller: Scroller = new Scroller();
  private positioned: boolean = false;

  @Computed get graph(): GraphComponent {
    const _revision = this.revision;
    return decodeGraphComponent(this.item);
  }

  @Computed get layout(): GraphRenderLayout { return layoutGraph(this.graph, this.folds); }

  @Computed get edgeShapes(): GraphEdgeShape[] { return this.layout.edges.map((edge: GraphEdge) => this.edgeShape(edge)); }

  @Computed get step(): GraphStepSelection | undefined { return graphStepSelection(this.graph, this.layout, this.stepIndex); }

  @Computed get inspected(): GraphNode | undefined { return graphNodeRecord(this.graph, this.inspectedId); }

  @Monitor('revision', 'item') contentChanged(): void {
    if (this.stepIndex >= this.stepCount()) this.stepIndex = 0;
    if (this.inspectOpen && !this.inspected) this.inspectOpen = false;
  }

  private nodeWidth(): number {
    const size = Tokens.effectiveFontVp('cardTitle', this.env.fontScale, this.compact);
    return Math.round((this.compact ? 186 : 224) * Math.max(1, size / Tokens.typeSize('cardTitle', this.compact)));
  }

  private nodeHeight(): number {
    const title = Tokens.effectiveFontVp('cardTitle', this.env.fontScale, this.compact);
    const sub = Tokens.effectiveFontVp('caption', this.env.fontScale, this.compact);
    return Math.max(60, Math.ceil(title * 1.42 + sub * 1.42 + 22));
  }

  private pitchX(): number { return this.nodeWidth() + (this.graph.direction === 'down' ? 60 : 116); }
  private pitchY(): number { return this.nodeHeight() + (this.graph.direction === 'down' ? 78 : 68); }

  private point(id: string): GraphPoint {
    const slot = this.layout.at.get(id);
    return {
      x: GRAPH_PADDING + (slot?.x || 0) * this.pitchX(),
      y: GRAPH_PADDING + (slot?.y || 0) * this.pitchY()
    };
  }

  private contentWidth(): number {
    const foldMargin = this.graph.direction === 'down' ? 0 : GRAPH_PADDING;
    return (this.layout.width - 1) * this.pitchX() + this.nodeWidth() + GRAPH_PADDING * 2 + foldMargin;
  }

  private contentHeight(): number {
    const foldMargin = this.graph.direction === 'down' ? GRAPH_PADDING : 0;
    return (this.layout.height - 1) * this.pitchY() + this.nodeHeight() + GRAPH_PADDING * 2 + foldMargin;
  }

  private visibleNodes(): GraphNode[] {
    const byId = new Map<string, GraphNode>();
    for (const node of this.graph.nodes) if (!byId.has(node.id)) byId.set(node.id, node);
    const nodes: GraphNode[] = [];
    for (const id of this.layout.order) {
      const node = byId.get(id);
      if (node) nodes.push(node);
    }
    return nodes;
  }

  private frameBounds(frame: GraphFrame): GraphBounds {
    let x = Infinity, y = Infinity, right = 0, bottom = 0;
    for (const id of frame.members) {
      const point = this.point(id);
      x = Math.min(x, point.x);
      y = Math.min(y, point.y);
      right = Math.max(right, point.x + this.nodeWidth());
      bottom = Math.max(bottom, point.y + this.nodeHeight());
    }
    return { x: x - 8, y: y - 23, width: right - x + 16, height: bottom - y + 31 };
  }

  private edgeShape(edge: GraphEdge): GraphEdgeShape {
    const start = this.point(edge.from), end = this.point(edge.to);
    const right = this.graph.direction !== 'down';
    start.x += (right ? 1 : 0.5) * this.nodeWidth();
    start.y += (right ? 0.5 : 1) * this.nodeHeight();
    end.x += right ? 0 : this.nodeWidth() / 2;
    end.y += right ? this.nodeHeight() / 2 : 0;
    const midX = (start.x + end.x) / 2;
    const midY = (start.y + end.y) / 2;
    const x = Math.min(start.x, end.x) - EDGE_ARROW;
    const y = Math.min(start.y, end.y) - EDGE_ARROW;
    const sx = start.x - x, sy = start.y - y, ex = end.x - x, ey = end.y - y;
    const c1x = right ? midX - x : sx, c1y = right ? sy : midY - y;
    const c2x = right ? midX - x : ex, c2y = right ? ey : midY - y;
    const ax = right ? ex - EDGE_ARROW : ex - EDGE_ARROW / 2;
    const ay = right ? ey - EDGE_ARROW / 2 : ey - EDGE_ARROW;
    const bx = right ? ex - EDGE_ARROW : ex + EDGE_ARROW / 2;
    const by = right ? ey + EDGE_ARROW / 2 : ey - EDGE_ARROW;
    // ArkUI Path samples commands in pixels while the native node geometry is in vp.
    const px = (value: number): string => String(this.getUIContext().vp2px(value));
    return {
      edge: edge,
      bounds: { x: x, y: y, width: Math.abs(end.x - start.x) + EDGE_ARROW * 2, height: Math.abs(end.y - start.y) + EDGE_ARROW * 2 },
      path: 'M ' + px(sx) + ' ' + px(sy) + ' C ' + px(c1x) + ' ' + px(c1y) + ' ' + px(c2x) + ' ' + px(c2y) +
        ' ' + px(ex) + ' ' + px(ey) + ' M ' + px(ax) + ' ' + px(ay) + ' L ' + px(ex) + ' ' + px(ey) + ' L ' + px(bx) + ' ' + px(by),
      labelX: midX - 56,
      labelY: right ? midY - 28 : midY - 12
    };
  }

  private isHighlighted(id: string): boolean { return this.step?.nodes.has(id) === true; }

  private isHighlightedEdge(edge: GraphEdge): boolean { return this.step?.edges.has(graphEdgeKey(edge)) === true; }

  private edgeColor(edge: GraphEdge): string {
    if (edge.tone) return resolveV14SemanticHex(edge.tone, '', this.env.dark);
    if (this.isHighlightedEdge(edge)) return resolveV14SemanticHex('accent', '', this.env.dark);
    return resolveV14CanvasStrokeHex(this.env.dark);
  }

  private nodeColor(node: GraphNode): string { return resolveV14SemanticHex(node.tone || '', node.color || '', this.env.dark); }

  private modelData(): ExtensionViewRecord {
    const _revision = this.model?.dataModelRevision;
    return this.model?.dataModel || {};
  }

  private badgeText(node: GraphNode): string { return resolveBindableString(node.badge?.['text'], this.modelData()); }

  private badgeColor(node: GraphNode): string {
    const data = this.modelData();
    return resolveV14SemanticHex(resolveBindableTone(node.badge?.['tone'], data), resolveBindableColor(node.badge?.['color'], data), this.env.dark);
  }

  private nodeAccessibility(node: GraphNode): string {
    const progress = node.progress === undefined ? '' : Math.round(node.progress * 100).toString() + '%';
    return [node.title, this.badgeText(node), node.subtitle || '', progress].filter((part: string): boolean => part.length > 0).join(', ');
  }

  private stepCount(): number { return this.graph.steps?.length || 0; }

  private showStep(index: number): void {
    if (index < 0 || index >= this.stepCount()) return;
    Haptics.selection();
    this.stepIndex = index;
    const target = this.stepFocus();
    if (target) this.centerOn(target);
  }

  private stepFocus(): string {
    const firstEdge = this.layout.edges.find((edge: GraphEdge): boolean => this.isHighlightedEdge(edge));
    return this.layout.order.find((id: string): boolean => this.isHighlighted(id)) || firstEdge?.from || '';
  }

  private centerOn(id: string): void {
    if (!this.layout.at.has(id)) return;
    const point = this.point(id);
    this.scroller.scrollTo({
      xOffset: Math.max(0, point.x + (this.nodeWidth() - this.viewportWidth) / 2),
      yOffset: Math.max(0, point.y + (this.nodeHeight() - this.viewportHeight) / 2)
    });
  }

  private toggleFold(id: string): void {
    const current = this.folds || this.graph.folded || [];
    this.folds = current.includes(id) ? current.filter((value: string): boolean => value !== id) : [...current, id];
    Haptics.selection();
  }

  private folded(id: string): boolean { return (this.folds || this.graph.folded || []).includes(id); }

  private openInspector(id: string): void {
    this.inspectedId = id;
    this.inspectOpen = true;
    Haptics.tap();
  }

  private runNodeAction(): void {
    const node = this.inspected;
    if (!node?.action || !this.nodeActionAllowed(node.action)) return;
    this.inspectOpen = false;
    this.onAction(node.action, node.title);
  }

  private nodeActionAllowed(action: ExtensionViewRecord): boolean {
    if (this.readOnly || !Wire.text(action, 'id')) return false;
    return this.model?.canInteract() !== false || Object.keys(Wire.object(action, 'set')).length > 0;
  }

  private openInspectorLink(link: GraphNodeLink): void {
    if (this.readOnly || !graphLinkAllowed(link.url)) return;
    this.onLink(link.url);
  }

  @Builder private stepControls() {
    Column({ space: Tokens.fine }) {
      if (this.step) {
        Text(this.step?.title || '')
          .fontSize(Tokens.typeSize('cardTitle', this.compact))
          .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
        if (this.step?.detail) {
          Text(this.step?.detail || '')
            .fontSize(Tokens.typeSize('secondary', this.compact))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary).width('100%')
        }
      }
      Flex({ wrap: FlexWrap.Wrap }) {
        Button(tr('extension_ui_graph_previous'), { buttonStyle: ButtonStyleMode.TEXTUAL })
          .attributeModifier(ButtonStyles.quiet).enabled(this.stepIndex > 0).constraintSize({ minHeight: 48 })
          .onClick((): void => this.showStep(this.stepIndex - 1))
        Button(tr('extension_ui_graph_next'), { buttonStyle: ButtonStyleMode.TEXTUAL })
          .attributeModifier(ButtonStyles.quiet).enabled(this.stepIndex + 1 < this.stepCount()).constraintSize({ minHeight: 48 })
          .onClick((): void => this.showStep(this.stepIndex + 1))
        Button(tr('extension_ui_graph_reset'), { buttonStyle: ButtonStyleMode.TEXTUAL })
          .attributeModifier(ButtonStyles.quiet).enabled(this.stepIndex > 0).constraintSize({ minHeight: 48 })
          .onClick((): void => this.showStep(0))
      }.width('100%')
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private frame(frame: GraphFrame) {
    Column() {
      Text(frame.group)
        .fontSize(Tokens.typeSize('caption', this.compact))
        .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
    }.alignItems(HorizontalAlign.Start).padding({ left: 8, right: 8, top: 2 })
      .width(this.frameBounds(frame).width).height(this.frameBounds(frame).height)
      .position({ x: this.frameBounds(frame).x, y: this.frameBounds(frame).y })
      .backgroundColor(Colors.v35Wash).borderRadius(Tokens.radiusCard).hitTestBehavior(HitTestMode.None)
      .border({ width: Tokens.divider, color: Colors.divider })
  }

  @Builder private edge(shape: GraphEdgeShape) {
    Path()
      .commands(shape.path).fillOpacity(0)
      .stroke(this.edgeColor(shape.edge)).strokeWidth(this.isHighlightedEdge(shape.edge) ? 3 : 1.25)
      .strokeOpacity(this.step && !this.isHighlightedEdge(shape.edge) ? 0.45 : 1)
      .width(shape.bounds.width).height(shape.bounds.height)
      .position({ x: shape.bounds.x, y: shape.bounds.y }).hitTestBehavior(HitTestMode.None)
    if (shape.edge.label) {
      Text(shape.edge.label)
        .fontSize(Tokens.typeSize('caption', this.compact))
        .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.ink).textAlign(TextAlign.Center).maxLines(2)
        .fontWeight(this.isHighlightedEdge(shape.edge) ? FontWeight.Medium : FontWeight.Regular)
        .textOverflow({ overflow: TextOverflow.Ellipsis }).backgroundColor(Colors.surface)
        .borderRadius(Tokens.radiusCapsule).padding({ left: 4, right: 4 })
        .constraintSize({ maxWidth: 112 }).width(112)
        .position({ x: shape.labelX, y: shape.labelY }).hitTestBehavior(HitTestMode.None)
    }
  }

  @Builder private node(node: GraphNode) {
    Stack({ alignContent: Alignment.TopStart }) {
      Button({ type: ButtonType.Normal }) {
        Column({ space: 2 }) {
          Row({ space: Tokens.fine }) {
            if (node.icon) {
              SymbolGlyph(extensionIcon(node.icon)).fontSize('16vp').fontColor([this.nodeColor(node)])
                .accessibilityLevel('no')
            }
            Text(node.title).layoutWeight(1)
              .fontSize(Tokens.typeSize('cardTitle', this.compact))
              .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Medium).fontColor(Colors.ink)
              .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
            if (this.badgeText(node)) {
              Text(this.badgeText(node))
                .fontSize(Tokens.typeSize('badge', this.compact))
                .minFontScale(Tokens.typeMinScale('badge')).maxFontScale(Tokens.typeMaxScale('badge'))
                .fontColor(this.badgeColor(node)).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
                .constraintSize({ maxWidth: 72 }).padding({ left: 6, right: 6, top: 2, bottom: 2 })
                .backgroundColor(Colors.control).borderRadius(Tokens.radiusCapsule)
            }
          }.width('100%')
          if (node.subtitle) {
            Text(node.subtitle).fontSize(Tokens.typeSize('caption', this.compact))
              .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
          }
        }.width('100%').alignItems(HorizontalAlign.Start)
      }
      .width('100%').height('100%').padding({ left: 12, right: 10, top: 4, bottom: 7 })
      .backgroundColor(this.isHighlighted(node.id) ? Colors.v35SlateTileWash : Colors.surface)
      .borderRadius(Tokens.radiusCard)
      .border({ width: this.isHighlighted(node.id) || node.id === this.graph.selected ? 2 : Tokens.divider,
        color: this.isHighlighted(node.id) || node.id === this.graph.selected ? Colors.link : Colors.divider })
      .accessibilityText(this.nodeAccessibility(node)).accessibilitySelected(this.isHighlighted(node.id))
      .onClick((): void => this.openInspector(node.id))
      if (node.tone || node.color) {
        Row().width(3).height(this.nodeHeight() - 22).position({ x: 0, y: 11 })
          .backgroundColor(this.nodeColor(node)).borderRadius(Tokens.radiusCapsule).hitTestBehavior(HitTestMode.None)
      }
      if (node.progress !== undefined) {
        Progress({ value: node.progress * 100, total: 100, type: ProgressType.Linear })
          .style({ strokeWidth: 3 }).color(this.nodeColor(node)).backgroundColor(Colors.divider)
          .width(this.nodeWidth() - 24).height(3).position({ x: 12, y: this.nodeHeight() - 8 })
          .accessibilityLevel('no').hitTestBehavior(HitTestMode.None)
      }
    }
    .width(this.nodeWidth()).height(this.nodeHeight())
    .position(this.point(node.id))
  }

  @Builder private foldControl(id: string) {
    Button({ type: ButtonType.Circle, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      if (this.folded(id) && (this.layout.folds.get(id) || 0) > 0) {
        Text('+' + (this.layout.folds.get(id) || 0).toString()).fontColor(Colors.ink)
          .fontSize(Tokens.typeSize('caption', this.compact))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
      } else {
        SymbolGlyph(this.folded(id) ? $r('sys.symbol.chevron_right') : $r('sys.symbol.chevron_down'))
          .fontSize('14vp').fontColor([Colors.secondary]).accessibilityLevel('no')
      }
    }
    .width(48).height(48).padding(0)
    .backgroundColor(Colors.control)
    .accessibilityText(tr(this.folded(id) ? 'extension_ui_graph_unfold' : 'extension_ui_graph_fold'))
    .position({
      x: this.point(id).x + (this.graph.direction === 'down' ? this.nodeWidth() / 2 - 24 : this.nodeWidth() + 4),
      y: this.point(id).y + (this.graph.direction === 'down' ? this.nodeHeight() + 4 : this.nodeHeight() / 2 - 24)
    })
    .onClick((): void => this.toggleFold(id))
  }

  @Builder private inspector() {
    Scroll() {
      Column({ space: Tokens.gap }) {
        if (this.inspected) {
          Text(this.inspected?.title || '')
            .fontSize(Tokens.typeSize('pageTitle', this.compact))
            .minFontScale(Tokens.typeMinScale('pageTitle')).maxFontScale(Tokens.typeMaxScale('pageTitle'))
            .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
          if (this.badgeText(this.inspected)) {
            Text(this.badgeText(this.inspected))
              .fontSize(Tokens.typeSize('caption', this.compact))
              .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(this.badgeColor(this.inspected))
          }
          if (this.inspected?.subtitle) this.inspectorText(this.inspected?.subtitle || '', Colors.secondary)
          if (this.inspected?.detail) this.inspectorText(this.inspected?.detail || '', Colors.ink)
          ForEach(this.inspected?.facts || [], (fact: GraphNodeFact) => {
            Row({ space: Tokens.gap }) {
              if (fact.icon) {
                SymbolGlyph(extensionIcon(fact.icon)).fontSize('16vp').fontColor([Colors.secondary]).accessibilityLevel('no')
              }
              Column({ space: Tokens.fine }) {
                if (fact.label) this.inspectorText(fact.label, Colors.secondary)
                this.inspectorText(fact.value, Colors.ink)
              }.layoutWeight(1).alignItems(HorizontalAlign.Start)
            }.width('100%')
          }, (fact: GraphNodeFact, i: number): string => renderKey([String(i), fact.label, fact.value, fact.icon]))
          ForEach(this.inspected?.links || [], (link: GraphNodeLink) => {
            if (graphLinkAllowed(link.url)) {
              if (this.readOnly) {
                this.inspectorText(link.title, Colors.secondary)
              } else {
                Button(link.title, { buttonStyle: ButtonStyleMode.TEXTUAL })
                  .attributeModifier(ButtonStyles.quiet).constraintSize({ minHeight: 48 })
                  .onClick((): void => this.openInspectorLink(link))
              }
            }
          }, (link: GraphNodeLink, i: number): string => renderKey([String(i), link.title, link.url]))
          if (!this.readOnly && this.inspected?.action && Wire.text(this.inspected.action, 'id')) {
            Button(tr('open'), { buttonStyle: ButtonStyleMode.TEXTUAL })
              .attributeModifier(ButtonStyles.quiet).constraintSize({ minHeight: 48 })
              .enabled(this.nodeActionAllowed(this.inspected.action))
              .onClick((): void => this.runNodeAction())
          }
        }
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.page)
    }.width('100%').scrollBar(BarState.Auto)
  }

  @Builder private inspectorText(value: string, color: ResourceColor) {
    Text(value).fontSize(Tokens.typeSize('bodyReading', this.compact))
      .minFontScale(Tokens.typeMinScale('bodyReading')).maxFontScale(Tokens.typeMaxScale('bodyReading'))
      .fontColor(color).width('100%')
  }

  build() {
    Column({ space: Tokens.gap }) {
      if (this.stepCount() > 0) this.stepControls()
      if (this.layout.order.length > 0) {
        Scroll(this.scroller) {
          Stack({ alignContent: Alignment.TopStart }) {
            ForEach(this.layout.frames, (frame: GraphFrame) => this.frame(frame),
              (frame: GraphFrame): string => renderKey([frame.group, ...frame.members]))
            ForEach(this.edgeShapes, (shape: GraphEdgeShape) => this.edge(shape),
              (shape: GraphEdgeShape): string => renderKey([shape.edge.from, shape.edge.to, shape.edge.label || '', shape.edge.tone || '',
                String(shape.bounds.x), String(shape.bounds.y), shape.path]))
            ForEach(this.visibleNodes(), (node: GraphNode) => this.node(node),
              (node: GraphNode): string => String(this.revision) + ':' + node.id)
            ForEach(this.layout.order, (id: string) => {
              if (this.layout.folds.has(id)) this.foldControl(id)
            }, (id: string): string => id)
          }.width(this.contentWidth()).height(this.contentHeight())
        }.width('100%').height(Math.min(this.contentHeight(), this.compact ? 248 : 408))
          .align(Alignment.TopStart).scrollable(ScrollDirection.FREE).scrollBar(BarState.Auto)
          .nestedScroll({ scrollForward: NestedScrollMode.SELF_FIRST, scrollBackward: NestedScrollMode.SELF_FIRST })
          .backgroundColor(Colors.canvas).borderRadius(Tokens.radiusCard).clip(true)
          .onAreaChange((_old: Area, next: Area): void => {
            this.viewportWidth = Number(next.width);
            this.viewportHeight = Number(next.height);
            if (!this.positioned && this.viewportWidth > 0 && this.viewportHeight > 0) {
              this.positioned = true;
              this.centerOn(this.stepFocus() || this.graph.selected || this.layout.order[0]);
            }
          })
      } else {
        this.inspectorText(tr('extension_ui_graph_empty'), Colors.secondary)
      }
      Column().width(0).height(0)
        .bindSheet($$this.inspectOpen, this.inspector(), {
          height: SheetSize.MEDIUM, detents: [SheetSize.MEDIUM, SheetSize.LARGE], showClose: true
        })
    }.width('100%').alignItems(HorizontalAlign.Start).id('assistant.graph')
  }
}
