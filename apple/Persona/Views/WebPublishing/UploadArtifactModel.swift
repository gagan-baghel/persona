import Foundation
import Observation

/// The upload sheet's logic (#26825): one flow for a new page and for a new version of a live page, as the web's upload
/// dialog does (#26812). The owner picks an HTML file or a ZIP, or pastes HTML, chooses the lifetime in the same step and
/// publishes directly; Preview shows the draft first, and a draft with warnings always goes there. Going back to edit
/// keeps the draft, so the next save updates it in place (`draft_id`); closing the sheet before publishing declines
/// it, so no draft is left behind. A new version keeps the page's current expiry unless the owner picks another.
@MainActor
@Observable
final class UploadArtifactModel {
    struct Deps {
        var api: @MainActor () -> APIClient?
        var appURL: @MainActor () -> URL?
        /// A saved draft joins Published Pages' pending list; a published or discarded one leaves it.
        var onDraftSaved: @MainActor (WebPublishing.Draft) -> Void = { _ in }
        var onDraftGone: @MainActor (WebPublishing.DraftID) -> Void = { _ in }
        var onPublished: @MainActor (WebPublishing.Artifact) -> Void = { _ in }
        /// Where picked files are copied, so a second save can read them again without the picker's access.
        var scratchDirectory: @MainActor () -> URL = {
            FileManager.default.temporaryDirectory.appendingPathComponent("web-publishing-upload", isDirectory: true)
        }
    }

    enum Source: String, CaseIterable, Identifiable, Sendable {
        case file, paste
        var id: String { rawValue }
    }

    enum Step: Equatable {
        /// Choosing what to publish and how.
        case form
        /// The saved draft: its preview, its warnings, Publish (`confirm` holds it).
        case review
    }

    enum Busy: Equatable {
        case previewing, publishing
    }

    struct PickedFile: Equatable {
        let url: URL
        let name: String
        let size: Int64
    }

    let config: WebPublishing.Config
    /// The live page a new version goes to; nil for a new page.
    let target: WebPublishing.Artifact?
    var title: String
    var summary: String
    var networkLevel: WebPublishing.NetworkLevel
    var allowDownloads: Bool
    var lifetime: WebPublishing.Lifetime
    var source: Source = .file
    var pastedHTML = ""
    private(set) var file: PickedFile?
    private(set) var step: Step = .form
    private(set) var busy: Busy?
    private(set) var errorMessage: String?
    /// The draft saved last, kept across Back so the next save updates it instead of leaving it behind.
    private(set) var draft: WebPublishing.Draft?
    /// The review step's (and the published result's) model, made from the saved draft.
    private(set) var confirm: WebPublishConfirmModel?

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored private var scratch: URL?

    init(config: WebPublishing.Config, target: WebPublishing.Artifact? = nil, deps: Deps) {
        self.config = config
        self.target = target
        self.deps = deps
        if let target {
            title = target.title
            summary = target.summary ?? ""
            networkLevel = target.networkLevel == .unknown ? .standard : target.networkLevel
            allowDownloads = target.allowDownloads
            lifetime = .keepCurrent
        } else {
            title = ""
            summary = ""
            networkLevel = config.defaultNetwork == .unknown ? .standard : config.defaultNetwork
            allowDownloads = config.defaultAllowDownloads
            lifetime = WebPublishing.Lifetime.presets.contains(config.defaultExpiryDays) ? config.defaultExpiryDays : .sevenDays
        }
    }

    var isUpdate: Bool { target != nil }

    /// What the lifetime picker offers: a new version can also keep the page's current expiry.
    var lifetimeChoices: [WebPublishing.Lifetime] {
        isUpdate ? WebPublishing.Lifetime.updateChoices : WebPublishing.Lifetime.presets
    }

    /// The line under the lifetime: what happens to a live page's expiry. Nil for a new page.
    func expiryNote(now: Date = .now) -> WebPublishingText.ExpiryNote? {
        guard let target else { return nil }
        return WebPublishingText.expiryNote(isUpdate: true, choice: lifetime, current: target.currentExpiry, now: now)
    }

    var hasContent: Bool {
        switch source {
        case .file: file != nil
        case .paste: !pastedHTML.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
    }

    var canSubmit: Bool { hasContent && busy == nil }

    var isPublished: Bool {
        if case .published = confirm?.phase { return true }
        return false
    }

    /// Takes a file from the picker: copies it to the scratch directory (the picker's access ends with it), and names
    /// a new page after it when no title was typed.
    func adoptPickedFile(_ picked: URL) {
        errorMessage = nil
        let accessed = picked.startAccessingSecurityScopedResource()
        defer { if accessed { picked.stopAccessingSecurityScopedResource() } }
        do {
            let directory = deps.scratchDirectory().appendingPathComponent(UUID().uuidString, isDirectory: true)
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            let copy = directory.appendingPathComponent(picked.lastPathComponent)
            try FileManager.default.copyItem(at: picked, to: copy)
            removeScratch()
            scratch = directory
            let size = (try? FileManager.default.attributesOfItem(atPath: copy.path)[.size] as? NSNumber)?.int64Value ?? 0
            file = PickedFile(url: copy, name: picked.lastPathComponent, size: size)
            source = .file
            if title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                title = picked.deletingPathExtension().lastPathComponent
            }
        } catch {
            errorMessage = String(localized: "Couldn't read this file. [Web Publishing]")
        }
    }

    func removeFile() {
        file = nil
        removeScratch()
    }

    /// Saves the draft and shows it before publishing.
    func preview() async {
        guard canSubmit else { return }
        busy = .previewing
        errorMessage = nil
        defer { busy = nil }
        guard await save() != nil else { return }
        step = .review
    }

    /// Saves the draft and publishes it at once with the lifetime picked here; a draft with warnings, or one that
    /// changed meanwhile, goes to review instead.
    func publish() async {
        guard canSubmit else { return }
        busy = .publishing
        errorMessage = nil
        defer { busy = nil }
        guard let confirm = await save() else { return }
        if !confirm.payload.warnings.isEmpty {
            step = .review
            return
        }
        if let artifact = await confirm.publish() {
            didPublish(artifact)
        }
        step = .review // the published result, or the review with the reason it did not publish
    }

    /// The review step's Publish went through.
    func didPublish(_ artifact: WebPublishing.Artifact) {
        if let draft { deps.onDraftGone(draft.id) }
        deps.onPublished(artifact)
        removeScratch()
    }

    /// Back to the form from review: the draft stays, and the lifetime picked there comes back with it.
    func backToForm() {
        guard !isPublished else { return }
        if let confirm { lifetime = confirm.selectedLifetime }
        step = .form
    }

    /// The sheet closes: a draft that was saved but not published is declined, so it does not stay pending.
    func discardUnpublished() {
        removeScratch()
        guard !isPublished, let draft, let api = deps.api() else { return }
        self.draft = nil
        deps.onDraftGone(draft.id)
        let latest = confirm?.payload.revision ?? draft.revision
        Task { _ = try? await api.declineArtifactDraft(id: draft.id, expectedRevision: latest) }
    }

    // MARK: - Saving

    private func save() async -> WebPublishConfirmModel? {
        guard let api = deps.api() else {
            errorMessage = String(localized: "Not Connected")
            return nil
        }
        let reused = draft?.id
        do {
            let preview: WebPublishing.DraftPreview
            do {
                preview = try await upload(api, reusing: reused)
            } catch let error as APIError
                where reused != nil && (error.webPublishingConflict == .draftChanged || error.status == 404) {
                // The kept draft is gone or settled: save a new one.
                draft = nil
                preview = try await upload(api, reusing: nil)
            }
            if let reused, reused != preview.draft.id {
                // A hub that does not know `draft_id` made a new draft: the old one would stay pending.
                deps.onDraftGone(reused)
                if let old = draft {
                    Task { _ = try? await api.declineArtifactDraft(old) }
                }
            }
            draft = preview.draft
            deps.onDraftSaved(preview.draft)
            let model = WebPublishConfirmModel(
                payload: preview.confirmCardPayload,
                config: config,
                deps: .init(api: deps.api, appURL: deps.appURL)
            )
            model.selectedLifetime = lifetime
            confirm = model
            return model
        } catch let error as APIError where error.webPublishingConflict == .notActive {
            errorMessage = WebPublishingText.pageNotActiveMessage
            return nil
        } catch {
            errorMessage = error.localizedDescription
            return nil
        }
    }

    private func upload(_ api: APIClient, reusing draftID: WebPublishing.DraftID?) async throws -> WebPublishing.DraftPreview {
        let options = WebPublishing.UploadOptions(
            title: resolvedTitle,
            summary: resolvedSummary,
            networkLevel: networkLevel,
            allowDownloads: allowDownloads,
            // An update that keeps its expiry says nothing, and the hub keeps it (`suggested_expiry_days: -1`).
            lifetime: lifetime.publishedLifetime,
            targetArtifactID: target?.id,
            draftID: draftID
        )
        switch source {
        case .file:
            guard let file else { throw WebPublishing.RequestError.unsupportedBundle }
            return try await api.createArtifactDraft(file: file.url, options: options)
        case .paste:
            return try await api.createArtifactDraft(html: pastedHTML, options: options)
        }
    }

    private var resolvedTitle: String {
        let typed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !typed.isEmpty { return typed }
        if let target, !target.title.isEmpty { return target.title }
        if source == .file, let name = file?.url.deletingPathExtension().lastPathComponent, !name.isEmpty { return name }
        return String(localized: "Untitled Page [Web Publishing]")
    }

    /// A new page sends a summary only when one was typed; a new version always sends the field, so clearing it clears
    /// the page's summary (it starts as the page's own).
    private var resolvedSummary: String? {
        let typed = summary.trimmingCharacters(in: .whitespacesAndNewlines)
        if isUpdate { return typed }
        return typed.isEmpty ? nil : typed
    }

    private func removeScratch() {
        guard let scratch else { return }
        try? FileManager.default.removeItem(at: scratch)
        self.scratch = nil
    }
}

/// One upload sheet per model: `.sheet(item:)` presents it, and a new model is a new sheet.
extension UploadArtifactModel: Identifiable {}
