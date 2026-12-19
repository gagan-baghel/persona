import AppKit
import PersonaMacKit

/// Native macOS upgrade guidance shown in the main window when the Hub and this Mac app are incompatible.
/// Uses AppKit semantic colors and preferred text styles so Light and Dark appearances adapt automatically.
@MainActor
final class CompatibilityGuideView: NSView {
    var onPrimaryAction: (() -> Void)?
    var onCheckAgain: (() -> Void)?
    var onSignOut: (() -> Void)?

    private let card = CardView()
    private let badge = BadgeView()
    private let iconView = NSImageView()
    private let titleLabel = NSTextField(wrappingLabelWithString: "")
    private let bodyLabel = NSTextField(wrappingLabelWithString: "")
    private let detailLabel = NSTextField(wrappingLabelWithString: "")
    private let versionLabel = NSTextField(labelWithString: "")
    private let primaryButton = NSButton(title: "", target: nil, action: nil)
    private let checkButton = NSButton(title: "", target: nil, action: nil)
    private let signOutButton = NSButton(title: "", target: nil, action: nil)

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        wantsLayer = true
        buildHierarchy()
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    override var wantsUpdateLayer: Bool { true }

    override func updateLayer() {
        effectiveAppearance.performAsCurrentDrawingAppearance {
            layer?.backgroundColor = NSColor.windowBackgroundColor.cgColor
        }
    }

    func update(guide: HubCompatibilityGuide, checking: Bool, l10n: (String, [String]) -> String) {
        let symbolConfig = NSImage.SymbolConfiguration(pointSize: 26, weight: .semibold)
        iconView.image = NSImage(systemSymbolName: guide.symbolName, accessibilityDescription: l10n(guide.titleKey, []))?
            .withSymbolConfiguration(symbolConfig)
        iconView.contentTintColor = .systemOrange

        titleLabel.stringValue = l10n(guide.titleKey, [])
        bodyLabel.stringValue = l10n(guide.bodyKey, [])

        if let serverMessage = guide.serverMessage, !serverMessage.isEmpty {
            detailLabel.stringValue = serverMessage
            detailLabel.isHidden = false
        } else {
            detailLabel.stringValue = ""
            detailLabel.isHidden = true
        }

        let versionParts = versionSegments(for: guide, l10n: l10n)
        if versionParts.isEmpty {
            versionLabel.stringValue = ""
            versionLabel.isHidden = true
        } else {
            versionLabel.stringValue = versionParts.joined(separator: " · ")
            versionLabel.isHidden = false
        }

        primaryButton.title = l10n(guide.primaryActionKey, [])
        checkButton.title = checking ? l10n("Compat.Checking", []) : l10n("Compat.CheckAgain", [])
        checkButton.isEnabled = !checking
        signOutButton.title = l10n("Action.SignOut", [])

        needsDisplay = true
        card.needsDisplay = true
        badge.needsDisplay = true
    }

    private func versionSegments(for guide: HubCompatibilityGuide, l10n: (String, [String]) -> String) -> [String] {
        var parts: [String] = []
        if !guide.appVersion.isEmpty {
            parts.append(l10n("Compat.MacVersion", [guide.appVersion]))
        }
        if !guide.hubVersion.isEmpty {
            parts.append(l10n("Compat.HubVersion", [guide.hubVersion]))
        }
        return parts
    }

    private func buildHierarchy() {
        card.translatesAutoresizingMaskIntoConstraints = false
        addSubview(card)

        badge.translatesAutoresizingMaskIntoConstraints = false
        iconView.translatesAutoresizingMaskIntoConstraints = false
        iconView.imageScaling = .scaleProportionallyDown
        badge.addSubview(iconView)

        titleLabel.font = NSFont.systemFont(ofSize: NSFont.preferredFont(forTextStyle: .title2).pointSize, weight: .semibold)
        titleLabel.textColor = .labelColor
        titleLabel.alignment = .center
        titleLabel.maximumNumberOfLines = 2
        titleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        bodyLabel.font = NSFont.preferredFont(forTextStyle: .body)
        bodyLabel.textColor = .secondaryLabelColor
        bodyLabel.alignment = .center
        bodyLabel.maximumNumberOfLines = 4
        bodyLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        detailLabel.font = NSFont.preferredFont(forTextStyle: .callout)
        detailLabel.textColor = .tertiaryLabelColor
        detailLabel.alignment = .center
        detailLabel.maximumNumberOfLines = 3
        detailLabel.isHidden = true
        detailLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        versionLabel.font = NSFont.preferredFont(forTextStyle: .caption1)
        versionLabel.textColor = .tertiaryLabelColor
        versionLabel.alignment = .center
        versionLabel.lineBreakMode = .byTruncatingMiddle
        versionLabel.isHidden = true

        configureButton(primaryButton, action: #selector(primaryTapped), isPrimary: true)
        configureButton(checkButton, action: #selector(checkTapped), isPrimary: false)

        signOutButton.target = self
        signOutButton.action = #selector(signOutTapped)
        signOutButton.bezelStyle = .rounded
        signOutButton.isBordered = false
        signOutButton.font = NSFont.preferredFont(forTextStyle: .callout)
        signOutButton.contentTintColor = .secondaryLabelColor
        signOutButton.lineBreakMode = .byTruncatingTail
        signOutButton.setContentCompressionResistancePriority(.required, for: .horizontal)

        let buttonRow = NSStackView(views: [checkButton, primaryButton])
        buttonRow.orientation = .horizontal
        buttonRow.alignment = .centerY
        buttonRow.spacing = 10
        buttonRow.translatesAutoresizingMaskIntoConstraints = false

        let stack = NSStackView(views: [badge, titleLabel, bodyLabel, detailLabel, buttonRow, versionLabel, signOutButton])
        stack.orientation = .vertical
        stack.alignment = .centerX
        stack.spacing = 12
        stack.setCustomSpacing(16, after: badge)
        stack.setCustomSpacing(8, after: titleLabel)
        stack.setCustomSpacing(20, after: detailLabel)
        stack.setCustomSpacing(16, after: buttonRow)
        stack.setCustomSpacing(6, after: versionLabel)
        stack.translatesAutoresizingMaskIntoConstraints = false
        card.addSubview(stack)

        NSLayoutConstraint.activate([
            card.centerXAnchor.constraint(equalTo: centerXAnchor),
            card.centerYAnchor.constraint(equalTo: centerYAnchor),
            card.widthAnchor.constraint(lessThanOrEqualToConstant: 460),
            card.widthAnchor.constraint(greaterThanOrEqualToConstant: 340),
            card.leadingAnchor.constraint(greaterThanOrEqualTo: leadingAnchor, constant: 32),
            card.trailingAnchor.constraint(lessThanOrEqualTo: trailingAnchor, constant: -32),

            badge.widthAnchor.constraint(equalToConstant: 56),
            badge.heightAnchor.constraint(equalToConstant: 56),
            iconView.centerXAnchor.constraint(equalTo: badge.centerXAnchor),
            iconView.centerYAnchor.constraint(equalTo: badge.centerYAnchor),

            titleLabel.widthAnchor.constraint(lessThanOrEqualTo: card.widthAnchor, constant: -56),
            bodyLabel.widthAnchor.constraint(lessThanOrEqualTo: card.widthAnchor, constant: -56),
            detailLabel.widthAnchor.constraint(lessThanOrEqualTo: card.widthAnchor, constant: -56),

            stack.topAnchor.constraint(equalTo: card.topAnchor, constant: 28),
            stack.bottomAnchor.constraint(equalTo: card.bottomAnchor, constant: -24),
            stack.leadingAnchor.constraint(equalTo: card.leadingAnchor, constant: 28),
            stack.trailingAnchor.constraint(equalTo: card.trailingAnchor, constant: -28),
        ])
    }

    private func configureButton(_ button: NSButton, action: Selector, isPrimary: Bool) {
        button.target = self
        button.action = action
        button.bezelStyle = .rounded
        button.controlSize = .large
        button.lineBreakMode = .byTruncatingTail
        button.setContentCompressionResistancePriority(.required, for: .horizontal)
        if isPrimary {
            button.keyEquivalent = "\r"
            button.bezelColor = .controlAccentColor
        }
    }

    @objc private func primaryTapped() { onPrimaryAction?() }
    @objc private func checkTapped() { onCheckAgain?() }
    @objc private func signOutTapped() { onSignOut?() }

    private final class CardView: NSView {
        override init(frame frameRect: NSRect) {
            super.init(frame: frameRect)
            wantsLayer = true
            layer?.cornerRadius = 14
            layer?.borderWidth = 1
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

        override var wantsUpdateLayer: Bool { true }

        override func updateLayer() {
            effectiveAppearance.performAsCurrentDrawingAppearance {
                layer?.backgroundColor = NSColor.controlBackgroundColor.cgColor
                layer?.borderColor = NSColor.separatorColor.cgColor
            }
        }
    }

    private final class BadgeView: NSView {
        override init(frame frameRect: NSRect) {
            super.init(frame: frameRect)
            wantsLayer = true
            layer?.cornerRadius = 28
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

        override var wantsUpdateLayer: Bool { true }

        override func updateLayer() {
            effectiveAppearance.performAsCurrentDrawingAppearance {
                layer?.backgroundColor = NSColor.systemOrange.withAlphaComponent(0.14).cgColor
            }
        }
    }
}
