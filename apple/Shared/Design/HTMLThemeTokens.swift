import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// User-configurable visual density preference for assistant smart UI cards (`visual_answers_density`).
nonisolated enum VisualAnswersDensity: String, CaseIterable, Codable, Hashable, Sendable {
    /// Default: show interactive native cards and visualizations as appropriate.
    case auto
    /// Compact: collapse complex visuals behind a concise headline + expand trigger.
    case compact
    /// Text-only: render plain-text `fallback` summaries instead of rich cards.
    case textOnly = "text_only"

    static func parse(_ raw: String?) -> VisualAnswersDensity {
        guard let raw, !raw.isEmpty else { return .auto }
        return VisualAnswersDensity(rawValue: raw) ?? .auto
    }
}

/// Canonical v3.5 Editorial Borderless Seamless Flat + 90/8/2 Semantic Color design tokens
/// shared across native UI v14 SwiftUI renderers, Seamless Tier-1 HTML cards, and ShareCard exports.
///
/// Palette budget:
/// - 90% borderless neutral surfaces (`page`, `card`, `inset`, `ink`, `ink2`, `ink3`) — zero outer/inner strokes.
/// - 8% harmonized semantic accents (Muted Slate-Indigo, Warm Ochre-Sand, Muted Botanical Teal-Sage, Muted Iris).
/// - 2% threshold accent (Muted Terracotta for the 1.5pt Roofline ridge tick & plain caption).
nonisolated enum EditorialV35 {
    // MARK: - 90% Borderless Neutral Surfaces

    static let page = Color(light: 0xFFFFFF, dark: 0x0F0F11)
    static let card = Color(light: 0xF6F6F4, dark: 0x18181B)
    static let inset = Color(light: 0xECECE8, dark: 0x222226)
    static let hover = Color(light: 0xE5E5E0, dark: 0x2A2A2F)
    static let ink = Color(light: 0x18181B, dark: 0xF0F0F2)
    static let inkInverse = Color(light: 0xFFFFFF, dark: 0x111113)
    static let ink2 = Color(light: 0x6E6E75, dark: 0xA1A1AA)
    static let ink3 = Color(light: 0x9A9AA2, dark: 0x6C6C74)

    static let sliderTrack = dynamicRGBA(light: (24, 24, 27, 0.09), dark: (255, 255, 255, 0.12))
    static let barTrack = dynamicRGBA(light: (24, 24, 27, 0.06), dark: (255, 255, 255, 0.08))
    static let fractionLine = dynamicRGBA(light: (24, 24, 27, 0.22), dark: (255, 255, 255, 0.22))
    static let tileIdle = dynamicRGBA(light: (24, 24, 27, 0.03), dark: (255, 255, 255, 0.035))

    // MARK: - 8% Harmonized Semantic Palette + 2% Threshold Tick

    /// Muted Slate-Indigo: slider fill & thumb, primary proportional bar segment, active matrix wash.
    static let slateIndigo = Color(light: 0x3B6399, dark: 0x729AD1)
    /// Muted Slate-Indigo formula numerator ink.
    static let formulaNumeratorInk = Color(light: 0x33578A, dark: 0x84A8DC)
    /// Muted Slate-Indigo active matrix tile byte/value readout ink.
    static let tileReadoutInk = Color(light: 0x355786, dark: 0x98B8E3)

    /// Warm Ochre-Sand: secondary proportional bar segment (KV Cache), caution dot.
    static let ochreSand = Color(light: 0xC98A55, dark: 0xD89F6E)
    /// Warm Ochre-Sand formula denominator KV ink.
    static let formulaDenominatorInk = Color(light: 0x9F6634, dark: 0xE2B287)

    /// Muted Botanical Teal-Sage: healthy status dot, Roofline fill bar.
    static let botanicalSage = Color(light: 0x397867, dark: 0x5DA590)
    /// Muted Botanical Teal-Sage formula result ink.
    static let formulaResultInk = Color(light: 0x2D6455, dark: 0x7AC0AB)

    /// Muted Terracotta: 1.5pt vertical Roofline ridge tick & plain caption (no pink pill), danger dot.
    static let terracotta = Color(light: 0xBF6550, dark: 0xDC8671)

    /// Muted Iris: `--p-ai` AI role token.
    static let iris = Color(light: 0x6D62A6, dark: 0x9C92D4)

    // MARK: - Borderless Tonal Washes (zero stroke)

    /// Borderless active matrix tile wash: 8.5%–14.5% in light mode, 12%–20% in dark mode.
    static func activeTileWashAlpha(intensity: Double, dark: Bool) -> Double {
        let clamped = min(max(intensity, 0), 1)
        return dark ? (0.12 + clamped * 0.08) : (0.085 + clamped * 0.06)
    }

    static func activeTileWash(intensity: Double, dark: Bool) -> Color {
        let alpha = activeTileWashAlpha(intensity: intensity, dark: dark)
        return (dark ? Color(hex: 0x729AD1) : Color(hex: 0x3B6399)).opacity(alpha)
    }

    /// Subtle borderless formula result wash (9% light / 13% dark for healthy Botanical Teal-Sage).
    static func formulaResultWash(tone: String?, dark: Bool) -> Color {
        switch tone {
        case "positive":
            return (dark ? Color(hex: 0x5DA590) : Color(hex: 0x397867)).opacity(dark ? 0.13 : 0.09)
        case "caution":
            return (dark ? Color(hex: 0xD89F6E) : Color(hex: 0xC98A55)).opacity(dark ? 0.14 : 0.10)
        case "danger":
            return (dark ? Color(hex: 0xDC8671) : Color(hex: 0xBF6550)).opacity(dark ? 0.14 : 0.10)
        default:
            return inset
        }
    }

    /// Resolved color for SwiftUI Canvas drawings where `ColorScheme` is passed explicitly.
    static func resolved(_ lightHex: UInt32, _ darkHex: UInt32, dark: Bool) -> Color {
        Color(hex: dark ? darkHex : lightHex)
    }

    /// Resolved v3.5 semantic diagram paint for `Canvas` nodes (light/dark resolved explicitly).
    static func diagramPaint(tone: String?, color: String?, dark: Bool) -> Color? {
        if let c = color {
            switch c {
            case "red": return resolved(0xBF6550, 0xDC8671, dark: dark)
            case "green", "teal": return resolved(0x397867, 0x5DA590, dark: dark)
            case "amber", "orange", "yellow": return resolved(0xC98A55, 0xD89F6E, dark: dark)
            case "blue", "indigo": return resolved(0x3B6399, 0x729AD1, dark: dark)
            case "purple", "pink": return resolved(0x6D62A6, 0x9C92D4, dark: dark)
            case "gray": return resolved(0x9A9AA2, 0x6C6C74, dark: dark)
            default: break
            }
        }
        if let t = tone {
            switch t {
            case "positive": return resolved(0x397867, 0x5DA590, dark: dark)
            case "caution": return resolved(0xC98A55, 0xD89F6E, dark: dark)
            case "danger": return resolved(0xBF6550, 0xDC8671, dark: dark)
            case "neutral": return resolved(0x9A9AA2, 0x6C6C74, dark: dark)
            default: break
            }
        }
        return nil
    }

    static func diagramInk2(dark: Bool) -> Color { resolved(0x6E6E75, 0xA1A1AA, dark: dark) }
    static func diagramInk3(dark: Bool) -> Color { resolved(0x9A9AA2, 0x6C6C74, dark: dark) }

    // MARK: - Geometry & Rhythm (20pt outer card radius, 18–22pt section rhythm)

    static let cardRadius: CGFloat = 20
    static let controlRadius: CGFloat = 12
    static let tileRadius: CGFloat = 10
    static let resultPillRadius: CGFloat = 8
    static let barSegRadius: CGFloat = 3

    static let cardPadding: CGFloat = 20
    static let sectionGap: CGFloat = 20
    static let blockGap: CGFloat = 18
    static let statColumnGap: CGFloat = 18
    static let statRowGap: CGFloat = 16
    static let groovePadding: CGFloat = 3
    static let pillPadH: CGFloat = 11
    static let pillPadV: CGFloat = 7
    static let resultPadH: CGFloat = 9
    static let resultPadV: CGFloat = 3
    static let ctaPadH: CGFloat = 16
    static let ctaPadV: CGFloat = 10
    static let tilePadH: CGFloat = 6
    static let tilePadV: CGFloat = 8
    static let matrixRowLabelWidth: CGFloat = 24
    static let minSegmentWidth: CGFloat = 6

    static let stripHeight: CGFloat = 7
    static let sliderTrackHeight: CGFloat = 3.5
    static let sliderThumbSize: CGFloat = 14
    static let sliderThumbRing: CGFloat = 2
    static let sliderTouchHeight: CGFloat = 28
    static let statusDot: CGFloat = 5.5
    static let legendDot: CGFloat = 6
    static let ridgeTickWidth: CGFloat = 1.5
    static let microButtonSize: CGFloat = 28

    // MARK: - Editorial Typography (Dynamic Type friendly + tabular digits)

    static let cardTitleFont: Font = .headline
    static let metricLabelFont: Font = .caption.weight(.medium)
    static let metricNumberFont: Font = .title2.weight(.semibold).monospacedDigit()
    static let metricUnitFont: Font = .caption.weight(.medium).monospacedDigit()
    static let metricUnitTightFont: Font = .subheadline.weight(.medium).monospacedDigit()
    static let formulaSymbolFont: Font = .system(.body, design: .serif).italic().weight(.medium)
    static let formulaOpFont: Font = .subheadline.monospaced()
    static let formulaValueFont: Font = .footnote.weight(.medium).monospaced().monospacedDigit()
    static let formulaResultFont: Font = .footnote.weight(.semibold).monospaced().monospacedDigit()
    static let matrixHeaderFont: Font = .caption2.weight(.medium).monospaced().monospacedDigit()
    static let matrixLabelFont: Font = .caption2.weight(.semibold).monospaced().monospacedDigit()
    static let matrixReadoutFont: Font = .caption2.weight(.medium).monospaced().monospacedDigit()
    static let diagramCaptionFont: Font = .caption2.weight(.medium).monospaced().monospacedDigit()

    // MARK: - Canonical CSS Hex Strings (for 25 `--p-*` tokens)

    enum Hex {
        static let pageLight = "#FFFFFF"
        static let pageDark = "#0F0F11"
        static let cardLight = "#F6F6F4"
        static let cardDark = "#18181B"
        static let insetLight = "#ECECE8"
        static let insetDark = "#222226"
        static let hoverLight = "#E5E5E0"
        static let hoverDark = "#2A2A2F"
        static let inkLight = "#18181B"
        static let inkDark = "#F0F0F2"
        static let inkInverseLight = "#FFFFFF"
        static let inkInverseDark = "#111113"
        static let ink2Light = "#6E6E75"
        static let ink2Dark = "#A1A1AA"
        static let ink3Light = "#9A9AA2"
        static let ink3Dark = "#6C6C74"
        static let borderLight = "rgba(24,24,27,0.070)"
        static let borderDark = "rgba(255,255,255,0.080)"
        static let borderStrongLight = "rgba(24,24,27,0.140)"
        static let borderStrongDark = "rgba(255,255,255,0.150)"

        static let slateIndigoLight = "#3B6399"
        static let slateIndigoDark = "#729AD1"
        static let slateIndigoTintLight = "rgba(59,99,153,0.115)"
        static let slateIndigoTintDark = "rgba(114,154,209,0.160)"

        static let botanicalSageLight = "#397867"
        static let botanicalSageDark = "#5DA590"
        static let botanicalSageTintLight = "rgba(57,120,103,0.090)"
        static let botanicalSageTintDark = "rgba(93,165,144,0.130)"

        static let ochreSandLight = "#C98A55"
        static let ochreSandDark = "#D89F6E"
        static let ochreSandTintLight = "rgba(201,138,85,0.110)"
        static let ochreSandTintDark = "rgba(216,159,110,0.150)"

        static let terracottaLight = "#BF6550"
        static let terracottaDark = "#DC8671"
        static let terracottaTintLight = "rgba(191,101,80,0.100)"
        static let terracottaTintDark = "rgba(220,134,113,0.140)"

        static let irisLight = "#6D62A6"
        static let irisDark = "#9C92D4"
        static let irisTintLight = "rgba(109,98,166,0.100)"
        static let irisTintDark = "rgba(156,146,212,0.140)"
    }

    private static func dynamicRGBA(
        light: (Double, Double, Double, Double),
        dark: (Double, Double, Double, Double)
    ) -> Color {
        #if canImport(UIKit) && !os(watchOS)
        return Color(uiColor: UIColor { traits in
            let c = traits.userInterfaceStyle == .dark ? dark : light
            return UIColor(red: c.0 / 255, green: c.1 / 255, blue: c.2 / 255, alpha: c.3)
        })
        #else
        return Color(red: dark.0 / 255, green: dark.1 / 255, blue: dark.2 / 255, opacity: dark.3)
        #endif
    }
}

/// Splits a formatted metric readout into its primary tabular number and trailing unit/denominator
/// so values like `198.05 FLOP/B`, `100.0%`, `22286 tok/s`, `9 / 16`, and `288 B` render with clean hierarchy.
nonisolated struct EditorialMetricParts: Equatable, Hashable, Sendable {
    var primary: String
    var unit: String?
    /// True for tight suffix symbols like `%` that sit closer to the digits without a word gap.
    var tight: Bool

    static func split(_ raw: String) -> EditorialMetricParts {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return EditorialMetricParts(primary: raw, unit: nil, tight: false) }

        // Pattern 1: leading numeric token (optional sign, digits, commas, decimals) + remainder.
        var idx = trimmed.startIndex
        if trimmed[idx] == "+" || trimmed[idx] == "-" {
            idx = trimmed.index(after: idx)
        }
        var sawDigit = false
        while idx < trimmed.endIndex {
            let ch = trimmed[idx]
            if ch.isASCII && ch.isNumber {
                sawDigit = true
                idx = trimmed.index(after: idx)
            } else if sawDigit && (ch == "." || ch == ",") {
                let next = trimmed.index(after: idx)
                if next < trimmed.endIndex && trimmed[next].isASCII && trimmed[next].isNumber {
                    idx = next
                } else {
                    break
                }
            } else {
                break
            }
        }

        guard sawDigit, idx < trimmed.endIndex else {
            return EditorialMetricParts(primary: trimmed, unit: nil, tight: false)
        }

        let numberPart = String(trimmed[..<idx])
        let restRaw = String(trimmed[idx...])
        let restTrimmed = restRaw.trimmingCharacters(in: .whitespaces)
        guard !restTrimmed.isEmpty else {
            return EditorialMetricParts(primary: trimmed, unit: nil, tight: false)
        }

        let isTight = restTrimmed == "%" || restTrimmed == "×" || restTrimmed == "x"
        return EditorialMetricParts(primary: numberPart, unit: restTrimmed, tight: isTight)
    }
}

/// Resolved semantic `--p-*` CSS design tokens exported for sandboxed HTML / MCP App cards.
/// Defaults follow the canonical v3.5 Borderless Seamless Flat + 90/8/2 Semantic Palette, while
/// honoring explicit `ExtensionThemePalette` semantic overrides when selected by the user.
nonisolated struct HTMLThemeTokens: Equatable, Hashable, Sendable {
    var dark: Bool
    var styleID: String
    var extensionThemeID: String?
    var variables: [String: String]

    /// All 25 canonical `--p-*` semantic variables from the Intelligent Chat UI specification.
    static let allVariableNames: [String] = [
        "--p-page", "--p-canvas", "--p-surface", "--p-inset", "--p-hover",
        "--p-ink", "--p-ink-2", "--p-ink-3", "--p-border", "--p-border-strong",
        "--p-accent", "--p-accent-ink", "--p-accent-tint",
        "--p-green", "--p-green-tint",
        "--p-orange", "--p-orange-tint",
        "--p-red", "--p-red-tint",
        "--p-ai", "--p-ai-tint",
        "--p-font-sans", "--p-font-mono", "--p-radius-card", "--p-radius-control",
    ]

    /// Exports the active `StyleSpec.current` resolved for `colorScheme`.
    static func current(for colorScheme: ColorScheme) -> HTMLThemeTokens {
        resolve(
            spec: StyleSpec.current,
            styleID: AppStyle.current.rawValue,
            extensionTheme: StyleSpec.current.extensionRoles ?? ExtensionThemePalette.current,
            dark: colorScheme == .dark
        )
    }

    /// Exports an explicit `(style, color, persona, extensionTheme)` combination resolved for light or dark mode.
    static func resolve(
        style: AppStyle,
        color: ThemeColor = .style,
        persona: PersonaPalette? = nil,
        extensionTheme: ExtensionThemePalette? = nil,
        dark: Bool
    ) -> HTMLThemeTokens {
        let colorSpec: ColorSpec
        if let extensionTheme, color == .extensionTheme {
            colorSpec = ColorSpec(extensionTheme: extensionTheme, over: style.component.colors)
        } else {
            colorSpec = color.colors(style: style, persona: persona)
        }
        let spec = StyleSpec(style.component, colorSpec, personaPrimary: persona?.primary?.color)
        return resolve(spec: spec, styleID: style.rawValue, extensionTheme: extensionTheme ?? spec.extensionRoles, dark: dark)
    }

    /// Exports a `StyleSpec` into all 25 canonical v3.5 `--p-*` semantic CSS variables.
    static func resolve(
        spec: StyleSpec,
        styleID: String,
        extensionTheme: ExtensionThemePalette?,
        dark: Bool
    ) -> HTMLThemeTokens {
        typealias H = EditorialV35.Hex

        let page = dark ? H.pageDark : H.pageLight
        let surface = dark ? H.cardDark : H.cardLight
        let inset = dark ? H.insetDark : H.insetLight
        let hover = dark ? H.hoverDark : H.hoverLight

        let ink = dark ? H.inkDark : H.inkLight
        let ink2 = dark ? H.ink2Dark : H.ink2Light
        let ink3 = dark ? H.ink3Dark : H.ink3Light

        let border = dark ? H.borderDark : H.borderLight
        let borderStrong = dark ? H.borderStrongDark : H.borderStrongLight

        // 8% Harmonized Semantic Palette + 2% Threshold Tick (with ExtensionThemePalette overrides).
        let accent: String
        let accentTint: String
        if let extAccent = extensionTheme?.accent.color {
            accent = cssColor(extAccent, dark: dark)
            accentTint = cssTint(extAccent, dark: dark)
        } else {
            accent = dark ? H.slateIndigoDark : H.slateIndigoLight
            accentTint = dark ? H.slateIndigoTintDark : H.slateIndigoTintLight
        }
        let accentInk = dark ? H.inkInverseDark : H.inkInverseLight

        let green: String
        let greenTint: String
        if let extPositive = extensionTheme?.positive?.color {
            green = cssColor(extPositive, dark: dark)
            greenTint = cssTint(extPositive, dark: dark)
        } else {
            green = dark ? H.botanicalSageDark : H.botanicalSageLight
            greenTint = dark ? H.botanicalSageTintDark : H.botanicalSageTintLight
        }

        let orange: String
        let orangeTint: String
        if let extCaution = extensionTheme?.caution?.color {
            orange = cssColor(extCaution, dark: dark)
            orangeTint = cssTint(extCaution, dark: dark)
        } else {
            orange = dark ? H.ochreSandDark : H.ochreSandLight
            orangeTint = dark ? H.ochreSandTintDark : H.ochreSandTintLight
        }

        let red: String
        let redTint: String
        if let extDanger = extensionTheme?.danger?.color {
            red = cssColor(extDanger, dark: dark)
            redTint = cssTint(extDanger, dark: dark)
        } else {
            red = dark ? H.terracottaDark : H.terracottaLight
            redTint = dark ? H.terracottaTintDark : H.terracottaTintLight
        }

        let ai: String
        let aiTint: String
        if let extAI = extensionTheme?.ai?.color {
            ai = cssColor(extAI, dark: dark)
            aiTint = cssTint(extAI, dark: dark)
        } else {
            ai = dark ? H.irisDark : H.irisLight
            aiTint = dark ? H.irisTintDark : H.irisTintLight
        }

        let fontSans = spec.fontDesign == .rounded
            ? "ui-rounded, -apple-system, BlinkMacSystemFont, system-ui, sans-serif"
            : "-apple-system, BlinkMacSystemFont, system-ui, sans-serif"
        let fontMono = "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace"

        let vars: [String: String] = [
            "--p-page": page,
            "--p-canvas": page,
            "--p-surface": surface,
            "--p-inset": inset,
            "--p-hover": hover,
            "--p-ink": ink,
            "--p-ink-2": ink2,
            "--p-ink-3": ink3,
            "--p-border": border,
            "--p-border-strong": borderStrong,
            "--p-accent": accent,
            "--p-accent-ink": accentInk,
            "--p-accent-tint": accentTint,
            "--p-green": green,
            "--p-green-tint": greenTint,
            "--p-orange": orange,
            "--p-orange-tint": orangeTint,
            "--p-red": red,
            "--p-red-tint": redTint,
            "--p-ai": ai,
            "--p-ai-tint": aiTint,
            "--p-font-sans": fontSans,
            "--p-font-mono": fontMono,
            "--p-radius-card": "\(Int(EditorialV35.cardRadius))px",
            "--p-radius-control": "\(Int(EditorialV35.controlRadius))px",
        ]

        return HTMLThemeTokens(dark: dark, styleID: styleID, extensionThemeID: extensionTheme?.id, variables: vars)
    }

    /// Deterministic CSS `:root` declarations sorted by canonical variable order.
    var cssDeclarations: String {
        let scheme = dark ? "dark" : "light"
        let entries = Self.allVariableNames.compactMap { name -> String? in
            guard let val = variables[name] else { return nil }
            return "\(name):\(val)"
        }
        return "color-scheme:\(scheme);" + entries.joined(separator: ";")
    }

    /// Inline `<style>` text injected before card styles so card CSS can reference every `--p-*` variable.
    var rootStyleCSS: String {
        ":root{\(cssDeclarations)}html,body{height:auto}body{margin:0;background:transparent;color:var(--p-ink);font:-apple-system-body;font-family:var(--p-font-sans);font-variant-numeric:tabular-nums;-webkit-font-smoothing:antialiased}"
    }

    /// JavaScript snippet that live-syncs `--p-*` CSS variables inside a running WKWebView without reloading it.
    var liveSyncScript: String {
        let jsonData = (try? JSONSerialization.data(withJSONObject: variables, options: [.sortedKeys])) ?? Data("{}".utf8)
        let varsJSON = String(data: jsonData, encoding: .utf8) ?? "{}"
        let scheme = dark ? "dark" : "light"
        let escapedStyle = styleID.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"")
        return """
        (() => {
          const root = document.documentElement;
          if (!root) return;
          const vars = \(varsJSON);
          root.style.colorScheme = "\(scheme)";
          root.dataset.personaTheme = "\(scheme)";
          root.dataset.personaStyle = "\(escapedStyle)";
          for (const [k, v] of Object.entries(vars)) { root.style.setProperty(k, v); }
          if (typeof window.__personaNotifyHostContext === "function") {
            window.__personaNotifyHostContext({ theme: "\(scheme)", style: "\(escapedStyle)", variables: vars });
          }
        })();
        """
    }

    // MARK: - Color conversion helpers

    static func cssColor(_ color: Color, dark: Bool) -> String {
        let rgba = resolvedRGBA(color, dark: dark)
        if rgba.a >= 0.995 {
            return hexString(r: rgba.r, g: rgba.g, b: rgba.b)
        }
        let r = Int((rgba.r * 255).rounded())
        let g = Int((rgba.g * 255).rounded())
        let b = Int((rgba.b * 255).rounded())
        let a = String(format: "%.3f", rgba.a)
        return "rgba(\(r),\(g),\(b),\(a))"
    }

    static func cssTint(_ color: Color, dark: Bool, alpha: Double = 0.14) -> String {
        let rgba = resolvedRGBA(color, dark: dark)
        let r = Int((rgba.r * 255).rounded())
        let g = Int((rgba.g * 255).rounded())
        let b = Int((rgba.b * 255).rounded())
        let effectiveAlpha = dark ? min(1, alpha * 1.35) : alpha
        return String(format: "rgba(%d,%d,%d,%.3f)", r, g, b, effectiveAlpha)
    }

    private static func hexString(r: Double, g: Double, b: Double) -> String {
        let ri = max(0, min(255, Int((r * 255).rounded())))
        let gi = max(0, min(255, Int((g * 255).rounded())))
        let bi = max(0, min(255, Int((b * 255).rounded())))
        return String(format: "#%02X%02X%02X", ri, gi, bi)
    }

    private static func resolvedRGBA(_ color: Color, dark: Bool) -> (r: Double, g: Double, b: Double, a: Double) {
        #if canImport(UIKit) && !os(watchOS)
        let traits = UITraitCollection(userInterfaceStyle: dark ? .dark : .light)
        let uiColor = UIColor(color).resolvedColor(with: traits)
        var r: CGFloat = 0
        var g: CGFloat = 0
        var b: CGFloat = 0
        var a: CGFloat = 1
        if uiColor.getRed(&r, green: &g, blue: &b, alpha: &a) {
            return (Double(r), Double(g), Double(b), Double(a))
        }
        var white: CGFloat = 0
        if uiColor.getWhite(&white, alpha: &a) {
            return (Double(white), Double(white), Double(white), Double(a))
        }
        if let srgb = CGColorSpace(name: CGColorSpace.sRGB),
           let converted = uiColor.cgColor.converted(to: srgb, intent: .defaultIntent, options: nil),
           let components = converted.components, components.count >= 3 {
            let alpha = components.count >= 4 ? Double(components[3]) : Double(converted.alpha)
            return (Double(components[0]), Double(components[1]), Double(components[2]), alpha)
        }
        #endif
        return dark ? (0.11, 0.11, 0.12, 1.0) : (1.0, 1.0, 1.0, 1.0)
    }
}
