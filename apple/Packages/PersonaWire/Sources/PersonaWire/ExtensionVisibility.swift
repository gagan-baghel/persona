/// Visibility is a literal boolean or a boolean expression over the view's current model.
public nonisolated enum ExtensionVisibility {
    public static func shows(_ visible: ExtensionBindableBoolean?, model: [String: JSONValue]) -> Bool {
        guard let visible,
              case .bool(let value)? = try? ExtensionV14Expr.evaluate(visible, model: model) else { return true }
        return value
    }
}

public nonisolated extension ExtensionComponent {
    var visibility: ExtensionBindableBoolean? {
        switch self {
        case .text(let c): c.visible
        case .metric(let c): c.visible
        case .progress(let c): c.visible
        case .row(let c): c.visible
        case .button(let c): c.visible
        case .link(let c): c.visible
        case .field(let c): c.visible
        case .divider(let c): c.visible
        case .chart(let c): c.visible
        case .statGrid(let c): c.visible
        case .segmented(let c): c.visible
        case .markdown(let c): c.visible
        case .table(let c): c.visible
        case .empty(let c): c.visible
        case .loading(let c): c.visible
        case .html(let c): c.visible
        case .header(let c): c.visible
        case .breadcrumb(let c): c.visible
        case .fileTree(let c): c.visible
        case .code(let c): c.visible
        case .diff(let c): c.visible
        case .commentThread(let c): c.visible
        case .composer(let c): c.visible
        case .image(let c): c.visible
        case .grid(let c): c.visible
        case .carousel(let c): c.visible
        case .graph(let c): c.visible
        case .scene(let c): c.visible
        case .map(let c): c.visible
        case .cellStrip(let c): c.visible
        case .matrixGrid(let c): c.visible
        case .diagram(let c): c.visible
        case .formula(let c): c.visible
        case .controlBar(let c): c.visible
        case .unknown: nil
        }
    }
}
