import PersonaWire
import SwiftUI

// Native SwiftUI renderers for UI v14 declarative primitives in the canonical v3.5 Editorial Borderless Seamless Flat
// + 90/8/2 Semantic Color visual language:
// `cell_strip`, `matrix_grid`, `diagram` (Canvas/Path allowlist), `formula`, and `control_bar` (`pills` and `slider`).
// All visuals use EditorialV35 / Theme tokens and render cleanly in both live interactive mode and static exports.

// MARK: - Shared v3.5 Semantic Color Resolution

private enum V14Color {
    static func seriesFill(index: Int, tone: String?, color: String?, active: Bool) -> Color {
        if !active { return EditorialV35.inset }
        if let c = color {
            switch c {
            case "blue", "indigo": return EditorialV35.slateIndigo
            case "amber", "orange", "yellow": return EditorialV35.ochreSand
            case "green", "teal": return EditorialV35.botanicalSage
            case "red": return EditorialV35.terracotta
            case "purple", "pink": return EditorialV35.iris
            case "gray": return EditorialV35.ink3
            default: break
            }
        }
        if let t = tone {
            switch t {
            case "positive": return EditorialV35.botanicalSage
            case "caution": return EditorialV35.ochreSand
            case "danger": return EditorialV35.terracotta
            default: break
            }
        }
        switch index {
        case 0: return EditorialV35.slateIndigo
        case 1: return EditorialV35.ochreSand
        case 2: return EditorialV35.botanicalSage
        default: return EditorialV35.ink3
        }
    }

    static func diagramColor(tone: String?, color: String?, dark: Bool) -> Color? {
        EditorialV35.diagramPaint(tone: tone, color: color, dark: dark)
    }

    static func formulaInk(tone: String?, color: String?, role: FormulaTermRole) -> Color {
        if role == .numerator {
            return EditorialV35.formulaNumeratorInk
        }
        if let t = tone {
            switch t {
            case "positive": return EditorialV35.formulaResultInk
            case "caution": return EditorialV35.formulaDenominatorInk
            case "danger": return EditorialV35.terracotta
            default: break
            }
        }
        if let c = color {
            switch c {
            case "blue", "indigo": return EditorialV35.formulaNumeratorInk
            case "amber", "orange", "yellow": return EditorialV35.formulaDenominatorInk
            case "green", "teal": return EditorialV35.formulaResultInk
            case "red": return EditorialV35.terracotta
            case "purple", "pink": return EditorialV35.iris
            default: break
            }
        }
        return EditorialV35.ink
    }
}

private enum FormulaTermRole {
    case topLevel
    case numerator
    case denominator
}

// MARK: - 1. cell_strip

struct ExtensionCellStripView: View {
    var component: ExtensionCellStripComponent
    @Environment(\.extensionV14Runtime) private var runtime
    @Environment(\.extensionItemLocation) private var location
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var titleText: String? {
        runtime?.boundOptionalString(literal: component.title, componentKey: component.key, location: location, field: "title")
            ?? component.title
    }

    private var captionText: String? {
        runtime?.boundOptionalString(literal: component.caption, componentKey: component.key, location: location, field: "caption")
            ?? component.caption
    }

    var body: some View {
        let cells = Array(component.cells.prefix(64))
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            if let title = titleText, !title.isEmpty {
                Text(title)
                    .font(EditorialV35.metricLabelFont)
                    .foregroundStyle(EditorialV35.ink3)
            }
            if !cells.isEmpty {
                proportionalBar(cells)
                legendRows(cells)
            }
            if let caption = captionText, !caption.isEmpty {
                Text(caption)
                    .font(Theme.Font.label)
                    .foregroundStyle(EditorialV35.ink3)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-ui-cell-strip")
    }

    private func resolvedRatio(_ cell: ExtensionCellItem) -> Double {
        let raw = runtime?.number(cell.widthRatio) ?? ExtensionV14Expr.evalNumber(cell.widthRatio, model: [:])
        if let raw, raw.isFinite, raw > 0 { return raw }
        return 1.0
    }

    @ViewBuilder
    private func proportionalBar(_ cells: [ExtensionCellItem]) -> some View {
        let ratios = cells.map(resolvedRatio)
        let total = max(ratios.reduce(0, +), 0.0001)
        GeometryReader { geo in
            let gap = Theme.Space.xxs
            let usableWidth = max(0, geo.size.width - gap * CGFloat(max(0, cells.count - 1)))
            HStack(spacing: gap) {
                ForEach(Array(cells.enumerated()), id: \.offset) { idx, cell in
                    let fraction = ratios[idx] / total
                    let segWidth = max(EditorialV35.minSegmentWidth, usableWidth * CGFloat(fraction))
                    let tone = runtime?.tone(cell.tone) ?? ExtensionV14Expr.evalTone(cell.tone, model: [:])
                    let color = runtime?.color(cell.color) ?? ExtensionV14Expr.evalColor(cell.color, model: [:])
                    let active = runtime?.bool(cell.active, fallback: true) ?? ExtensionV14Expr.evalBool(cell.active, model: [:], fallback: true)
                    RoundedRectangle(cornerRadius: EditorialV35.barSegRadius, style: .continuous)
                        .fill(V14Color.seriesFill(index: idx, tone: tone, color: color, active: active))
                        .frame(width: segWidth)
                }
            }
            .animation(reduceMotion ? nil : Theme.Motion.layout, value: ratios)
        }
        .frame(height: EditorialV35.stripHeight)
        .background(EditorialV35.barTrack, in: .capsule)
        .clipShape(.capsule)
    }

    private func legendRows(_ cells: [ExtensionCellItem]) -> some View {
        FlowLayoutRow(spacing: Theme.Space.l) {
            ForEach(Array(cells.enumerated()), id: \.offset) { idx, cell in
                let label = runtime?.string(cell.label) ?? ExtensionV14Expr.evalString(cell.label, model: [:])
                let value = runtime?.optionalString(cell.value) ?? ExtensionV14Expr.evalOptionalString(cell.value, model: [:])
                let tone = runtime?.tone(cell.tone) ?? ExtensionV14Expr.evalTone(cell.tone, model: [:])
                let color = runtime?.color(cell.color) ?? ExtensionV14Expr.evalColor(cell.color, model: [:])
                let active = runtime?.bool(cell.active, fallback: true) ?? ExtensionV14Expr.evalBool(cell.active, model: [:], fallback: true)
                HStack(spacing: Theme.Space.sm) {
                    Circle()
                        .fill(V14Color.seriesFill(index: idx, tone: tone, color: color, active: active))
                        .frame(width: EditorialV35.legendDot, height: EditorialV35.legendDot)
                    Text(label)
                        .font(Theme.Font.label)
                        .foregroundStyle(EditorialV35.ink2)
                        .lineLimit(1)
                    if let value, !value.isEmpty {
                        Text(value)
                            .font(Theme.Font.labelStrong.monospacedDigit())
                            .foregroundStyle(EditorialV35.ink)
                            .lineLimit(1)
                    }
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}

// MARK: - 2. matrix_grid

struct ExtensionMatrixGridView: View {
    var component: ExtensionMatrixGridComponent
    @Environment(\.extensionV14Runtime) private var runtime
    @Environment(\.extensionItemLocation) private var location
    @Environment(\.extensionPicture) private var picture
    @Environment(\.colorScheme) private var colorScheme

    private var titleText: String? {
        runtime?.boundOptionalString(literal: component.title, componentKey: component.key, location: location, field: "title")
            ?? component.title
    }

    var body: some View {
        let cols = max(1, min(component.columns, 16))
        let cells = Array(component.cells.prefix(256))
        let rows = Int(ceil(Double(cells.count) / Double(cols)))
        let hasRowLabels = !(component.rowLabels ?? []).isEmpty

        VStack(alignment: .leading, spacing: Theme.Space.m) {
            if let title = titleText, !title.isEmpty {
                Text(title)
                    .font(EditorialV35.metricLabelFont)
                    .foregroundStyle(EditorialV35.ink3)
            }
            if !cells.isEmpty {
                let gridContent = matrixContent(cols: cols, rows: rows, cells: cells, hasRowLabels: hasRowLabels)
                if picture || cols <= 6 {
                    gridContent
                } else {
                    ScrollView(.horizontal, showsIndicators: false) { gridContent }
                }
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("plugin-ui-matrix-grid")
    }

    private func matrixContent(cols: Int, rows: Int, cells: [ExtensionCellItem], hasRowLabels: Bool) -> some View {
        Grid(alignment: .center, horizontalSpacing: Theme.Space.sm, verticalSpacing: Theme.Space.sm) {
            if let colLabels = component.colLabels, !colLabels.isEmpty {
                GridRow {
                    if hasRowLabels {
                        Color.clear.frame(width: EditorialV35.matrixRowLabelWidth, height: Theme.Space.xs)
                    }
                    ForEach(0..<cols, id: \.self) { c in
                        let text = c < colLabels.count
                            ? (runtime?.string(colLabels[c]) ?? ExtensionV14Expr.evalString(colLabels[c], model: [:]))
                            : ""
                        Text(text)
                            .font(EditorialV35.matrixHeaderFont)
                            .foregroundStyle(EditorialV35.ink3)
                            .lineLimit(1)
                            .minimumScaleFactor(0.8)
                    }
                }
            }
            ForEach(0..<rows, id: \.self) { r in
                GridRow {
                    if hasRowLabels {
                        let rLabels = component.rowLabels ?? []
                        let label = r < rLabels.count
                            ? (runtime?.string(rLabels[r]) ?? ExtensionV14Expr.evalString(rLabels[r], model: [:]))
                            : ""
                        Text(label)
                            .font(EditorialV35.matrixHeaderFont)
                            .foregroundStyle(EditorialV35.ink3)
                            .lineLimit(1)
                            .frame(width: EditorialV35.matrixRowLabelWidth, alignment: .trailing)
                    }
                    ForEach(0..<cols, id: \.self) { c in
                        let idx = r * cols + c
                        if idx < cells.count {
                            matrixCell(cells[idx], row: r, col: c, rows: rows, cols: cols)
                        } else {
                            Color.clear
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity)
    }

    private func matrixCell(_ cell: ExtensionCellItem, row: Int, col: Int, rows: Int, cols: Int) -> some View {
        let label = runtime?.string(cell.label) ?? ExtensionV14Expr.evalString(cell.label, model: [:])
        let value = runtime?.optionalString(cell.value) ?? ExtensionV14Expr.evalOptionalString(cell.value, model: [:])
        let active = runtime?.bool(cell.active, fallback: false) ?? ExtensionV14Expr.evalBool(cell.active, model: [:], fallback: false)
        let dark = colorScheme == .dark
        let intensity = Self.tileIntensity(label: label, value: value, row: row, col: col, rows: rows, cols: cols)
        let fill = active ? EditorialV35.activeTileWash(intensity: intensity, dark: dark) : EditorialV35.tileIdle

        return VStack(spacing: Theme.Space.xxs) {
            Text(label)
                .font(EditorialV35.matrixLabelFont)
                .foregroundStyle(active ? EditorialV35.ink : EditorialV35.ink3)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
            if let value, !value.isEmpty {
                Text(value)
                    .font(EditorialV35.matrixReadoutFont)
                    .foregroundStyle(active ? EditorialV35.tileReadoutInk : EditorialV35.ink3.opacity(0.72))
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
            }
        }
        .padding(.horizontal, EditorialV35.tilePadH)
        .padding(.vertical, EditorialV35.tilePadV)
        .frame(maxWidth: .infinity)
        .background(fill, in: .rect(cornerRadius: EditorialV35.tileRadius, style: .continuous))
        .accessibilityElement(children: .combine)
    }

    /// Maps either a percentage readout (0..100%) or spatial coordinate into `[0, 1]` so active matrix tiles
    /// breathe subtly across the exact v3.5 Slate-Indigo wash range (`8.5%–14.5%` light / `12%–20%` dark).
    private static func tileIntensity(label: String, value: String?, row: Int, col: Int, rows: Int, cols: Int) -> Double {
        for candidate in [label, value ?? ""] {
            let trimmed = candidate.trimmingCharacters(in: .whitespaces)
            if trimmed.hasSuffix("%"), let pct = Double(trimmed.dropLast().trimmingCharacters(in: .whitespaces)), pct.isFinite {
                return min(max(pct / 100.0, 0), 1)
            }
        }
        let denom = max(1, (rows - 1) + (cols - 1))
        return 1.0 - (Double(row + col) / Double(denom)) * 0.75
    }
}

// MARK: - 3. diagram (SwiftUI Canvas / Path allowlist)

struct ExtensionDiagramView: View {
    var component: ExtensionDiagramComponent
    @Environment(\.extensionV14Runtime) private var runtime
    @Environment(\.colorScheme) private var colorScheme

    private var viewBox: CGRect {
        let vb = component.viewBox
        guard vb.count == 4, vb.allSatisfy(\.isFinite), vb[2] > 0, vb[3] > 0 else {
            return CGRect(x: 0, y: 0, width: 320, height: 120)
        }
        return CGRect(x: vb[0], y: vb[1], width: vb[2], height: vb[3])
    }

    private var aspectRatio: CGFloat {
        Self.resolvedAspectRatio(aspect: component.aspect, viewBox: viewBox)
    }

    /// Pure aspect-ratio resolution shared by the renderer and unit tests. `landscape` is pinned to 4:3
    /// to match the Android renderer; the default branch keeps deriving from the viewBox.
    nonisolated static func resolvedAspectRatio(aspect: String?, viewBox: CGRect) -> CGFloat {
        switch aspect {
        case "square": return 1.0
        case "portrait": return 0.75
        case "landscape": return 4.0 / 3.0
        case "wide": return max(1.6, viewBox.width / max(1, viewBox.height))
        default: return max(0.5, min(6.0, viewBox.width / max(1, viewBox.height)))
        }
    }

    var body: some View {
        let model = runtime?.model ?? [:]
        let vb = viewBox
        let dark = colorScheme == .dark
        Canvas { ctx, size in
            guard size.width > 0, size.height > 0, vb.width > 0, vb.height > 0 else { return }
            let scaleX = size.width / vb.width
            let scaleY = size.height / vb.height
            let uniformScale = min(scaleX, scaleY)
            let offsetX = (size.width - vb.width * uniformScale) / 2 - vb.minX * uniformScale
            let offsetY = (size.height - vb.height * uniformScale) / 2 - vb.minY * uniformScale

            for node in component.nodes.prefix(128) {
                drawNode(
                    node,
                    in: &ctx,
                    model: model,
                    dark: dark,
                    scale: uniformScale,
                    origin: CGPoint(x: offsetX, y: offsetY),
                    parentOpacity: 1.0,
                    depth: 1
                )
            }
        }
        .aspectRatio(aspectRatio, contentMode: .fit)
        .frame(maxWidth: .infinity)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(component.alt)
        .accessibilityIdentifier("plugin-ui-diagram")
    }

    private func evalNum(_ node: JSONValue?, model: [String: JSONValue], default fallback: Double = 0) -> Double {
        ExtensionV14Expr.evalNumber(node, model: model, fallback: fallback) ?? fallback
    }

    private func resolveColor(tone: JSONValue?, color: JSONValue?, model: [String: JSONValue], dark: Bool) -> Color? {
        let evalTone = ExtensionV14Expr.evalTone(tone, model: model)
        let evalColor = ExtensionV14Expr.evalColor(color, model: model)
        return V14Color.diagramColor(tone: evalTone, color: evalColor, dark: dark)
    }

    private func drawNode(
        _ node: ExtensionDiagramNode,
        in ctx: inout GraphicsContext,
        model: [String: JSONValue],
        dark: Bool,
        scale: CGFloat,
        origin: CGPoint,
        parentOpacity: Double,
        depth: Int
    ) {
        guard depth <= 16 else { return }
        let localOpacity = max(0, min(1, evalNum(node.opacity, model: model, default: 1.0)))
        let opacity = parentOpacity * localOpacity
        guard opacity > 0 else { return }

        let fillColor = resolveColor(tone: node.fillTone, color: node.fillColor, model: model, dark: dark)
        let strokeColor = resolveColor(tone: node.strokeTone, color: node.strokeColor, model: model, dark: dark)
        let rawStroke = evalNum(node.strokeWidth, model: model, default: Double(EditorialV35.ridgeTickWidth))
        let strokeWidth = max(EditorialV35.ridgeTickWidth, CGFloat(rawStroke) * min(scale, 1.0))

        func pt(_ x: Double, _ y: Double) -> CGPoint {
            CGPoint(x: origin.x + CGFloat(x) * scale, y: origin.y + CGFloat(y) * scale)
        }

        switch node.kind {
        case ExtensionDiagramNodeKind.rect:
            let x = evalNum(node.x, model: model)
            let y = evalNum(node.y, model: model)
            let w = max(0, evalNum(node.w, model: model))
            let h = max(0, evalNum(node.h, model: model))
            let rx = max(0, evalNum(node.rx, model: model))
            let p0 = pt(x, y)
            let rect = CGRect(x: p0.x, y: p0.y, width: CGFloat(w) * scale, height: CGFloat(h) * scale)
            let corner = CGFloat(rx) * scale
            let path = corner > 0
                ? Path(roundedRect: rect, cornerRadius: min(corner, min(rect.width, rect.height) / 2))
                : Path(rect)
            if let fillColor { ctx.fill(path, with: .color(fillColor.opacity(opacity))) }
            if let strokeColor { ctx.stroke(path, with: .color(strokeColor.opacity(opacity)), lineWidth: strokeWidth) }

        case ExtensionDiagramNodeKind.circle:
            let cx = evalNum(node.x, model: model)
            let cy = evalNum(node.y, model: model)
            let r = max(0, evalNum(node.r, model: model))
            let center = pt(cx, cy)
            let radius = CGFloat(r) * scale
            let rect = CGRect(x: center.x - radius, y: center.y - radius, width: radius * 2, height: radius * 2)
            let path = Path(ellipseIn: rect)
            if let fillColor { ctx.fill(path, with: .color(fillColor.opacity(opacity))) }
            if let strokeColor { ctx.stroke(path, with: .color(strokeColor.opacity(opacity)), lineWidth: strokeWidth) }

        case ExtensionDiagramNodeKind.line:
            let p1 = pt(evalNum(node.x, model: model), evalNum(node.y, model: model))
            let p2 = pt(evalNum(node.x2, model: model), evalNum(node.y2, model: model))
            var path = Path()
            path.move(to: p1)
            path.addLine(to: p2)
            let stroke = strokeColor ?? fillColor ?? EditorialV35.diagramInk3(dark: dark)
            let lineW = rawStroke <= 2.0 ? EditorialV35.ridgeTickWidth : strokeWidth
            ctx.stroke(path, with: .color(stroke.opacity(opacity)), style: StrokeStyle(lineWidth: lineW, lineCap: .round))

        case ExtensionDiagramNodeKind.path:
            if let d = node.d, !d.isEmpty, d.count <= 4096 {
                let rawPath = SVGPathParser.parse(d)
                let transform = CGAffineTransform(translationX: origin.x, y: origin.y).scaledBy(x: scale, y: scale)
                let transformed = rawPath.applying(transform)
                if let fillColor { ctx.fill(transformed, with: .color(fillColor.opacity(opacity))) }
                if let strokeColor {
                    ctx.stroke(transformed, with: .color(strokeColor.opacity(opacity)), style: StrokeStyle(lineWidth: strokeWidth, lineCap: .round, lineJoin: .round))
                }
            }

        case ExtensionDiagramNodeKind.text:
            let textStr = ExtensionV14Expr.evalString(node.text, model: model)
            guard !textStr.isEmpty else { return }
            let pos = pt(evalNum(node.x, model: model), evalNum(node.y, model: model))
            let ink = fillColor ?? strokeColor ?? EditorialV35.diagramInk2(dark: dark)
            let anchor: UnitPoint = switch node.textAnchor {
            case ExtensionDiagramTextAnchor.middle: .center
            case ExtensionDiagramTextAnchor.end: .trailing
            default: .leading
            }
            let resolved = ctx.resolve(Text(textStr).font(EditorialV35.diagramCaptionFont).foregroundStyle(ink.opacity(opacity)))
            ctx.draw(resolved, at: pos, anchor: anchor)

        case ExtensionDiagramNodeKind.group:
            let dx = CGFloat(evalNum(node.x, model: model)) * scale
            let dy = CGFloat(evalNum(node.y, model: model)) * scale
            let childOrigin = CGPoint(x: origin.x + dx, y: origin.y + dy)
            for child in (node.children ?? []).prefix(64) {
                drawNode(child, in: &ctx, model: model, dark: dark, scale: scale, origin: childOrigin, parentOpacity: opacity, depth: depth + 1)
            }

        case .unknown:
            break
        }
    }
}

/// Pure Swift allowlisted SVG path `d` parser (`M/m/L/l/H/h/V/v/C/c/Q/q/A/a/Z/z`) with bounded token count.
/// `A`/`a` arcs use the SVG endpoint-to-center parameterization and are flattened to cubic Bézier segments.
nonisolated enum SVGPathParser {
    /// One cubic Bézier slice of a resolved elliptical arc.
    struct ArcCubicSegment: Sendable {
        let start: CGPoint
        let control1: CGPoint
        let control2: CGPoint
        let end: CGPoint
    }

    /// Endpoint-to-center resolution of an `A`/`a` command (SVG 1.1 F.6).
    struct ResolvedArc: Sendable {
        let center: CGPoint
        let radiusX: CGFloat
        let radiusY: CGFloat
        let segments: [ArcCubicSegment]
    }

    static func parse(_ d: String) -> Path {
        var path = Path()
        var tokens = tokenize(d)
        var i = 0
        var cmd: Character = "M"
        var current = CGPoint.zero
        var start = CGPoint.zero

        func nextNum() -> CGFloat? {
            guard i < tokens.count, let v = Double(tokens[i]), v.isFinite else { return nil }
            i += 1
            return CGFloat(v)
        }

        /// Reads a single `0`/`1` arc flag. Flags may be glued to each other or to the following
        /// coordinate in one token (`01`, `110`), so any leftover characters stay in the token stream.
        func nextFlag() -> Bool? {
            guard i < tokens.count, let first = tokens[i].first, first == "0" || first == "1" else { return nil }
            let remainder = String(tokens[i].dropFirst())
            if remainder.isEmpty {
                i += 1
            } else {
                tokens[i] = remainder
            }
            return first == "1"
        }

        while i < tokens.count {
            let tok = tokens[i]
            if tok.count == 1, let ch = tok.first, ch.isLetter {
                cmd = ch
                i += 1
                if cmd == "Z" || cmd == "z" {
                    path.closeSubpath()
                    current = start
                    continue
                }
            }
            switch cmd {
            case "M", "m":
                guard let x = nextNum(), let y = nextNum() else { return path }
                let target = cmd == "m" ? CGPoint(x: current.x + x, y: current.y + y) : CGPoint(x: x, y: y)
                path.move(to: target)
                current = target
                start = target
                cmd = (cmd == "m") ? "l" : "L"
            case "L", "l":
                guard let x = nextNum(), let y = nextNum() else { return path }
                let target = cmd == "l" ? CGPoint(x: current.x + x, y: current.y + y) : CGPoint(x: x, y: y)
                path.addLine(to: target)
                current = target
            case "H", "h":
                guard let x = nextNum() else { return path }
                let target = CGPoint(x: cmd == "h" ? current.x + x : x, y: current.y)
                path.addLine(to: target)
                current = target
            case "V", "v":
                guard let y = nextNum() else { return path }
                let target = CGPoint(x: current.x, y: cmd == "v" ? current.y + y : y)
                path.addLine(to: target)
                current = target
            case "Q", "q":
                guard let cx = nextNum(), let cy = nextNum(), let x = nextNum(), let y = nextNum() else { return path }
                let ctrl = cmd == "q" ? CGPoint(x: current.x + cx, y: current.y + cy) : CGPoint(x: cx, y: cy)
                let end = cmd == "q" ? CGPoint(x: current.x + x, y: current.y + y) : CGPoint(x: x, y: y)
                path.addQuadCurve(to: end, control: ctrl)
                current = end
            case "C", "c":
                guard let c1x = nextNum(), let c1y = nextNum(),
                      let c2x = nextNum(), let c2y = nextNum(),
                      let x = nextNum(), let y = nextNum() else { return path }
                let c1 = cmd == "c" ? CGPoint(x: current.x + c1x, y: current.y + c1y) : CGPoint(x: c1x, y: c1y)
                let c2 = cmd == "c" ? CGPoint(x: current.x + c2x, y: current.y + c2y) : CGPoint(x: c2x, y: c2y)
                let end = cmd == "c" ? CGPoint(x: current.x + x, y: current.y + y) : CGPoint(x: x, y: y)
                path.addCurve(to: end, control1: c1, control2: c2)
                current = end
            case "A", "a":
                guard let rx = nextNum(), let ry = nextNum(),
                      let xAxisRotation = nextNum(),
                      let largeArc = nextFlag(), let sweep = nextFlag(),
                      let x = nextNum(), let y = nextNum() else { return path }
                let end = cmd == "a" ? CGPoint(x: current.x + x, y: current.y + y) : CGPoint(x: x, y: y)
                let arc = resolveArc(start: current, end: end, rx: rx, ry: ry,
                                    xAxisRotationDegrees: xAxisRotation,
                                    largeArc: largeArc, sweep: sweep)
                for segment in arc.segments {
                    path.addCurve(to: segment.end, control1: segment.control1, control2: segment.control2)
                }
                current = end
            default:
                i += 1
            }
        }
        return path
    }

    /// Standard SVG arc endpoint-to-center parameterization (SVG 1.1 F.6), flattened into cubic
    /// Bézier segments of at most 90° using the kappa approximation. Radii are abs-normalized and
    /// scaled up when the supplied radii cannot reach both endpoints; zero radii become a line.
    static func resolveArc(
        start: CGPoint,
        end: CGPoint,
        rx: CGFloat,
        ry: CGFloat,
        xAxisRotationDegrees: CGFloat,
        largeArc: Bool,
        sweep: Bool
    ) -> ResolvedArc {
        let x1 = Double(start.x), y1 = Double(start.y)
        let x2 = Double(end.x), y2 = Double(end.y)

        // Identical endpoints draw nothing (SVG 1.1 F.6.6).
        guard start != end else {
            return ResolvedArc(center: start, radiusX: 0, radiusY: 0, segments: [])
        }

        var radiusX = abs(Double(rx))
        var radiusY = abs(Double(ry))

        // A zero radius is rendered as a straight line to the endpoint.
        if radiusX == 0 || radiusY == 0 {
            let line = ArcCubicSegment(start: start, control1: start, control2: end, end: end)
            return ResolvedArc(center: CGPoint(x: CGFloat((x1 + x2) / 2), y: CGFloat((y1 + y2) / 2)),
                               radiusX: 0, radiusY: 0, segments: [line])
        }

        let phi = Double(xAxisRotationDegrees) * .pi / 180.0
        let cosPhi = cos(phi), sinPhi = sin(phi)

        // F.6.2: rotate the endpoint midpoint delta into the ellipse's local frame.
        let deltaX = (x1 - x2) / 2.0
        let deltaY = (y1 - y2) / 2.0
        let x1Prime = cosPhi * deltaX + sinPhi * deltaY
        let y1Prime = -sinPhi * deltaX + cosPhi * deltaY

        // F.6.3: normalize radii when they are too small to connect the endpoints.
        let lambda = x1Prime * x1Prime / (radiusX * radiusX) + y1Prime * y1Prime / (radiusY * radiusY)
        if lambda > 1.0 {
            let scale = sqrt(lambda)
            radiusX *= scale
            radiusY *= scale
        }

        // F.6.4: center in the rotated frame.
        let radiusX2 = radiusX * radiusX
        let radiusY2 = radiusY * radiusY
        let numerator = radiusX2 * radiusY2 - radiusX2 * y1Prime * y1Prime - radiusY2 * x1Prime * x1Prime
        let denominator = radiusX2 * y1Prime * y1Prime + radiusY2 * x1Prime * x1Prime
        let coefficient = sqrt(max(0.0, numerator / denominator))
        let centerSign: Double = (largeArc != sweep) ? 1.0 : -1.0
        let centerXPrime = centerSign * coefficient * (radiusX * y1Prime / radiusY)
        let centerYPrime = centerSign * coefficient * (-radiusY * x1Prime / radiusX)

        // F.6.5: rotate the center back into user space.
        let centerX = cosPhi * centerXPrime - sinPhi * centerYPrime + (x1 + x2) / 2.0
        let centerY = sinPhi * centerXPrime + cosPhi * centerYPrime + (y1 + y2) / 2.0

        func signedAngle(_ ux: Double, _ uy: Double, _ vx: Double, _ vy: Double) -> Double {
            let dot = ux * vx + uy * vy
            let magnitude = sqrt(ux * ux + uy * uy) * sqrt(vx * vx + vy * vy)
            let angle = acos(max(-1.0, min(1.0, dot / magnitude)))
            return (ux * vy - uy * vx) < 0 ? -angle : angle
        }

        // F.6.5: start angle and the signed sweep delta between the endpoint radii.
        let startAngle = signedAngle(1.0, 0.0,
                                     (x1Prime - centerXPrime) / radiusX,
                                     (y1Prime - centerYPrime) / radiusY)
        var sweepDelta = signedAngle(
            (x1Prime - centerXPrime) / radiusX,
            (y1Prime - centerYPrime) / radiusY,
            (-x1Prime - centerXPrime) / radiusX,
            (-y1Prime - centerYPrime) / radiusY
        )
        if !sweep, sweepDelta > 0 { sweepDelta -= 2.0 * .pi }
        if sweep, sweepDelta < 0 { sweepDelta += 2.0 * .pi }

        // Keep each cubic slice at or below 90° so the kappa fit stays accurate. The epsilon absorbs
        // last-bit rounding so exact 90°/180°/270° sweeps do not ceil into an extra empty slice.
        let quarterTurn = .pi / 2.0
        let pieceCount = max(1, Int(ceil(abs(sweepDelta) / quarterTurn - 1e-9)))
        let pieceDelta = sweepDelta / Double(pieceCount)

        func ellipsePoint(at angle: Double) -> (x: Double, y: Double) {
            let cosAngle = cos(angle), sinAngle = sin(angle)
            return (centerX + radiusX * cosAngle * cosPhi - radiusY * sinAngle * sinPhi,
                    centerY + radiusX * cosAngle * sinPhi + radiusY * sinAngle * cosPhi)
        }

        func ellipseDerivative(at angle: Double) -> (x: Double, y: Double) {
            let cosAngle = cos(angle), sinAngle = sin(angle)
            return (-radiusX * sinAngle * cosPhi - radiusY * cosAngle * sinPhi,
                    -radiusX * sinAngle * sinPhi + radiusY * cosAngle * cosPhi)
        }

        var segments: [ArcCubicSegment] = []
        segments.reserveCapacity(pieceCount)
        for index in 0..<pieceCount {
            let angle0 = startAngle + pieceDelta * Double(index)
            let angle1 = angle0 + pieceDelta
            let p0 = ellipsePoint(at: angle0)
            let p3 = ellipsePoint(at: angle1)
            let d0 = ellipseDerivative(at: angle0)
            let d1 = ellipseDerivative(at: angle1)
            let kappa = (4.0 / 3.0) * tan(pieceDelta / 4.0)
            segments.append(ArcCubicSegment(
                start: CGPoint(x: CGFloat(p0.x), y: CGFloat(p0.y)),
                control1: CGPoint(x: CGFloat(p0.x + kappa * d0.x), y: CGFloat(p0.y + kappa * d0.y)),
                control2: CGPoint(x: CGFloat(p3.x - kappa * d1.x), y: CGFloat(p3.y - kappa * d1.y)),
                end: CGPoint(x: CGFloat(p3.x), y: CGFloat(p3.y))
            ))
        }

        // Pin the outer endpoints to the exact path points for seam-free joins.
        if !segments.isEmpty {
            segments[0] = ArcCubicSegment(start: start,
                                         control1: segments[0].control1,
                                         control2: segments[0].control2,
                                         end: segments[0].end)
            let lastIndex = segments.count - 1
            segments[lastIndex] = ArcCubicSegment(start: segments[lastIndex].start,
                                                 control1: segments[lastIndex].control1,
                                                 control2: segments[lastIndex].control2,
                                                 end: end)
        }

        return ResolvedArc(center: CGPoint(x: CGFloat(centerX), y: CGFloat(centerY)),
                           radiusX: CGFloat(radiusX), radiusY: CGFloat(radiusY),
                           segments: segments)
    }

    private static func tokenize(_ s: String) -> [String] {
        var out: [String] = []
        var buf = ""
        for ch in s {
            if ch.isLetter && ch != "e" && ch != "E" {
                if !buf.isEmpty { out.append(buf); buf = "" }
                out.append(String(ch))
            } else if ch == "," || ch.isWhitespace {
                if !buf.isEmpty { out.append(buf); buf = "" }
            } else if ch == "-" && !buf.isEmpty && buf.last != "e" && buf.last != "E" {
                out.append(buf)
                buf = "-"
            } else {
                buf.append(ch)
            }
            if out.count >= 1024 { break }
        }
        if !buf.isEmpty { out.append(buf) }
        return out
    }
}

// MARK: - 4. formula (frameless editorial typography — zero wrapper box, zero candy pills)

struct ExtensionFormulaView: View {
    var component: ExtensionFormulaComponent
    @Environment(\.extensionV14Runtime) private var runtime
    @Environment(\.extensionItemLocation) private var location

    private var titleText: String? {
        runtime?.boundOptionalString(literal: component.title, componentKey: component.key, location: location, field: "title")
            ?? component.title
    }

    private var captionText: String? {
        runtime?.boundOptionalString(literal: component.caption, componentKey: component.key, location: location, field: "caption")
            ?? component.caption
    }

    var body: some View {
        let terms = Array(component.terms.prefix(32))
        let splitIdx = Self.resultSplitIndex(in: terms)

        VStack(alignment: .leading, spacing: Theme.Space.m) {
            if let title = titleText, !title.isEmpty {
                Text(title)
                    .font(EditorialV35.metricLabelFont)
                    .foregroundStyle(EditorialV35.ink3)
            }

            ViewThatFits(in: .horizontal) {
                HStack(alignment: .center, spacing: Theme.Space.s) {
                    ForEach(Array(terms.enumerated()), id: \.offset) { idx, term in
                        FormulaTermView(term: term, depth: 1, role: .topLevel, isResult: idx == terms.count - 1 && terms.count >= 3)
                    }
                }
                .fixedSize(horizontal: true, vertical: false)

                if let splitIdx {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        HStack(alignment: .center, spacing: Theme.Space.s) {
                            ForEach(0..<splitIdx, id: \.self) { idx in
                                FormulaTermView(term: terms[idx], depth: 1, role: .topLevel, isResult: false)
                            }
                        }
                        HStack(alignment: .center, spacing: Theme.Space.s) {
                            ForEach(splitIdx..<terms.count, id: \.self) { idx in
                                FormulaTermView(term: terms[idx], depth: 1, role: .topLevel, isResult: idx == terms.count - 1)
                            }
                        }
                    }
                } else {
                    FlowLayoutRow(spacing: Theme.Space.s) {
                        ForEach(Array(terms.enumerated()), id: \.offset) { idx, term in
                            FormulaTermView(term: term, depth: 1, role: .topLevel, isResult: idx == terms.count - 1 && terms.count >= 3)
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            if let caption = captionText, !caption.isEmpty {
                Text(caption)
                    .font(Theme.Font.label)
                    .foregroundStyle(EditorialV35.ink3)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("plugin-ui-formula")
    }

    /// Finds the final `= <result>` operator index so a long formula wraps cleanly onto two lines on narrow phones.
    private static func resultSplitIndex(in terms: [ExtensionFormulaTerm]) -> Int? {
        guard terms.count >= 4 else { return nil }
        let idx = terms.count - 2
        if terms[idx].kind == ExtensionFormulaTermKind.op {
            return idx
        }
        return nil
    }
}

private struct FormulaTermView: View {
    var term: ExtensionFormulaTerm
    var depth: Int
    var role: FormulaTermRole
    var isResult: Bool
    @Environment(\.extensionV14Runtime) private var runtime
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        if depth <= 8 {
            switch term.kind {
            case ExtensionFormulaTermKind.fraction:
                VStack(spacing: Theme.Space.xs) {
                    HStack(spacing: Theme.Space.xs) {
                        ForEach(Array((term.num ?? []).prefix(16).enumerated()), id: \.offset) { _, t in
                            FormulaTermView(term: t, depth: depth + 1, role: .numerator, isResult: false)
                        }
                    }
                    .padding(.horizontal, Theme.Space.xs)
                    Rectangle()
                        .fill(EditorialV35.fractionLine)
                        .frame(height: Theme.Size.line)
                    HStack(spacing: Theme.Space.xs) {
                        ForEach(Array((term.den ?? []).prefix(16).enumerated()), id: \.offset) { _, t in
                            FormulaTermView(term: t, depth: depth + 1, role: .denominator, isResult: false)
                        }
                    }
                    .padding(.horizontal, Theme.Space.xs)
                }
                .fixedSize(horizontal: true, vertical: false)

            case ExtensionFormulaTermKind.group:
                HStack(spacing: Theme.Space.xs) {
                    ForEach(Array((term.children ?? []).prefix(16).enumerated()), id: \.offset) { _, t in
                        FormulaTermView(term: t, depth: depth + 1, role: role, isResult: false)
                    }
                }

            case ExtensionFormulaTermKind.value:
                let text = runtime?.string(term.text) ?? ExtensionV14Expr.evalString(term.text, model: [:])
                let tone = runtime?.tone(term.tone) ?? ExtensionV14Expr.evalTone(term.tone, model: [:])
                let color = runtime?.color(term.color) ?? ExtensionV14Expr.evalColor(term.color, model: [:])
                let ink = V14Color.formulaInk(tone: tone, color: color, role: role)
                if isResult {
                    Text(text)
                        .font(EditorialV35.formulaResultFont)
                        .foregroundStyle(ink)
                        .padding(.horizontal, EditorialV35.resultPadH)
                        .padding(.vertical, EditorialV35.resultPadV)
                        .background(
                            EditorialV35.formulaResultWash(tone: tone, dark: colorScheme == .dark),
                            in: .rect(cornerRadius: EditorialV35.resultPillRadius, style: .continuous)
                        )
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                } else if role == .denominator, let split = Self.splitAdditiveKV(text) {
                    // Calm neutral constant + Warm Ochre-Sand KV term without any pill box.
                    HStack(spacing: Theme.Space.flush) {
                        Text(split.leading)
                            .font(EditorialV35.formulaValueFont)
                            .foregroundStyle(EditorialV35.ink2)
                        Text(" + ")
                            .font(EditorialV35.formulaValueFont)
                            .foregroundStyle(EditorialV35.ink3)
                        Text(split.trailing)
                            .font(EditorialV35.formulaValueFont)
                            .foregroundStyle(EditorialV35.formulaDenominatorInk)
                    }
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                } else {
                    Text(text)
                        .font(EditorialV35.formulaValueFont)
                        .foregroundStyle(ink)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                }

            case ExtensionFormulaTermKind.op:
                let text = runtime?.string(term.text) ?? ExtensionV14Expr.evalString(term.text, model: [:])
                Text(text)
                    .font(EditorialV35.formulaOpFont)
                    .foregroundStyle(EditorialV35.ink3)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)

            case .symbol, .unknown:
                let text = runtime?.string(term.text) ?? ExtensionV14Expr.evalString(term.text, model: [:])
                let sub = runtime?.optionalString(term.sub) ?? ExtensionV14Expr.evalOptionalString(term.sub, model: [:])
                let sup = runtime?.optionalString(term.sup) ?? ExtensionV14Expr.evalOptionalString(term.sup, model: [:])
                HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xxs) {
                    Text(text)
                        .font(EditorialV35.formulaSymbolFont)
                        .foregroundStyle(EditorialV35.ink)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                    if sub != nil || sup != nil {
                        VStack(alignment: .leading, spacing: Theme.Space.flush) {
                            if let sup { Text(sup).font(Theme.Font.label).foregroundStyle(EditorialV35.ink3).lineLimit(1) }
                            if let sub { Text(sub).font(Theme.Font.label).foregroundStyle(EditorialV35.ink3).lineLimit(1) }
                        }
                    }
                }
            }
        }
    }

    private static func splitAdditiveKV(_ text: String) -> (leading: String, trailing: String)? {
        guard let range = text.range(of: " + ") else { return nil }
        let leading = String(text[..<range.lowerBound])
        let trailing = String(text[range.upperBound...])
        guard !leading.isEmpty, !trailing.isEmpty else { return nil }
        return (leading, trailing)
    }
}

// MARK: - 5. control_bar (matte-ink segmented pills & borderless Slate-Indigo slider)

struct ExtensionControlBarView: View {
    var component: ExtensionControlBarComponent
    @Environment(\.extensionV14Runtime) private var runtime
    @Environment(\.extensionPicture) private var picture
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            if component.kind == ExtensionControlBarKind.slider {
                sliderControl
            } else {
                pillsControl
            }
        }
        .accessibilityIdentifier("plugin-ui-control-bar-\(component.bind)")
    }

    private var pillsControl: some View {
        let options = Array((component.options ?? []).prefix(8))
        let current = runtime?.model[component.bind]
        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            if let label = component.label, !label.isEmpty {
                Text(label)
                    .font(EditorialV35.metricLabelFont)
                    .foregroundStyle(EditorialV35.ink3)
            }
            HStack(spacing: Theme.Space.xxs) {
                ForEach(Array(options.enumerated()), id: \.offset) { idx, opt in
                    let isSelected = current.map { ExtensionV14Expr.exprEqual($0, opt.value) } ?? (idx == 0)
                    if picture || runtime == nil || runtime?.readOnly == true {
                        pillLabel(opt.label, selected: isSelected)
                    } else {
                        Button {
                            withAnimation(reduceMotion ? nil : Theme.Motion.state) {
                                _ = runtime?.setValue(opt.value, forKey: component.bind)
                            }
                            Haptics.selection()
                        } label: {
                            pillLabel(opt.label, selected: isSelected)
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(isSelected ? .isSelected : [])
                        .accessibilityIdentifier("control-bar-pill-\(component.bind)-\(ExtensionV14Expr.exprString(opt.value))")
                    }
                }
            }
            .padding(EditorialV35.groovePadding)
            .frame(maxWidth: .infinity)
            .background(EditorialV35.inset, in: .capsule)
        }
    }

    private func pillLabel(_ title: String, selected: Bool) -> some View {
        Text(title)
            .font((selected ? Theme.Font.captionStrong : Theme.Font.captionMedium).monospacedDigit())
            .foregroundStyle(selected ? EditorialV35.inkInverse : EditorialV35.ink2)
            .lineLimit(1)
            .minimumScaleFactor(0.8)
            .padding(.horizontal, EditorialV35.pillPadH)
            .padding(.vertical, EditorialV35.pillPadV)
            .frame(maxWidth: .infinity)
            .background(selected ? EditorialV35.ink : Color.clear, in: .capsule)
    }

    private var sliderControl: some View {
        let lo = component.min ?? 0
        let hi = max(lo + 0.0001, component.max ?? 100)
        let step = (component.step ?? 1) > 0 ? (component.step ?? 1) : 1
        let current = runtime?.model[component.bind].flatMap(ExtensionV14Expr.toNumber) ?? lo
        let clamped = min(max(current, lo), hi)
        let ratio = min(max((clamped - lo) / (hi - lo), 0), 1)
        let valueStr = ExtensionV14Expr.exprString(ExtensionV14Expr.finiteJSON(clamped))
        let unitStr = component.unit?.trimmingCharacters(in: .whitespaces) ?? ""
        let loStr = ExtensionV14Expr.exprString(ExtensionV14Expr.finiteJSON(lo)) + (unitStr.isEmpty ? "" : " \(unitStr)")
        let hiStr = ExtensionV14Expr.exprString(ExtensionV14Expr.finiteJSON(hi)) + (unitStr.isEmpty ? "" : " \(unitStr)")
        let interactive = !picture && runtime != nil && runtime?.readOnly != true

        return VStack(alignment: .leading, spacing: Theme.Space.sm) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                if let label = component.label, !label.isEmpty {
                    Text(label)
                        .font(EditorialV35.metricLabelFont)
                        .foregroundStyle(EditorialV35.ink2)
                        .lineLimit(1)
                }
                Spacer(minLength: Theme.Space.s)
                HStack(alignment: .firstTextBaseline, spacing: unitStr == "%" ? Theme.Space.xxs : Theme.Space.xs) {
                    Text(valueStr)
                        .font(EditorialV35.formulaResultFont)
                        .foregroundStyle(EditorialV35.ink)
                        .lineLimit(1)
                    if !unitStr.isEmpty {
                        Text(unitStr)
                            .font(EditorialV35.metricUnitFont)
                            .foregroundStyle(EditorialV35.ink3)
                            .lineLimit(1)
                    }
                }
            }

            EditorialFlatSliderTrack(
                ratio: ratio,
                interactive: interactive,
                onRatioChange: { nextRatio in
                    let raw = lo + nextRatio * (hi - lo)
                    let snapped = min(max(lo + ((raw - lo) / step).rounded() * step, lo), hi)
                    if abs(snapped - clamped) >= 0.0001 {
                        _ = runtime?.setValue(ExtensionV14Expr.finiteJSON(snapped), forKey: component.bind)
                        Haptics.selection()
                    }
                }
            )
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(component.label ?? component.bind)
            .accessibilityValue(unitStr.isEmpty ? valueStr : "\(valueStr) \(unitStr)")
            .accessibilityAdjustableAction { direction in
                guard interactive else { return }
                let delta = direction == .increment ? step : -step
                let next = min(max(clamped + delta, lo), hi)
                _ = runtime?.setValue(ExtensionV14Expr.finiteJSON(next), forKey: component.bind)
            }
            .accessibilityIdentifier("control-bar-slider-\(component.bind)")

            HStack {
                Text(loStr)
                    .font(EditorialV35.matrixHeaderFont)
                    .foregroundStyle(EditorialV35.ink3)
                Spacer(minLength: Theme.Space.s)
                Text(hiStr)
                    .font(EditorialV35.matrixHeaderFont)
                    .foregroundStyle(EditorialV35.ink3)
            }
        }
    }
}

/// Custom engineered borderless flat range slider: `3.5pt` neutral track, Muted Slate-Indigo active fill & `14pt` flat
/// thumb with card-colored gap ring (zero drop shadow).
private struct EditorialFlatSliderTrack: View {
    var ratio: Double
    var interactive: Bool
    var onRatioChange: (Double) -> Void

    var body: some View {
        GeometryReader { geo in
            let thumb = EditorialV35.sliderThumbSize
            let trackWidth = max(1, geo.size.width - thumb)
            let clamped = min(max(ratio, 0), 1)
            let thumbCenter = thumb / 2 + CGFloat(clamped) * trackWidth

            ZStack(alignment: .leading) {
                Capsule()
                    .fill(EditorialV35.sliderTrack)
                    .frame(height: EditorialV35.sliderTrackHeight)
                Capsule()
                    .fill(EditorialV35.slateIndigo)
                    .frame(width: max(EditorialV35.sliderTrackHeight, thumbCenter), height: EditorialV35.sliderTrackHeight)
                Circle()
                    .fill(EditorialV35.slateIndigo)
                    .frame(width: thumb, height: thumb)
                    .overlay(
                        Circle()
                            .stroke(EditorialV35.card, lineWidth: EditorialV35.sliderThumbRing)
                    )
                    .offset(x: thumbCenter - thumb / 2)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
            .contentShape(.rect)
            .gesture(
                DragGesture(minimumDistance: 0)
                    .onChanged { value in
                        guard interactive else { return }
                        let next = Double((value.location.x - thumb / 2) / trackWidth)
                        onRatioChange(min(max(next, 0), 1))
                    }
            )
        }
        .frame(height: EditorialV35.sliderTouchHeight)
    }
}

// MARK: - DEBUG Demo Sheet (v3.5 Borderless Flat + 90/8/2 Semantic Palette Showcase)

#if DEBUG
struct IntelligentChatUIV14DemoSheet: View {
    var matrixFirst: Bool = false
    @State private var decodeModel: AssistantViewModel? = nil
    @State private var matrixRuntime: ExtensionV14Runtime? = nil
    @State private var repliedText: String?

    var body: some View {
        VStack(alignment: .leading, spacing: EditorialV35.sectionGap) {
            if matrixFirst {
                matrixCard
                decodeCard
            } else {
                decodeCard
                matrixCard
            }

            if let repliedText {
                Text(repliedText)
                    .font(Theme.Font.caption)
                    .foregroundStyle(EditorialV35.botanicalSage)
            }
        }
        .padding(Theme.Space.page)
        .task {
            if decodeModel == nil { decodeModel = Self.makeDecodeModel() }
            if matrixRuntime == nil { matrixRuntime = ExtensionV14Runtime(view: Self.sampleMatrixView) }
        }
    }

    @ViewBuilder
    private var decodeCard: some View {
        // 1. UI v14 RFC 4.4 LLM Decode Card (pills + stat_grid + frameless formula + dual-tone cell_strip + roofline diagram)
        if let decodeModel {
            VStack(alignment: .leading, spacing: EditorialV35.sectionGap) {
                if let title = decodeModel.view.title {
                    Text(title)
                        .font(EditorialV35.cardTitleFont)
                        .foregroundStyle(EditorialV35.ink)
                        .accessibilityAddTraits(.isHeader)
                }
                ExtensionViewStack(view: decodeModel.view, model: decodeModel, cards: false, titles: true, link: .constant(nil))
                    .environment(\.pluginUICompact, true)
                    .environment(\.extensionV14Runtime, decodeModel.v14Runtime)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .editorialCard()
            .accessibilityIdentifier("demo-v14-decode-card")
        }
    }

    @ViewBuilder
    private var matrixCard: some View {
        // 2. UI v14 SIMD & Matrix Tiling (Slate-Indigo slider + 9 / 16 & 288 B metrics + borderless 4x4 heatmap matrix)
        if let matrixRuntime {
            VStack(alignment: .leading, spacing: EditorialV35.sectionGap) {
                Text("SIMD & Matrix Tiling · 4×4 Tile") // i18n-ignore
                    .font(EditorialV35.cardTitleFont)
                    .foregroundStyle(EditorialV35.ink)
                ExtensionViewStack(view: Self.sampleMatrixView, model: nil, cards: false, titles: true, link: .constant(nil))
                    .environment(\.pluginUICompact, true)
                    .environment(\.extensionV14Runtime, matrixRuntime)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .editorialCard()
            .accessibilityIdentifier("demo-v14-matrix-card")
        }
    }

    private static func makeDecodeModel() -> AssistantViewModel {
        let decoded = ExtensionV14Bindings.decodeView(from: Data(rfc44LLMDecodeJSON.utf8))
        let view = decoded?.view ?? ExtensionView(title: "LLM Decode Simulator", sections: [], fallback: "Fallback")
        return AssistantViewModel(
            key: "demo/decode",
            scope: AssistantViewScope(group: "demo", conversation: "demo"),
            view: view,
            version: 1,
            complete: true,
            registered: true,
            deps: .init(send: { sub in
                ExtensionViewAction(key: sub.key, action: sub.action, values: sub.values, clientMsgId: sub.clientMsgID, status: "sent", version: sub.version)
            })
        )
    }

    // i18n-ignore
    private static let sampleMatrixView: ExtensionView = {
        var tileEntries: [String] = []
        for r in 0..<4 {
            for c in 0..<4 {
                tileEntries.append("""
                { "label": "T\(r),\(c)", "value": "32 B", "active": { "$expr": ["and", ["lt", \(r), ["get", "tile_dim"]], ["lt", \(c), ["get", "tile_dim"]]] } }
                """)
            }
        }
        let json = """
        {
          "title": "SIMD & Matrix Tiling",
          "fallback": "4x4 tile coverage matrix: 3x3 active = 9 / 16 tiles, 288 B.",
          "model": { "tile_dim": 3 },
          "sections": [
            {
              "key": "controls",
              "items": [
                {
                  "type": "control_bar",
                  "key": "tile-dim",
                  "kind": "slider",
                  "label": "Active Tile Window",
                  "bind": "tile_dim",
                  "min": 1,
                  "max": 4,
                  "step": 1,
                  "unit": "× N"
                },
                {
                  "type": "stat_grid",
                  "key": "tile-stats",
                  "stats": [
                    {
                      "label": "Active Tiles",
                      "value": { "$expr": ["fmt", "{0} / 16", ["mul", ["get", "tile_dim"], ["get", "tile_dim"]]] },
                      "detail": "SIMD lane coverage",
                      "tone": "positive"
                    },
                    {
                      "label": "SRAM Footprint",
                      "value": { "$expr": ["fmt", "{0} B", ["mul", ["mul", ["get", "tile_dim"], ["get", "tile_dim"]], 32]] },
                      "detail": "32 B per tile"
                    }
                  ]
                },
                {
                  "type": "matrix_grid",
                  "key": "tile-grid",
                  "title": "Register Tile Utilization",
                  "columns": 4,
                  "row_labels": ["R0", "R1", "R2", "R3"],
                  "col_labels": ["C0", "C1", "C2", "C3"],
                  "cells": [\(tileEntries.joined(separator: ","))]
                }
              ]
            }
          ]
        }
        """
        return ExtensionV14Bindings.decodeView(from: Data(json.utf8))?.view ?? ExtensionView(sections: [], fallback: "Matrix")
    }()

    // i18n-ignore
    private static let rfc44LLMDecodeJSON = """
    {
      "title": "LLM Decode Bottleneck · 7B BF16 on A100",
      "display_mode": "inline",
      "fallback": "7B BF16 decode on A100 (ridge 156 FLOP/B): B=32 is 30.87 FLOP/B (Memory-Bound); B=256 is 198.05 FLOP/B (Compute-Bound).",
      "model": {
        "batch": 256,
        "weights_gb": 14,
        "kv_gb_per_seq": 0.016,
        "flops_per_tok_g": 14,
        "peak_tflops": 312,
        "mem_bw_tbs": 2.0,
        "ridge_point": 156
      },
      "sections": [
        {
          "key": "controls",
          "items": [
            {
              "type": "control_bar",
              "key": "batch-picker",
              "kind": "pills",
              "label": "Batch Size",
              "bind": "batch",
              "options": [
                { "label": "B = 1", "value": 1 },
                { "label": "B = 32", "value": 32 },
                { "label": "B = 128", "value": 128 },
                { "label": "B = 256", "value": 256 }
              ]
            }
          ]
        },
        {
          "key": "metrics",
          "items": [
            {
              "type": "stat_grid",
              "key": "decode-stats",
              "stats": [
                {
                  "label": "Arithmetic Intensity",
                  "value": { "$expr": ["fmt", "{0} FLOP/B", ["fixed", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], 2]] },
                  "detail": { "$expr": ["if", ["gte", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], ["get", "ridge_point"]], "Compute-Bound", "Memory-Bound"] },
                  "tone": { "$expr": ["if", ["gte", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], ["get", "ridge_point"]], "positive", "caution"] }
                },
                {
                  "label": "Compute Util",
                  "value": { "$expr": ["percent", ["clamp", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["mul", ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]], ["get", "ridge_point"]]], 0, 1], 1] },
                  "detail": "vs 312 TFLOPS"
                },
                {
                  "label": "Throughput",
                  "value": { "$expr": ["fmt", "{0} tok/s", ["fixed", ["div", ["mul", ["get", "batch"], 1000], ["max", ["div", ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]], ["get", "mem_bw_tbs"]], ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["get", "peak_tflops"]]]], 0]] },
                  "detail": "max(HBM, ALU)"
                }
              ]
            }
          ]
        },
        {
          "key": "visuals",
          "items": [
            {
              "type": "formula",
              "key": "ai-formula",
              "title": "Live Arithmetic Intensity",
              "terms": [
                { "kind": "symbol", "text": "AI" },
                { "kind": "op", "text": "=" },
                {
                  "kind": "fraction",
                  "num": [{ "kind": "value", "text": { "$expr": ["fmt", "{0} × 14 GF", ["get", "batch"]] }, "color": "blue" }],
                  "den": [{ "kind": "value", "text": { "$expr": ["fmt", "14 GB + {0} GB KV", ["fixed", ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]], 2]] }, "color": "amber" }]
                },
                { "kind": "op", "text": "=" },
                {
                  "kind": "value",
                  "text": { "$expr": ["fmt", "{0} FLOP/B", ["fixed", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], 2]] },
                  "tone": { "$expr": ["if", ["gte", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], ["get", "ridge_point"]], "positive", "caution"] }
                }
              ]
            },
            {
              "type": "cell_strip",
              "key": "traffic-split",
              "title": "HBM Traffic Split",
              "cells": [
                {
                  "id": "weights",
                  "label": "Weights (14 GB)",
                  "value": { "$expr": ["percent", ["div", ["get", "weights_gb"], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], 1] },
                  "color": "blue",
                  "active": true,
                  "width_ratio": { "$expr": ["div", ["get", "weights_gb"], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]] }
                },
                {
                  "id": "kv",
                  "label": "KV Cache",
                  "value": { "$expr": ["fmt", "{0} GB", ["fixed", ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]], 2]] },
                  "color": "amber",
                  "active": true,
                  "width_ratio": { "$expr": ["div", ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]] }
                }
              ]
            },
            {
              "type": "diagram",
              "key": "roofline-bar",
              "alt": "Roofline arithmetic intensity position relative to A100 156 FLOP/B ridge",
              "view_box": [0, 0, 340, 62],
              "aspect": "wide",
              "nodes": [
                { "kind": "rect", "x": 4, "y": 26, "w": 332, "h": 7, "rx": 3.5, "fill_color": "gray", "opacity": 0.16 },
                {
                  "kind": "rect",
                  "x": 4,
                  "y": 26,
                  "w": { "$expr": ["mul", 332, ["clamp", ["div", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], 220], 0.02, 1]] },
                  "h": 7,
                  "rx": 3.5,
                  "fill_tone": { "$expr": ["if", ["gte", ["div", ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]], ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]]], ["get", "ridge_point"]], "positive", "caution"] }
                },
                { "kind": "text", "x": 239, "y": 11, "text": "Ridge 156", "text_anchor": "middle", "fill_color": "red" },
                { "kind": "line", "x": 239, "y": 19, "x2": 239, "y2": 39, "stroke_color": "red", "stroke_width": 1.5 },
                { "kind": "text", "x": 4, "y": 53, "text": "0", "text_anchor": "start", "fill_color": "gray" },
                { "kind": "text", "x": 122, "y": 53, "text": "78", "text_anchor": "middle", "fill_color": "gray" },
                { "kind": "text", "x": 239, "y": 53, "text": "156", "text_anchor": "middle", "fill_color": "gray" },
                { "kind": "text", "x": 336, "y": 53, "text": "220 FLOP/B", "text_anchor": "end", "fill_color": "gray" }
              ]
            }
          ]
        },
        {
          "key": "actions",
          "items": [
            {
              "type": "button",
              "key": "apply-batch",
              "title": "Analyze VRAM & Latency",
              "action": {
                "id": "ask_selected_batch",
                "reply": "Analyze VRAM ceiling and latency breakdown for the selected Batch Size",
                "values": {
                  "selected_batch": { "$expr": ["fmt", "{0}", ["get", "batch"]] }
                }
              }
            }
          ]
        }
      ]
    }
    """
}
#endif
