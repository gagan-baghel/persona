import CoreGraphics

/// The 「+」 panel's (`AttachSheet`) sizes that depend on the screen: its tab bar's width and the grid's cell.
nonisolated enum AttachLayout {
    static func barWidth(width: CGFloat) -> CGFloat {
        min(Theme.Attach.barWidth, max(0, width - Theme.Attach.barInset * 2))
    }

    /// The grid's cell side: `columns` across `width`, `Theme.Attach.gridSpacing` apart, rounded down to the pixel of a
    /// screen `scale` times the point. Every cell, the camera's too, is this square.
    static func cell(width: CGFloat, columns: Int = Theme.Attach.columns, scale: CGFloat = 3) -> CGFloat {
        let side = (width - Theme.Attach.gridSpacing * CGFloat(columns - 1)) / CGFloat(columns)
        return (side * scale).rounded(.down) / scale
    }
}
