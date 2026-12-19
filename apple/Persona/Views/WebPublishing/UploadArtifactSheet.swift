import SwiftUI
import UniformTypeIdentifiers
#if canImport(UIKit)
import UIKit
#endif

/// One sheet for a new page and for a new version of a live page (#26825, the web's upload dialog, #26812): an HTML file,
/// a ZIP or pasted HTML, the page's details and its lifetime in one step, then Publish (or Preview first). The review
/// is pushed, so Back returns to the form with the same draft; closing the sheet before publishing discards the draft.
struct UploadArtifactSheet: View {
    @Environment(AppModel.self) private var appModel
    @Environment(\.dismiss) private var dismiss

    @State private var model: UploadArtifactModel
    @State private var pickingFile = false
    @State private var previewTarget: WebPublishingPreviewTarget?
    @FocusState private var htmlFocused: Bool

    private static let supportedTypes: [UTType] = [.html, .zip]

    init(model: UploadArtifactModel) {
        _model = State(initialValue: model)
    }

    var body: some View {
        NavigationStack {
            form
                .navigationTitle(model.isUpdate
                                 ? String(localized: "Upload New Version [Web Publishing]")
                                 : String(localized: "Upload Static Page [Web Publishing]"))
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    SheetClose(id: "upload-artifact-close", disabled: model.busy != nil) { dismiss() }
                }
                .navigationDestination(isPresented: Binding(
                    get: { model.step == .review },
                    set: { if !$0 { model.backToForm() } }
                )) {
                    review
                }
        }
        .fileImporter(isPresented: $pickingFile, allowedContentTypes: Self.supportedTypes, allowsMultipleSelection: false) { result in
            if case .success(let urls) = result, let picked = urls.first {
                model.adoptPickedFile(picked)
            }
        }
        .sheet(item: $previewTarget) { target in
            WebPublishingPreviewSheet(target: target)
        }
        .interactiveDismissDisabled(model.busy != nil)
        // Published straight from the form or from the review: said once, here, where the sheet always is.
        .onChange(of: model.isPublished) { _, published in
            if published, case .published(let artifact)? = model.confirm?.phase { announcePublished(artifact) }
        }
        // Closed before publishing, by ✕ or by a swipe: the saved draft is declined, so it does not stay pending.
        .onDisappear { model.discardUnpublished() }
        .accessibilityIdentifier("upload-artifact-sheet")
    }

    // MARK: - The form

    private var form: some View {
        Form {
            if let target = model.target {
                Section {
                    Label {
                        Text("Publishes a new version of “\(target.title)” at the same link. Earlier versions stay in Version History. [Web Publishing]")
                            .font(Theme.Font.secondary)
                            .foregroundStyle(Theme.primaryText)
                            .fixedSize(horizontal: false, vertical: true)
                    } icon: {
                        ThemedIcon(Theme.Icon.recent)
                            .foregroundStyle(.secondary)
                    }
                    .accessibilityIdentifier("upload-artifact.update-hint")
                }
            }

            contentSection

            Section {
                TextField(String(localized: "My published page [Web Publishing]"), text: $model.title)
                    .accessibilityLabel(Text("Title [Web Publishing]"))
                    .accessibilityIdentifier("upload-artifact.title")
                TextField(String(localized: "Short note about this page [Web Publishing]"), text: $model.summary)
                    .accessibilityLabel(Text("Summary [Web Publishing]"))
                    .accessibilityIdentifier("upload-artifact.summary")
            } header: {
                Text("Details [Web Publishing]")
            }

            Section {
                Picker(String(localized: "Network Access [Web Publishing]"), selection: $model.networkLevel) {
                    Text(WebPublishingText.networkLabel(.offline)).tag(WebPublishing.NetworkLevel.offline)
                    Text(WebPublishingText.networkLabel(.standard)).tag(WebPublishing.NetworkLevel.standard)
                    Text(WebPublishingText.networkLabel(.open)).tag(WebPublishing.NetworkLevel.open)
                }
                Toggle(String(localized: "Allow file downloads from this page [Web Publishing]"), isOn: $model.allowDownloads)
                Picker(String(localized: "Lifetime [Web Publishing]"), selection: $model.lifetime) {
                    ForEach(model.lifetimeChoices, id: \.self) { choice in
                        Text(WebPublishingText.lifetimeLabel(choice)).tag(choice)
                    }
                }
                .accessibilityIdentifier("upload-artifact.lifetime")
                if let note = model.expiryNote() {
                    WebPublishExpiryNoteView(note: note)
                }
            } header: {
                Text("Publishing Policy [Web Publishing]")
            } footer: {
                Text(WebPublishingText.networkHint(model.networkLevel))
            }
            .disabled(model.busy != nil)

            if let errorMessage = model.errorMessage, !errorMessage.isEmpty {
                Section {
                    Label {
                        Text(errorMessage)
                            .font(Theme.Font.secondary)
                            .foregroundStyle(Theme.primaryText)
                            .fixedSize(horizontal: false, vertical: true)
                    } icon: {
                        ThemedIcon(Theme.Icon.errorFilled)
                            .foregroundStyle(Theme.danger)
                    }
                    .accessibilityIdentifier("upload-artifact.error")
                }
            }

            Section {
                actions
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets(top: Theme.Space.xs, leading: Theme.Space.flush,
                                              bottom: Theme.Space.xs, trailing: Theme.Space.flush))
            } footer: {
                if !model.hasContent {
                    Text("Choose a file or paste HTML to continue. [Web Publishing]")
                        .accessibilityIdentifier("upload-artifact.missing-content")
                }
            }
        }
        .themedGroupedPage()
        .scrollDismissesKeyboard(.interactively)
    }

    private var contentSection: some View {
        Section {
            Picker(String(localized: "Content [Web Publishing]"), selection: $model.source) {
                Text("File [Web Publishing]").tag(UploadArtifactModel.Source.file)
                Text("Paste HTML [Web Publishing]").tag(UploadArtifactModel.Source.paste)
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .disabled(model.busy != nil)
            .accessibilityIdentifier("upload-artifact.source")

            switch model.source {
            case .file:
                fileRow
            case .paste:
                htmlEditor
            }
        } header: {
            Text("Content [Web Publishing]")
        } footer: {
            if model.source == .file {
                Text("A single .html file, or a .zip with index.html and the files it uses. [Web Publishing]")
            }
        }
    }

    @ViewBuilder private var fileRow: some View {
        if let file = model.file {
            HStack(spacing: Theme.Space.m) {
                ThemedIcon(Theme.Icon.document)
                    .font(Theme.Font.heading)
                    .foregroundStyle(Theme.accent)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(file.name)
                        .font(Theme.Font.body)
                        .foregroundStyle(Theme.primaryText)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Text(WebPublishingText.formattedBytes(file.size))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer(minLength: Theme.Space.xs)
                Button {
                    Haptics.tap()
                    pickingFile = true
                } label: {
                    Text("Replace [Web Publishing]").buttonLabelLine()
                }
                .buttonStyle(.borderless)
                .accessibilityIdentifier("upload-artifact.replace-file")
                Button {
                    Haptics.tap()
                    model.removeFile()
                } label: {
                    ThemedIcon(Theme.Icon.clear)
                        .foregroundStyle(.secondary)
                        .scaledFrame(width: Theme.Size.tapTarget, height: Theme.Size.tapTarget)
                        .contentShape(.rect)
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(Text("Remove File [Web Publishing]"))
                .accessibilityIdentifier("upload-artifact.remove-file")
            }
            .disabled(model.busy != nil)
            .accessibilityIdentifier("upload-artifact.chosen-file")
        } else {
            Button {
                Haptics.tap()
                pickingFile = true
            } label: {
                Label {
                    Text("Choose HTML or ZIP File [Web Publishing]")
                        .font(Theme.Font.body)
                        .lineLimit(1)
                } icon: {
                    ThemedIcon(Theme.Icon.upload)
                }
            }
            .disabled(model.busy != nil)
            .accessibilityIdentifier("upload-artifact.choose-file")
        }
    }

    private var htmlEditor: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            ZStack(alignment: .topLeading) {
                TextEditor(text: $model.pastedHTML)
                    .font(Theme.Font.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .focused($htmlFocused)
                    .scaledFrame(minHeight: Theme.Size.box140)
                    .accessibilityLabel(Text("Page HTML [Web Publishing]"))
                    .accessibilityIdentifier("upload-artifact.html")
                if model.pastedHTML.isEmpty {
                    Text("Paste or type the page's HTML [Web Publishing]")
                        .font(Theme.Font.code)
                        .foregroundStyle(.tertiary)
                        .padding(.top, Theme.Space.s)
                        .padding(.leading, Theme.Space.xs)
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                }
            }
            if model.pastedHTML.isEmpty {
                // The system's Paste button pastes without asking for clipboard access.
                PasteButton(payloadType: String.self) { strings in
                    let text = strings.joined(separator: "\n")
                    Task { @MainActor in model.pastedHTML = text }
                }
                .buttonBorderShape(.capsule)
                .labelStyle(.titleAndIcon)
                .accessibilityIdentifier("upload-artifact.paste")
            }
        }
        .disabled(model.busy != nil)
    }

    private var actions: some View {
        StackingButtonRow(spacing: Theme.Space.s) {
            Button {
                Haptics.tap()
                htmlFocused = false
                Task { await model.preview() }
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    if model.busy == .previewing {
                        ProgressView().controlSize(.small)
                    } else {
                        ThemedIcon(Theme.Icon.view)
                    }
                    Text("Preview [Web Publishing]").buttonLabelLine()
                }
                .frame(maxWidth: .infinity)
            }
            .themedButton()
            .disabled(!model.canSubmit)
            .accessibilityIdentifier("upload-artifact.preview")

            Button {
                Haptics.tap()
                htmlFocused = false
                Task { await model.publish() }
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    if model.busy == .publishing {
                        ProgressView().controlSize(.small)
                    } else {
                        ThemedIcon(Theme.Icon.web)
                    }
                    Text("Publish [Web Publishing]").buttonLabelLine()
                }
                .frame(maxWidth: .infinity)
            }
            .themedButton(prominent: true)
            .disabled(!model.canSubmit)
            .accessibilityIdentifier("upload-artifact.submit")
        }
    }

    // MARK: - Review and result

    @ViewBuilder private var review: some View {
        if let confirm = model.confirm {
            ScrollView {
                VStack(alignment: .leading, spacing: Theme.Space.l) {
                    if model.isUpdate, !model.isPublished {
                        Text("Publishes a new version at the same link. [Web Publishing]")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    WebPublishDraftDetailBody(
                        model: confirm,
                        onOpenPreview: { target in previewTarget = target },
                        onCopyLink: copyLink,
                        onManagePages: { dismiss() }
                    )
                    if confirm.phase == .pending || confirm.isBusy {
                        WebPublishConfirmFooter(
                            model: confirm,
                            onPublished: { artifact in model.didPublish(artifact) },
                            showsDecline: false
                        )
                    }
                }
                .padding(Theme.Space.l)
            }
            .background(Theme.pageBackground)
            .navigationTitle(reviewTitle)
            .navigationBarTitleDisplayMode(.inline)
            .navigationBarBackButtonHidden(model.isPublished || confirm.isBusy)
            .toolbar {
                if model.isPublished {
                    SheetClose(id: "upload-artifact.done") { dismiss() }
                }
            }
        }
    }

    private var reviewTitle: String {
        guard model.isPublished else { return String(localized: "Review [Web Publishing]") }
        return model.isUpdate
            ? String(localized: "Version Published [Web Publishing]")
            : String(localized: "Page Published [Web Publishing]")
    }

    private func copyLink(_ raw: String) {
        #if canImport(UIKit)
        UIPasteboard.general.string = raw
        #endif
        Haptics.success()
        appModel.toast = Toast(String(localized: "Public link copied [Web Publishing]"), style: .success)
    }

    private func announcePublished(_ artifact: WebPublishing.Artifact) {
        Haptics.success()
        appModel.toast = Toast(model.isUpdate
                               ? String(localized: "Version \(artifact.currentVersion) published [Web Publishing]")
                               : String(localized: "Page published [Web Publishing]"), style: .success)
    }
}
