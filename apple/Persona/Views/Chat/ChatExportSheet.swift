#if os(iOS)
import PersonaKit
import SwiftUI

/// Export Image's mobile-first preview & privacy controls (#9468, #26837): live rendered card pages on top; compact
/// local privacy controls (Original / Semantic / Solid / Mosaic, 3 category filters with honest detected counts,
/// optional custom blocked terms, Anonymize Senders, diagonal Watermark, Include Questions, Title and Date) persisted
/// in local `UserDefaults`; Share hands PNG files to the system share sheet.
struct ChatExportSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var scheme
    @Environment(\.displayScale) private var displayScale
    @Environment(AppModel.self) private var model
    let request: ExportRequest
    let pick: MessagePick

    @State private var prefs = ExportPreferences.default
    @State private var prefsLoaded = false
    @State private var showingTerms = false
    @State private var termDraft = ""
    @State private var pages: [ExportPage] = []
    @State private var summary: ExportRedactSummary = .empty
    @State private var hasSummary = false
    @State private var cachedMessages: [Bool: [ExportMessage]] = [:]
    @State private var renderRevision = 0
    @State private var working = true
    @State private var failed: String?
    @State private var attempt = 0

    /// Include Questions means something for these messages.
    private var offersQuestions: Bool { pick.offersQuestions }

    private var options: ExportOptions {
        ExportOptions(
            questions: offersQuestions && pick.include,
            heading: prefs.heading,
            dark: scheme == .dark,
            redactMode: prefs.mode,
            enabledCategories: prefs.enabledCategories,
            customTerms: prefs.customTerms,
            anonymizeSenders: prefs.anonymizeSenders,
            watermark: prefs.watermark
        )
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                LazyVStack(spacing: Theme.Space.s) {
                    if hasSummary {
                        privacyStatusPill
                    }
                    ForEach(pages) { page in
                        if pages.count > 1 {
                            Text("Page \(page.id) of \(pages.count)")
                                .font(Theme.Font.caption)
                                .foregroundStyle(.secondary)
                        }
                        ExportPagePreview(page: page, revision: renderRevision)
                            .accessibilityIdentifier("export.page.\(page.id)")
                    }
                }
                .padding(.horizontal, Theme.Space.l)
                .padding(.vertical, Theme.Space.m)
                .opacity(working ? 0.45 : 1)
            }
            .overlay {
                if working {
                    ProgressView().accessibilityIdentifier("export.working")
                } else if let failed {
                    VStack(spacing: Theme.Space.s) {
                        Text("Couldn't make the image").font(Theme.Font.bodyStrong)
                        Text(verbatim: failed)
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                        Button("Try Again") { attempt += 1 }.themedButton()
                    }
                    .padding(Theme.Space.l)
                }
            }
            .themedGroupedPage()
            .safeAreaInset(edge: .bottom, spacing: Theme.Space.flush) { controls }
            .navigationTitle("Export Image")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(id: "export.close") { dismiss() }
                if !prefs.isDefault {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button {
                            resetPreferences()
                        } label: {
                            Label {
                                Text("Reset [Share Export]").lineLimit(1)
                            } icon: {
                                ThemedIcon(Theme.Icon.resetDefaults)
                            }
                        }
                        .accessibilityIdentifier("export.reset")
                    }
                }
            }
        }
        .task {
            guard !prefsLoaded else { return }
            prefs = ExportPreferences.load()
            prefsLoaded = true
        }
        .task(id: Run(loaded: prefsLoaded, options: options, attempt: attempt)) {
            guard prefsLoaded else { return }
            await render()
        }
        .accessibilityIdentifier("export.sheet")
    }

    /// What starts a drawing: preferences loaded, any option change, or Try Again.
    private struct Run: Hashable {
        var loaded: Bool
        var options: ExportOptions
        var attempt: Int
    }

    // MARK: Privacy status pill

    private var privacyStatusPill: some View {
        let total = summary.total
        let active = summary.active
        let isProtected = prefs.mode != .off && active > 0
        let isUnhandled = total > 0 && active == 0

        let icon = isUnhandled ? Theme.Icon.error : Theme.Icon.privacy
        let tint: Color = isUnhandled ? Theme.cautionText : (isProtected ? Theme.positive : .secondary)
        let background: Color = isUnhandled ? Theme.caution.opacity(0.14) : (isProtected ? Theme.positive.opacity(0.12) : Theme.Fill.chip)

        let label: String
        if total == 0 {
            label = String(localized: "No sensitive items [Share Export]")
        } else if active == 0 {
            label = String(localized: "\(total) sensitive items detected [Share Export]")
        } else if active < total {
            label = String(localized: "\(active)/\(total) sensitive items protected [Share Export]")
        } else {
            label = String(localized: "\(active) sensitive items protected [Share Export]")
        }

        return HStack(spacing: Theme.Space.xs) {
            ThemedIcon(icon)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(tint)
            Text(verbatim: label)
                .font(Theme.Font.labelMedium)
                .foregroundStyle(tint)
                .lineLimit(1)
                .minimumScaleFactor(0.85)
        }
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.xs)
        .background(background, in: Capsule())
        .accessibilityIdentifier("export.status")
    }

    // MARK: Bottom controls dock

    private var controls: some View {
        VStack(spacing: Theme.Space.s) {
            if showingTerms {
                ScrollView {
                    controlCards
                }
                .frame(maxHeight: Theme.Export.controlsMaxHeight)
            } else {
                controlCards
            }

            ShareLink(items: pages.map(\.file)) {
                Label { Text("Share").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.share) }
                    .frame(maxWidth: .infinity)
            }
            .themedButton(prominent: true)
            .disabled(working || pages.isEmpty)
            .accessibilityIdentifier("export.share")
        }
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.s)
        .background(Theme.groupedPage)
    }

    private var controlCards: some View {
        VStack(spacing: Theme.Space.s) {
            privacyCard
            displayCard
        }
    }

    private var privacyCard: some View {
        VStack(spacing: Theme.Space.flush) {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                Picker(String(localized: "Privacy Mode [Share Export]"), selection: modeBinding) {
                    Text("Original [Share Export]").tag(ShareRedact.Mode.off)
                    Text("Semantic [Share Export]").tag(ShareRedact.Mode.semantic)
                    Text("Solid [Share Export]").tag(ShareRedact.Mode.solidMask)
                    Text("Mosaic [Share Export]").tag(ShareRedact.Mode.mosaicMask)
                }
                .pickerStyle(.segmented)
                .padding(.horizontal, Theme.Space.m)
                .accessibilityIdentifier("export.mode")

                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: Theme.Space.sm) {
                        categoryPill(.secrets, title: String(localized: "Credentials [Share Export]"))
                        categoryPill(.pii, title: String(localized: "Personal Info [Share Export]"))
                        categoryPill(.networkPaths, title: String(localized: "Network & Paths [Share Export]"))
                    }
                    .padding(.horizontal, Theme.Space.m)
                }
            }
            .padding(.vertical, Theme.Space.s)

            Divider()

            customTermsSection

            Divider()

            Toggle(isOn: anonymizeBinding) {
                Text("Anonymize Senders [Share Export]").font(Theme.Font.secondary)
            }
            .accessibilityIdentifier("export.anonymize")
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.sm)

            Divider()

            Toggle(isOn: watermarkBinding) {
                Text("Watermark [Share Export]").font(Theme.Font.secondary)
            }
            .accessibilityIdentifier("export.watermark")
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.sm)
        }
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
    }

    private var displayCard: some View {
        VStack(spacing: Theme.Space.flush) {
            if offersQuestions {
                Toggle(isOn: questionsBinding) {
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text("Include Questions").font(Theme.Font.secondary)
                        Text("Each answer brings the question before it")
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                    }
                }
                .accessibilityIdentifier("export.questions")
                .padding(.horizontal, Theme.Space.m)
                .padding(.vertical, Theme.Space.sm)
                Divider()
            }
            Toggle(isOn: headingBinding) {
                Text("Title and Date").font(Theme.Font.secondary)
            }
            .accessibilityIdentifier("export.heading")
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.sm)
        }
        .surface(in: RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous))
    }

    private func categoryPill(_ category: ShareRedact.Category, title: String) -> some View {
        let enabled = prefs.isCategoryEnabled(category)
        let active = enabled && prefs.mode != .off
        let detectedCount = summary.totalByCategory[category] ?? 0
        return Button {
            Haptics.selection()
            prefs.toggleCategory(category)
            ExportPreferences.save(prefs)
        } label: {
            HStack(spacing: Theme.Space.xs) {
                Text(verbatim: title)
                    .font(active ? Theme.Font.labelStrong : Theme.Font.labelMedium)
                    .lineLimit(1)
                Text(verbatim: "\(detectedCount)")
                    .font(Theme.Font.labelStrong)
                    .monospacedDigit()
                    .padding(.horizontal, Theme.Space.xs)
                    .padding(.vertical, Theme.Space.xxs)
                    .background(
                        active ? Theme.accent.opacity(0.16) : Theme.Fill.well,
                        in: Capsule()
                    )
            }
            .foregroundStyle(active ? Theme.accent : .secondary)
            .padding(.horizontal, Theme.Space.sm)
            .padding(.vertical, Theme.Space.xs)
            .background(active ? Theme.accentTint : Theme.Fill.chip, in: Capsule())
            .overlay(
                Capsule().stroke(active ? Theme.accent.opacity(0.32) : Color.clear, lineWidth: Theme.Size.hairline)
            )
        }
        .buttonStyle(.plain)
        .opacity(prefs.mode == .off ? Theme.Fade.offline : 1)
        .accessibilityIdentifier("export.cat.\(category.rawValue)")
        .accessibilityLabel(String(localized: "\(title), \(detectedCount) detected [Share Export]"))
        .accessibilityAddTraits(enabled ? .isSelected : [])
    }

    private var customTermsSection: some View {
        let count = prefs.customTerms.count
        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            Button {
                Haptics.selection()
                withAnimation(Theme.Motion.state) {
                    showingTerms.toggle()
                }
            } label: {
                HStack(spacing: Theme.Space.s) {
                    Text("Blocked Terms [Share Export]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                    Spacer(minLength: Theme.Space.s)
                    if count > 0 {
                        Text(verbatim: "\(count)")
                            .font(Theme.Font.labelStrong)
                            .monospacedDigit()
                            .foregroundStyle(Theme.accent)
                            .padding(.horizontal, Theme.Space.sm)
                            .padding(.vertical, Theme.Space.xxs)
                            .background(Theme.accentTint, in: Capsule())
                    }
                    ThemedIcon(showingTerms ? Theme.Icon.collapse : Theme.Icon.expand)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("export.terms.toggle")

            if showingTerms {
                customTermsEditor
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.sm)
    }

    private var customTermsEditor: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            HStack(spacing: Theme.Space.s) {
                TextField(String(localized: "Hide a word or code name… [Share Export]"), text: $termDraft)
                    .font(Theme.Font.caption)
                    .textFieldStyle(.plain)
                    .submitLabel(.done)
                    .onSubmit { commitTermDraft() }
                    .padding(.horizontal, Theme.Space.s)
                    .padding(.vertical, Theme.Space.sm)
                    .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                    .accessibilityIdentifier("export.terms.input")

                Button {
                    commitTermDraft()
                } label: {
                    Text("Add [Share Export]")
                        .font(Theme.Font.captionStrong)
                        .lineLimit(1)
                }
                .themedButton()
                .disabled(termDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                .accessibilityIdentifier("export.terms.add")
            }

            if !prefs.customTerms.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: Theme.Space.xs) {
                        ForEach(prefs.customTerms, id: \.self) { term in
                            HStack(spacing: Theme.Space.xs) {
                                Text(verbatim: term)
                                    .font(Theme.Font.label)
                                    .lineLimit(1)
                                Button {
                                    Haptics.selection()
                                    prefs.removeCustomTerm(term)
                                    ExportPreferences.save(prefs)
                                } label: {
                                    ThemedIcon(Theme.Icon.clear)
                                        .font(Theme.Font.label)
                                        .foregroundStyle(.secondary)
                                }
                                .buttonStyle(.plain)
                                .accessibilityLabel(String(localized: "Remove \(term) [Share Export]"))
                            }
                            .padding(.horizontal, Theme.Space.s)
                            .padding(.vertical, Theme.Space.xs)
                            .background(Theme.Fill.chip, in: Capsule())
                        }
                    }
                }
            }
        }
    }

    // MARK: Bindings & actions

    private var modeBinding: Binding<ShareRedact.Mode> {
        Binding(
            get: { prefs.mode },
            set: { next in
                guard prefs.mode != next else { return }
                Haptics.selection()
                prefs.mode = next
                ExportPreferences.save(prefs)
            }
        )
    }

    private var anonymizeBinding: Binding<Bool> {
        Binding(
            get: { prefs.anonymizeSenders },
            set: { next in
                prefs.anonymizeSenders = next
                ExportPreferences.save(prefs)
            }
        )
    }

    private var watermarkBinding: Binding<Bool> {
        Binding(
            get: { prefs.watermark },
            set: { next in
                prefs.watermark = next
                ExportPreferences.save(prefs)
            }
        )
    }

    private var questionsBinding: Binding<Bool> {
        Binding(
            get: { pick.include },
            set: { on in
                if !pick.setInclude(on) {
                    Haptics.error()
                    let message = String(localized: "Up to \(ForwardMessage.most) messages at a time")
                    model.toast = Toast(message, style: .error)
                }
            }
        )
    }

    private var headingBinding: Binding<Bool> {
        Binding(
            get: { prefs.heading },
            set: { next in
                prefs.heading = next
                ExportPreferences.save(prefs)
            }
        )
    }

    private func commitTermDraft() {
        let added = prefs.addCustomTerms(termDraft)
        termDraft = ""
        guard added > 0 else { return }
        Haptics.selection()
        if prefs.mode == .off {
            prefs.mode = .semantic
        }
        ExportPreferences.save(prefs)
    }

    private func resetPreferences() {
        Haptics.selection()
        prefs = .default
        termDraft = ""
        withAnimation(Theme.Motion.state) {
            showingTerms = false
        }
        ExportPreferences.reset()
    }

    // MARK: Rendering

    private func render() async {
        working = true
        failed = nil
        do {
            let currentOptions = options
            let loaded: [ExportMessage]
            if let existing = cachedMessages[currentOptions.questions] {
                loaded = existing
            } else {
                let fetched = try await ChatExportRenderer.messages(
                    request.pieces(currentOptions.questions),
                    prefersLetterMark: request.prefersLetterMark
                )
                cachedMessages[currentOptions.questions] = fetched
                loaded = fetched
            }
            try Task.checkCancellation()
            let result = try await ChatExportRenderer.renderResult(
                request,
                options: currentOptions,
                scale: ChatExportRenderer.scale(displayScale),
                cachedMessages: loaded
            )
            pages = result.pages
            summary = result.summary
            hasSummary = true
            renderRevision += 1
            working = false
        } catch is CancellationError {
            // A switch changed: the next drawing says what shows.
        } catch {
            guard !Task.isCancelled else { return }
            failed = error.shown
            working = false
        }
    }
}

/// A page's small copy, read from its file when it comes into view (a long picture's pages are never all held).
private struct ExportPagePreview: View {
    let page: ExportPage
    let revision: Int
    @Environment(\.displayScale) private var displayScale
    @State private var image: UIImage?
    @State private var width: CGFloat = 0

    private struct ThumbnailKey: Hashable {
        var width: CGFloat
        var revision: Int
        var file: URL
    }

    var body: some View {
        let aspect = page.pixels.height > 0 ? page.pixels.width / page.pixels.height : 1
        Color.clear
            .aspectRatio(aspect, contentMode: .fit)
            .overlay {
                if let image { Image(uiImage: image).resizable().scaledToFit() }
            }
            .clipShape(.rect(cornerRadius: Theme.Radius.card, style: .continuous))
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            .task(id: ThumbnailKey(width: width, revision: revision, file: page.file)) {
                guard width > 0 else { return }
                let file = page.file, pixels = page.pixels, target = width * displayScale
                image = await Task.detached(priority: .userInitiated) {
                    ExportSlicer.thumbnail(file, pixels: pixels, width: target)
                }.value
            }
            .accessibilityElement()
            .accessibilityLabel("Page \(page.id)")
            .accessibilityAddTraits(.isImage)
    }
}
#endif
