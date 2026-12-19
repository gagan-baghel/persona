import PersonaWire
import SwiftUI

struct ModelProfileSheetRoute: Hashable, Identifiable {
    var id: String
}

/// Model profiles section inside Settings › Models (`ModelConfigurationView`).
/// Hidden cleanly on older hubs that do not expose `/api/v1/model-profiles`.
struct ModelProfilesSection: View {
    var profiles: ModelProfilesModel
    var onSelect: (ModelProfile) -> Void
    var onCreate: (() -> Void)? = nil
    var onDeactivate: (() -> Void)? = nil
    var onRollback: () -> Void
    var onRetry: () -> Void

    var body: some View {
        if let catalog = profiles.catalog {
            Section {
                ForEach(catalog.profiles) { profile in
                    Button {
                        profiles.clearErrors()
                        onSelect(profile)
                    } label: {
                        profileRow(profile)
                    }
                    .buttonStyle(.plain)
                    .disabled(profiles.busy)
                    .accessibilityIdentifier("model-profile-row-\(profile.id)")
                }
                if let undo = catalog.rollback {
                    rollbackRow(undo, profiles: catalog.profiles)
                }
                if profiles.activeProfile != nil, let onDeactivate {
                    Button {
                        profiles.clearErrors()
                        onDeactivate()
                    } label: {
                        Label {
                            if profiles.busyAction == .deactivate {
                                ProgressView().controlSize(.small)
                            } else {
                                Text("Turn Off Active Scheme [Model Profiles]").buttonLabelLine()
                            }
                        } icon: {
                            ThemedIcon(Theme.Icon.stopLoop)
                        }
                    }
                    .disabled(profiles.busy)
                    .accessibilityIdentifier("model-profile-deactivate")
                }
                if catalog.profiles.count < ModelProfileRules.maxProfiles, let onCreate {
                    Button {
                        profiles.clearErrors()
                        onCreate()
                    } label: {
                        Label {
                            Text("New Scheme [Model Profiles]").buttonLabelLine()
                        } icon: {
                            ThemedIcon(Theme.Icon.add)
                        }
                    }
                    .disabled(profiles.busy)
                    .accessibilityIdentifier("model-profile-new-button")
                }
                if let error = profiles.actionError {
                    Label(error, systemImage: Theme.Icon.error)
                        .font(Theme.Font.label)
                        .foregroundStyle(Theme.danger)
                        .accessibilityIdentifier("model-profiles-action-error")
                }
            } header: {
                Text("Model Profiles")
            } footer: {
                Text(sectionFooter(catalog))
                    .font(Theme.Font.caption)
            }
        } else if !profiles.unsupported, let error = profiles.error {
            Section {
                Label(error, systemImage: Theme.Icon.error)
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.danger)
                Button("Retry [Components b8784c]") { onRetry() }
                    .lineLimit(1)
                    .accessibilityIdentifier("model-profiles-retry")
            } header: {
                Text("Model Profiles")
            }
        }
    }

    private func profileRow(_ profile: ModelProfile) -> some View {
        HStack(spacing: Theme.Space.m) {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                HStack(spacing: Theme.Space.s) {
                    Text(profile.displayName)
                        .font(Theme.Font.body)
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                    if profile.active {
                        Chip(text: String(localized: "Active [Model Profiles]"), look: .tint(Theme.positive), compact: true)
                    }
                }
                if let description = ModelProfilesLogic.trim(profile.description) {
                    Text(description)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                Text(changeSummary(profile))
                    .font(Theme.Font.label)
                    .foregroundStyle(profile.active && !profile.changes.isEmpty ? Theme.cautionText : .secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: Theme.Space.s)
            ThemedIcon(Theme.Icon.disclosure)
                .font(Theme.Font.caption)
                .foregroundStyle(.tertiary)
        }
        .padding(.vertical, Theme.Space.xxs)
        .contentShape(.rect)
    }

    private func rollbackRow(_ undo: ModelProfileUndo, profiles list: [ModelProfile]) -> some View {
        let targetName = ModelProfilesLogic.trim(undo.to).map { targetID in
            list.first(where: { $0.id == targetID })?.displayName ?? targetID
        } ?? String(localized: "Custom")
        return HStack(spacing: Theme.Space.m) {
            ThemedIcon(Theme.Icon.undo)
                .foregroundStyle(.secondary)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text("Roll Back [Model Profiles]")
                    .font(Theme.Font.body)
                    .lineLimit(1)
                Text(targetName)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: Theme.Space.s)
            Button {
                onRollback()
            } label: {
                if profiles.busyAction == .rollback {
                    ProgressView().controlSize(.small)
                } else {
                    Text("Roll Back [Model Profiles]").buttonLabelLine()
                }
            }
            .themedButton()
            .controlSize(.small)
            .disabled(profiles.busy)
            .accessibilityIdentifier("model-profile-rollback")
        }
        .padding(.vertical, Theme.Space.xxs)
    }

    private func changeSummary(_ profile: ModelProfile) -> String {
        profile.changes.isEmpty
            ? String(localized: "Matches current settings [Model Profiles]")
            : String(localized: "\(profile.changes.count) changes on switch [Model Profiles]")
    }

    private func sectionFooter(_ catalog: ModelProfilesCatalog) -> String {
        let base = String(localized: "Profiles group purpose bindings, launcher overrides, and Agent presets so you can switch together. Credentials are never stored in profiles.")
        if ModelProfilesLogic.trim(catalog.active) == nil {
            return base + " " + String(localized: "No profile is active yet; Agent presets are off until you apply one.")
        }
        return base
    }
}

/// Sheet hosting profile inspection, pre-apply drift preview, and interactive editing.
struct ModelProfileSheet: View {
    var profileID: String
    var profiles: ModelProfilesModel
    var purposes: [ModelPurpose]
    var providers: [ModelProvider]
    var pinnedOverrides: [ModelPurpose] = []
    var onChanged: () async -> Void
    var onClose: () -> Void

    @Environment(AppModel.self) private var app
    @State private var editing = false
    @State private var confirmingApply = false
    @State private var editRevision: Int64 = 0

    private var profile: ModelProfile? { profiles.profile(id: profileID) }

    var body: some View {
        NavigationStack {
            Group {
                if let profile {
                    ModelProfileDetailView(
                        profile: profile,
                        activeProfile: profiles.activeProfile,
                        profiles: profiles,
                        purposes: purposes,
                        providers: providers,
                        onEdit: {
                            profiles.clearErrors()
                            confirmingApply = false
                            editRevision = profiles.catalog?.revision ?? 0
                            editing = true
                        },
                        onRequestApply: { requestApply(profile) },
                        onCapture: { Task { await captureFromDetail(profile) } },
                        onDeactivate: { Task { await deactivateFromDetail() } },
                        onDelete: { Task { await deleteFromDetail(profile) } },
                        onReload: { Task { await reloadCatalog() } }
                    )
                    .pageToolbar {
                        SheetClose(disabled: profiles.busy) {
                            profiles.clearErrors()
                            onClose()
                        }
                    }
                    .navigationDestination(isPresented: $confirmingApply) {
                        if let current = profiles.profile(id: profileID) {
                            ModelProfileApplyConfirmView(
                                profile: current,
                                activeProfile: profiles.activeProfile,
                                profiles: profiles,
                                purposes: purposes,
                                providers: providers,
                                pinnedOverrides: pinnedOverrides,
                                onCaptureActiveAndApply: { active in
                                    Task { await captureActiveAndApply(active: active, target: current) }
                                },
                                onApplyDirect: { Task { await applyDirect(current) } },
                                onCaptureCurrent: { Task { await captureFromConfirm(current) } },
                                onReload: { Task { await reloadCatalog() } },
                                onCancel: {
                                    guard !profiles.busy else { return }
                                    confirmingApply = false
                                    profiles.clearErrors()
                                }
                            )
                        }
                    }
                    .navigationDestination(isPresented: $editing) {
                        if let current = profiles.profile(id: profileID) {
                            ModelProfileEditorView(
                                profile: current,
                                revision: editRevision,
                                syncKey: profiles.syncKey,
                                profiles: profiles,
                                purposes: purposes,
                                providers: providers,
                                onSave: { input in Task { await saveEdit(current, input: input) } },
                                onSaveAndApply: { input in Task { await saveAndApplyEdit(current, input: input) } },
                                onCapture: { Task { await captureFromEditor(current) } },
                                onReload: { Task { await reloadForEdit() } }
                            )
                        }
                    }
                } else {
                    EmptyStateView(
                        symbol: Theme.Icon.model,
                        title: String(localized: "Profile Not Found [Model Profiles]"),
                        message: String(localized: "Reload Model Profiles to see the latest list.")
                    )
                    .pageToolbar {
                        SheetClose { onClose() }
                    }
                }
            }
        }
        .interactiveDismissDisabled(profiles.busy)
    }

    private func requestApply(_ profile: ModelProfile) {
        guard !profiles.busy else { return }
        if ModelProfilesLogic.shouldConfirmApply(target: profile, active: profiles.activeProfile) {
            profiles.clearErrors()
            confirmingApply = true
        } else {
            Task { await applyDirect(profile) }
        }
    }

    private func applyDirect(_ profile: ModelProfile) async {
        if await profiles.apply(id: profile.id) {
            Haptics.success()
            app.toast = Toast(String(localized: "Applied \(profile.displayName) [Model Profiles]"), style: .success)
            confirmingApply = false
            editing = false
            await onChanged()
            onClose()
        } else {
            Haptics.error()
        }
    }

    private func captureFromDetail(_ profile: ModelProfile) async {
        if await profiles.capture(profile) {
            Haptics.success()
            app.toast = Toast(String(localized: "Profile updated from current configuration"), style: .success)
            await onChanged()
        } else {
            Haptics.error()
        }
    }

    private func captureFromConfirm(_ profile: ModelProfile) async {
        if await profiles.capture(profile) {
            Haptics.success()
            app.toast = Toast(String(localized: "Profile updated from current configuration"), style: .success)
            confirmingApply = false
            await onChanged()
        } else {
            Haptics.error()
        }
    }

    private func captureFromEditor(_ profile: ModelProfile) async {
        if await profiles.capture(profile, revision: editRevision) {
            Haptics.success()
            editRevision = profiles.catalog?.revision ?? editRevision
            app.toast = Toast(String(localized: "Profile updated from current configuration"), style: .success)
            await onChanged()
        } else {
            Haptics.error()
        }
    }

    private func captureActiveAndApply(active: ModelProfile, target: ModelProfile) async {
        switch await profiles.captureActiveAndApply(active: active, target: target) {
        case .applied:
            Haptics.success()
            app.toast = Toast(String(localized: "Captured current into \(active.displayName) and applied \(target.displayName)"), style: .success)
            confirmingApply = false
            editing = false
            await onChanged()
            onClose()
        case .applyFailedAfterCapture:
            Haptics.error()
            await onChanged()
        case .captureFailed:
            Haptics.error()
        }
    }

    private func saveEdit(_ profile: ModelProfile, input: ModelProfileSaveInput) async {
        if await profiles.save(id: profile.id, input: input) {
            Haptics.success()
            editRevision = profiles.catalog?.revision ?? editRevision
            editing = false
            app.toast = Toast(String(localized: "Profile saved [Model Profiles]"), style: .success)
            await onChanged()
        } else {
            Haptics.error()
        }
    }

    private func saveAndApplyEdit(_ profile: ModelProfile, input: ModelProfileSaveInput) async {
        switch await profiles.saveAndApply(id: profile.id, input: input) {
        case .applied:
            Haptics.success()
            let appliedName = profiles.profile(id: profile.id)?.displayName ?? input.name
            app.toast = Toast(String(localized: "Saved and applied \(appliedName) [Model Profiles]"), style: .success)
            confirmingApply = false
            editing = false
            await onChanged()
            onClose()
        case .applyFailedAfterSave:
            Haptics.error()
            editRevision = profiles.catalog?.revision ?? editRevision
            await onChanged()
        case .saveFailed:
            Haptics.error()
        }
    }

    private func deactivateFromDetail() async {
        if await profiles.deactivate() {
            Haptics.success()
            app.toast = Toast(String(localized: "Active scheme turned off. Live model settings unchanged."), style: .success)
            confirmingApply = false
            editing = false
            await onChanged()
            onClose()
        } else {
            Haptics.error()
        }
    }

    private func deleteFromDetail(_ profile: ModelProfile) async {
        if await profiles.delete(id: profile.id) {
            Haptics.success()
            app.toast = Toast(String(localized: "Deleted scheme \(profile.displayName) [Model Profiles]"), style: .success)
            confirmingApply = false
            editing = false
            await onChanged()
            onClose()
        } else {
            Haptics.error()
        }
    }

    private func reloadCatalog() async {
        profiles.clearErrors()
        _ = await profiles.load()
    }

    private func reloadForEdit() async {
        profiles.clearErrors()
        if let fresh = await profiles.load() {
            editRevision = fresh.revision
        }
    }
}

/// Adjacent error banner placed inside pinned bottom bars directly above Save / Apply actions.
private struct ProfileFooterErrorBanner: View {
    var error: String
    var conflict: Bool
    var reloadTitle: String
    var busy: Bool
    var errorID: String
    var onReload: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.error)
                    .font(Theme.Font.labelStrong)
                    .foregroundStyle(Theme.danger)
                Text(error)
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.danger)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier(errorID)
            }
            if conflict {
                Button(action: onReload) {
                    Text(reloadTitle).buttonLabelLine().frame(maxWidth: .infinity)
                }
                .themedButton()
                .controlSize(.small)
                .disabled(busy)
                .accessibilityIdentifier("model-profile-reload-button")
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// Detail view for one model profile: drift summary, Update from current configuration, Agent presets,
/// purpose bindings, launcher overrides, and pinned Edit / Apply controls.
struct ModelProfileDetailView: View {
    var profile: ModelProfile
    var activeProfile: ModelProfile?
    var profiles: ModelProfilesModel
    var purposes: [ModelPurpose]
    var providers: [ModelProvider]
    var onEdit: () -> Void
    var onRequestApply: () -> Void
    var onCapture: () -> Void
    var onDeactivate: (() -> Void)? = nil
    var onDelete: (() -> Void)? = nil
    var onReload: () -> Void

    @State private var confirmingDelete = false

    var body: some View {
        let describedChanges = profile.changes.map {
            ModelProfilesLogic.describeChange($0, profile: profile, purposes: purposes, providers: providers)
        }
        let sortedTiers = profile.tiers.sorted(by: { $0.key < $1.key })
        let sortedPurposes = ModelProfilesLogic.sortedPurposes(of: profile)
        let sortedLaunchers = profile.launchers.sorted(by: { $0.key < $1.key })

        SettingsForm {
            Section {
                if let description = ModelProfilesLogic.trim(profile.description) {
                    Text(description)
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
                HStack(spacing: Theme.Space.s) {
                    Text(profile.changes.isEmpty
                         ? String(localized: "Matches current settings [Model Profiles]")
                         : String(localized: "\(profile.changes.count) changes on switch [Model Profiles]"))
                        .font(Theme.Font.body)
                    Spacer(minLength: Theme.Space.s)
                    if profile.active {
                        Chip(text: String(localized: "Active [Model Profiles]"), look: .tint(Theme.positive), compact: true)
                    }
                }
                if !describedChanges.isEmpty {
                    ForEach(describedChanges) { change in
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(change.label)
                                .font(Theme.Font.secondaryStrong)
                            if let target = change.target {
                                Text(target)
                                    .font(Theme.Font.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .accessibilityIdentifier("model-profile-change-\(change.id)")
                    }
                    .accessibilityIdentifier("model-profile-changes")
                }
            }

            Section {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text(profile.active && !profile.changes.isEmpty
                         ? String(localized: "Current settings differ from this active profile. Update this profile from current configuration to keep them, or apply it again to restore it.")
                         : String(localized: "Replace this profile's purpose bindings and launcher overrides with your current configuration. Agent presets stay unchanged."))
                        .font(Theme.Font.secondary)
                        .foregroundStyle(profile.active && !profile.changes.isEmpty ? Theme.cautionText : .secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(action: onCapture) {
                        Group {
                            if profiles.busyAction == .capture {
                                ProgressView()
                            } else {
                                Text("Update from current configuration").buttonLabelLine()
                            }
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .themedButton()
                    .disabled(profiles.busy)
                    .accessibilityIdentifier("model-profile-capture-button")
                }
                .padding(.vertical, Theme.Space.xxs)
            }

            Section("Agent Presets [Model Profiles]") {
                if sortedTiers.isEmpty {
                    Text("No Agent presets defined in this profile.")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(sortedTiers, id: \.key) { name, tier in
                        let resolvedTier = profile.tiersResolved[name]
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(name).font(Theme.Font.bodyStrong)
                            let runs = ModelProfilesLogic.tierRunsSummary(tier, providers: providers, resolved: resolvedTier)
                            if !runs.isEmpty {
                                Text(runs).font(Theme.Font.caption).foregroundStyle(.secondary)
                            }
                            if let origin = resolvedTier?.originLabel, !origin.isEmpty {
                                Text(origin).font(Theme.Font.caption).foregroundStyle(.secondary)
                            }
                            if let warning = resolvedTier?.warning, !warning.isEmpty {
                                Text(warning).font(Theme.Font.caption).foregroundStyle(Theme.danger)
                            }
                            if let desc = ModelProfilesLogic.trim(tier.description) {
                                Text(desc).font(Theme.Font.label).foregroundStyle(.secondary)
                            }
                        }
                        .padding(.vertical, Theme.Space.xxs)
                    }
                }
            }

            Section("Purpose Bindings [Model Profiles]") {
                if sortedPurposes.isEmpty {
                    Text("No purpose bindings saved in this profile.")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(sortedPurposes, id: \.id) { id, binding in
                        let resolvedPurpose = profile.purposesResolved[id]
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(ModelProfilesLogic.purposeLabel(id, purposes: purposes))
                                .font(Theme.Font.body)
                            Text(ModelProfilesLogic.purposeSummary(binding, providers: providers, resolved: resolvedPurpose))
                                .font(Theme.Font.caption)
                                .foregroundStyle(.secondary)
                            if let origin = resolvedPurpose?.originLabel, !origin.isEmpty {
                                Text(origin)
                                    .font(Theme.Font.caption)
                                    .foregroundStyle(.secondary)
                            }
                            if let warning = resolvedPurpose?.warning, !warning.isEmpty {
                                Text(warning)
                                    .font(Theme.Font.caption)
                                    .foregroundStyle(Theme.danger)
                            }
                        }
                        .padding(.vertical, Theme.Space.xxs)
                    }
                }
            }

            Section("Launcher Overrides [Model Profiles]") {
                if sortedLaunchers.isEmpty {
                    Text("No managed launcher overrides in this profile.")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(sortedLaunchers, id: \.key) { name, models in
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(ModelProfilesLogic.launcherDisplayName(name, providers: providers))
                                .font(Theme.Font.body)
                            ForEach(models.entries, id: \.field) { entry in
                                let shown = entry.value.isEmpty
                                    ? String(localized: "Clear (use default) [Model Profiles]")
                                    : (entry.field == "effort" ? ModelProfilesLogic.effortLabel(entry.value) : entry.value)
                                Text("\(ModelProfilesLogic.launcherFieldLabel(entry.field)): \(shown)")
                                    .font(Theme.Font.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .padding(.vertical, Theme.Space.xxs)
                    }
                }
            }
        }
        .themedPage()
        .detailTitle(profile.displayName)
        .navigationBarTitleDisplayMode(.inline)
        .safeAreaInset(edge: .bottom, spacing: Theme.Space.flush) { detailFooter }
        .alert(String(localized: "Delete \(profile.displayName)? [Model Profiles]"), isPresented: $confirmingDelete) {
            Button(String(localized: "Delete [Model Profiles]"), role: .destructive) {
                onDelete?()
            }
            .accessibilityIdentifier("model-profile-delete-confirm")
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(profile.active
                 ? String(localized: "This will permanently remove the active scheme \(profile.displayName) and turn off its Agent presets. Your current live model settings will stay unchanged.")
                 : String(localized: "This will permanently remove the saved scheme \(profile.displayName). Your current live model settings will stay unchanged."))
        }
    }

    private var detailFooter: some View {
        VStack(spacing: Theme.Space.s) {
            if let error = profiles.displayedError {
                ProfileFooterErrorBanner(
                    error: error,
                    conflict: profiles.conflict,
                    reloadTitle: String(localized: "Reload [Lark Chat Pins View 7bdd5c]"),
                    busy: profiles.busy,
                    errorID: "model-profile-action-error",
                    onReload: onReload
                )
            }
            StackingButtonRow(spacing: Theme.Space.s, stackedSpacing: Theme.Space.s) {
                Button(action: onEdit) {
                    Text("Edit").buttonLabelLine().frame(maxWidth: .infinity)
                }
                .themedButton()
                .disabled(profiles.busy)
                .accessibilityIdentifier("model-profile-edit-button")

                Button(action: onRequestApply) {
                    Group {
                        if profiles.busyAction == .apply {
                            ProgressView()
                        } else {
                            Text("Apply Profile [Model Profiles]").buttonLabelLine()
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .disabled(profiles.busy)
                .accessibilityIdentifier("model-profile-apply-button")
            }
            if (profile.active && onDeactivate != nil) || onDelete != nil {
                StackingButtonRow(spacing: Theme.Space.s, stackedSpacing: Theme.Space.s) {
                    if profile.active, let onDeactivate {
                        Button(action: onDeactivate) {
                            Group {
                                if profiles.busyAction == .deactivate {
                                    ProgressView()
                                } else {
                                    Text("Turn Off Scheme [Model Profiles]").buttonLabelLine()
                                }
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .themedButton()
                        .disabled(profiles.busy)
                        .accessibilityIdentifier("model-profile-detail-deactivate")
                    }
                    if onDelete != nil {
                        Button(role: .destructive) {
                            confirmingDelete = true
                        } label: {
                            Group {
                                if profiles.busyAction == .delete {
                                    ProgressView()
                                } else {
                                    Text("Delete [Model Profiles]").buttonLabelLine()
                                }
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .themedButton()
                        .disabled(profiles.busy)
                        .accessibilityIdentifier("model-profile-detail-delete")
                    }
                }
            }
        }
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.s)
        .background(Theme.groupedPage)
        .overlay(alignment: .top) { Divider() }
        .accessibilityIdentifier("model-profile-detail-footer")
    }
}

/// Pre-apply drift preview screen: names every purpose / launcher field that will change and offers
/// capturing current configuration into the active profile before switching.
struct ModelProfileApplyConfirmView: View {
    var profile: ModelProfile
    var activeProfile: ModelProfile?
    var profiles: ModelProfilesModel
    var purposes: [ModelPurpose]
    var providers: [ModelProvider]
    var pinnedOverrides: [ModelPurpose] = []
    var onCaptureActiveAndApply: (ModelProfile) -> Void
    var onApplyDirect: () -> Void
    var onCaptureCurrent: () -> Void
    var onReload: () -> Void
    var onCancel: () -> Void

    var body: some View {
        let drift = ModelProfilesLogic.applyDrift(target: profile, active: activeProfile)
        let targetChanges = drift.targetChanges.map {
            ModelProfilesLogic.describeChange($0, profile: profile, purposes: purposes, providers: providers)
        }
        let activeChanges = drift.activeDrift.map {
            ModelProfilesLogic.describeChange($0, profile: nil, purposes: purposes, providers: providers)
        }

        SettingsForm {
            if !targetChanges.isEmpty {
                Section {
                    ForEach(targetChanges) { change in
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(change.label)
                                .font(Theme.Font.bodyStrong)
                            if let target = change.target {
                                Text(target)
                                    .font(Theme.Font.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .padding(.vertical, Theme.Space.xxs)
                    }
                } header: {
                    Text(profile.active
                         ? String(localized: "Applying \(profile.displayName) again will overwrite your current live changes for these fields:")
                         : String(localized: "Applying \(profile.displayName) will update these fields in your current configuration:"))
                        .textCase(nil)
                        .font(Theme.Font.secondary)
                }
                .accessibilityIdentifier("model-profile-apply-drift-list")
            } else if let activeProfile, !activeChanges.isEmpty {
                Section {
                    Text("Switching to \(profile.displayName) matches your current settings, but \(activeProfile.displayName) still has unsaved changes:")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
            }

            if drift.canCaptureActiveFirst, let activeProfile {
                if drift.hasActiveDrift {
                    Section {
                        VStack(alignment: .leading, spacing: Theme.Space.s) {
                            Label {
                                Text("Your current configuration differs from the active profile (\(activeProfile.displayName)). Capture it first so switching back does not overwrite these fields:")
                                    .font(Theme.Font.secondary)
                                    .foregroundStyle(Theme.cautionText)
                                    .fixedSize(horizontal: false, vertical: true)
                            } icon: {
                                ThemedIcon(Theme.Icon.error)
                                    .foregroundStyle(Theme.caution)
                            }
                            ForEach(activeChanges) { change in
                                Text(change.label)
                                    .font(Theme.Font.secondaryStrong)
                            }
                        }
                        .padding(.vertical, Theme.Space.xxs)
                        .accessibilityIdentifier("model-profile-active-drift-notice")
                    }
                } else {
                    Section {
                        Text("You can also capture the current configuration into \(activeProfile.displayName) before switching.")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }

            if !pinnedOverrides.isEmpty {
                Section {
                    Text(String(localized: "Separately pinned (unchanged on switch): \(pinnedOverrides.map(\.name).joined(separator: " · "))"))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("model-profile-apply-pinned-notice")
                }
            }
        }
        .themedPage()
        .detailTitle(String(localized: "Apply \(profile.displayName)? [Model Profiles]"))
        .navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden(profiles.busy)
        .safeAreaInset(edge: .bottom, spacing: Theme.Space.flush) { confirmFooter(drift: drift) }
        .accessibilityIdentifier("model-profile-apply-confirm")
    }

    private func confirmFooter(drift: ProfileApplyDrift) -> some View {
        VStack(spacing: Theme.Space.s) {
            if let error = profiles.displayedError {
                ProfileFooterErrorBanner(
                    error: error,
                    conflict: profiles.conflict,
                    reloadTitle: String(localized: "Reload [Lark Chat Pins View 7bdd5c]"),
                    busy: profiles.busy,
                    errorID: "model-profile-action-error",
                    onReload: onReload
                )
            }
            if drift.canCaptureActiveFirst, let activeProfile {
                if drift.hasActiveDrift {
                    captureActiveButton(activeProfile, prominent: true)
                    applyDirectButton(prominent: false)
                } else {
                    applyDirectButton(prominent: true)
                    captureActiveButton(activeProfile, prominent: false)
                }
            } else if profile.active {
                Button(action: onCaptureCurrent) {
                    Group {
                        if profiles.busyAction == .capture {
                            ProgressView()
                        } else {
                            Text("Update from current configuration").buttonLabelLine()
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .disabled(profiles.busy)
                .accessibilityIdentifier("model-profile-confirm-capture")

                applyDirectButton(prominent: false)
            } else {
                applyDirectButton(prominent: true)
            }

            Button(action: onCancel) {
                Text("Cancel").buttonLabelLine().frame(maxWidth: .infinity)
            }
            .themedButton()
            .disabled(profiles.busy)
            .accessibilityIdentifier("model-profile-confirm-cancel")
        }
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.s)
        .background(Theme.groupedPage)
        .overlay(alignment: .top) { Divider() }
        .accessibilityIdentifier("model-profile-confirm-footer")
    }

    private func captureActiveButton(_ activeProfile: ModelProfile, prominent: Bool) -> some View {
        Button {
            onCaptureActiveAndApply(activeProfile)
        } label: {
            Group {
                if profiles.busyAction == .captureAndApply {
                    ProgressView()
                } else {
                    Text("Capture current into \(activeProfile.displayName) first").buttonLabelLine()
                }
            }
            .frame(maxWidth: .infinity)
        }
        .themedButton(prominent: prominent)
        .disabled(profiles.busy)
        .accessibilityIdentifier("model-profile-capture-and-apply")
    }

    private func applyDirectButton(prominent: Bool) -> some View {
        Button(action: onApplyDirect) {
            Group {
                if profiles.busyAction == .apply {
                    ProgressView()
                } else {
                    Text("Apply directly [Model Profiles]").buttonLabelLine()
                }
            }
            .frame(maxWidth: .infinity)
        }
        .themedButton(prominent: prominent)
        .disabled(profiles.busy)
        .accessibilityIdentifier("model-profile-apply-direct")
    }
}

private struct ProfileModelRequest: Equatable {
    var key: String
    var providerID: String
    var machineID: String?
    var isAPI: Bool
}

/// Interactive profile editor (name, description, purpose bindings, Agent presets/tiers) with
/// Update from current configuration and pinned Save bar holding adjacent validation & save errors.
struct ModelProfileEditorView: View {
    var profile: ModelProfile
    var revision: Int64
    var syncKey: Int
    var profiles: ModelProfilesModel
    var purposes: [ModelPurpose]
    var providers: [ModelProvider]
    var onSave: (ModelProfileSaveInput) -> Void
    var onSaveAndApply: ((ModelProfileSaveInput) -> Void)? = nil
    var onCapture: () -> Void
    var onReload: () -> Void

    @State private var draft = ModelProfileDraft()
    @State private var initialDraft = ModelProfileDraft()
    @State private var syncedToken = ""
    @State private var tierCounter = 0
    @State private var modelLists: [String: LauncherModels] = [:]
    @State private var loadingModelKeys: Set<String> = []
    @State private var modelListErrors: [String: String] = [:]

    private var currentToken: String { "\(profile.id):\(revision):\(syncKey)" }

    private var hasInvalidPurposeModel: Bool {
        draft.purposeOrder.contains { id in
            guard let entry = draft.purposes[id], entry.included else { return false }
            let cleaned = ModelID.cleaned(entry.model)
            guard !cleaned.isEmpty else { return false }
            let initial = ModelID.cleaned(initialDraft.purposes[id]?.model ?? "")
            return cleaned != initial && !ModelID.isValid(cleaned)
        }
    }

    var body: some View {
        let problems = ModelProfilesLogic.draftProblems(draft, providers: providers, purposes: purposes,
                                                        resolvedPurposes: profile.purposesResolved)
        let dirty = ModelProfilesLogic.isDraftDirty(draft, original: initialDraft)
        let canSave = !profiles.busy && !profiles.conflict && problems.isEmpty && !hasInvalidPurposeModel && dirty
        let hubSupportsPermissionMode = ModelProfileRules.hubSupportsPermissionMode(purposes: purposes)
        let launcherProviders = providers.filter { $0.kind == "launcher" && $0.id.hasPrefix("launcher.") && $0.hidden != true }

        SettingsForm {
            Section {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text(profile.active
                         ? String(localized: "Saving updates this active profile. Agent presets apply on the next Agent start; purpose and launcher changes take effect when you apply this profile again. Credentials are never shown or modified here.")
                         : String(localized: "Saving updates this profile template without changing your active models. Apply the profile afterwards to switch. Credentials are never shown or modified here."))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(action: onCapture) {
                        Group {
                            if profiles.busyAction == .capture {
                                ProgressView()
                            } else {
                                Text("Update from current configuration").buttonLabelLine()
                            }
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .themedButton()
                    .disabled(profiles.busy)
                    .accessibilityIdentifier("model-profile-editor-capture-button")
                }
                .padding(.vertical, Theme.Space.xxs)
            }

            Section("Profile Details [Model Profiles]") {
                TextField(String(localized: "Name"), text: $draft.name)
                    .disabled(profiles.busy)
                    .accessibilityIdentifier("model-profile-name-field")
                TextField(String(localized: "Description [Model Profiles]"), text: $draft.description)
                    .disabled(profiles.busy)
                    .accessibilityIdentifier("model-profile-description-field")
            }

            Section {
                ForEach(draft.purposeOrder, id: \.self) { purposeID in
                    purposeSectionRows(purposeID: purposeID, hubSupportsPermissionMode: hubSupportsPermissionMode)
                }
            } header: {
                Text("Purpose Bindings [Model Profiles]")
            } footer: {
                Text("Enabled categories are written when switching to this profile; disabled ones stay untouched.")
                    .font(Theme.Font.caption)
            }
            .disabled(profiles.busy)

            Section {
                if draft.tiers.isEmpty {
                    Text("No Agent presets defined in this profile.")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach($draft.tiers) { $tier in
                        tierEditorGroup(tier: $tier, launcherProviders: launcherProviders,
                                        hubSupportsPermissionMode: hubSupportsPermissionMode)
                    }
                }
                Button {
                    guard draft.tiers.count < ModelProfileRules.maxTiers else { return }
                    tierCounter += 1
                    let defaultLauncher = launcherProviders.first.map { String($0.id.dropFirst("launcher.".count)) } ?? "claude"
                    draft.tiers.append(ModelProfileTierDraft(id: "new-tier-\(tierCounter)", launcher: defaultLauncher))
                } label: {
                    Label("Add Agent Preset [Model Profiles]", systemImage: Theme.Icon.add).lineLimit(1)
                }
                .disabled(profiles.busy || draft.tiers.count >= ModelProfileRules.maxTiers)
                .accessibilityIdentifier("model-profile-add-tier")
            } header: {
                Text("Agent Presets (\(draft.tiers.count)/\(ModelProfileRules.maxTiers)) [Model Profiles]")
            } footer: {
                Text("Named launch presets for Agents. Only the active profile's presets are used.")
                    .font(Theme.Font.caption)
            }
            .disabled(profiles.busy)
        }
        .themedPage()
        .detailTitle(String(localized: "Edit \(profile.displayName) [Model Profiles]"))
        .navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden(profiles.busy)
        .safeAreaInset(edge: .bottom, spacing: Theme.Space.flush) {
            saveBar(problems: problems, canSave: canSave)
        }
        .task(id: currentToken) { syncDraftIfNeeded() }
        .task(id: neededModelRequests.map(\.key)) { await loadMissingModelLists() }
        .accessibilityIdentifier("model-profile-editor")
    }

    private func syncDraftIfNeeded() {
        guard syncedToken != currentToken else { return }
        let loaded = ModelProfilesLogic.profileToDraft(profile, catalogPurposeIDs: purposes.map(\.id))
        initialDraft = loaded
        draft = loaded
        syncedToken = currentToken
    }

    @ViewBuilder
    private func purposeSectionRows(purposeID: String, hubSupportsPermissionMode: Bool) -> some View {
        let entry = draft.purposes[purposeID] ?? ModelProfilePurposeDraft()
        let catalogPurpose = purposes.first { $0.id == purposeID }
        let showPermissionMode = ModelProfileRules.showsPurposePermissionMode(
            purposeID: purposeID,
            currentValue: entry.permissionMode,
            catalogPurpose: catalogPurpose,
            hubSupportsPermissionMode: hubSupportsPermissionMode
        )

        Toggle(isOn: Binding(
            get: { draft.purposes[purposeID]?.included ?? false },
            set: { included in updatePurpose(purposeID) { $0.included = included } }
        )) {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(ModelProfilesLogic.purposeLabel(purposeID, purposes: purposes))
                    .font(Theme.Font.body)
                Text(entry.included
                     ? String(localized: "Updated on switch [Model Profiles]")
                     : String(localized: "Left unchanged [Model Profiles]"))
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .accessibilityIdentifier("model-profile-purpose-toggle-\(purposeID)")

        if entry.included {
            let candidates = ModelProfilesLogic.candidateProviders(
                for: purposeID,
                purposes: purposes,
                providers: providers,
                currentProvider: entry.provider
            )
            Picker("Model Providers", selection: Binding(
                get: { draft.purposes[purposeID]?.provider ?? "" },
                set: { next in
                    updatePurpose(purposeID) {
                        guard $0.provider != next else { return }
                        $0.provider = next
                        $0.model = ""
                        $0.effort = ""
                        $0.orchestrator = nil
                        $0.permissionMode = ""
                    }
                }
            )) {
                Text("Follow default [Model Profiles]").tag("")
                ForEach(candidates) { provider in
                    Text(provider.name).tag(provider.id)
                }
                if !entry.provider.isEmpty && !candidates.contains(where: { $0.id == entry.provider }) {
                    Text(entry.provider).tag(entry.provider)
                }
            }
            .lineLimit(1)

            let request = purposeModelRequest(purposeID, entry: entry)
            let resolvedPurpose = (entry.provider.isEmpty || entry.provider == profile.purposesResolved[purposeID]?.provider)
                ? profile.purposesResolved[purposeID] : nil
            let inheritedModel = entry.provider.isEmpty
                ? (catalogPurpose?.effective.model ?? resolvedPurpose?.model ?? "")
                : (providers.first(where: { $0.id == entry.provider })?.model ?? resolvedPurpose?.model ?? "")
            profileModelField(
                request: request,
                model: Binding(
                    get: { draft.purposes[purposeID]?.model ?? "" },
                    set: { next in
                        updatePurpose(purposeID) {
                            $0.model = next
                            if OrchestratorModelLogic.isOrchestratorModelID(next) {
                                $0.effort = ""
                            } else if !next.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                $0.orchestrator = nil
                            }
                        }
                    }
                ),
                inheritedModel: inheritedModel,
                defaultLabel: String(localized: "Follow default [Model Profiles]"),
                accessibilityPrefix: "purpose-model-\(purposeID)"
            )

            let effortModel = entry.model.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? inheritedModel : entry.model
            let purposeList = request.flatMap { modelLists[$0.key] }
            let activeProviderID = ModelProfilesLogic.effortProviderID(entry.provider, purpose: catalogPurpose, resolved: resolvedPurpose)
            let activeProvider = providers.first(where: { $0.id == activeProviderID })
            let isAgyProvider = activeProviderID == "launcher.agy" || activeProvider?.agent == "agy"
            let purposeIsOrch = isAgyProvider && OrchestratorModelLogic.isOrchestratorModelID(effortModel)
            if purposeIsOrch {
                let orchDefaults = OrchestratorModelLogic.resolveRoleDefaults(
                    models: purposeList?.models ?? [],
                    selectedModel: effortModel,
                    inherited: entry.provider.isEmpty ? (catalogPurpose?.effective.orchestrator ?? resolvedPurpose?.orchestrator) : nil,
                    localDefault: purposeList?.localDefault?.orchestrator
                )
                OrchestratorPickerSection(
                    value: Binding(
                        get: { draft.purposes[purposeID]?.orchestrator },
                        set: { next in updatePurpose(purposeID) { $0.orchestrator = next } }
                    ),
                    models: purposeList?.models ?? [],
                    defaults: orchDefaults,
                    accessibilityPrefix: "purpose-orchestrator-\(purposeID)"
                )
            } else {
                let agent = ModelProfilesLogic.effortAgent(providerID: activeProviderID, provider: activeProvider,
                                                           purposeKind: catalogPurpose?.kind, catalog: purposeList)
                let purposeEfforts = ModelConfigurationModel.filteredEffortLevels(
                    for: effortModel,
                    in: purposeList,
                    resolved: resolvedPurpose,
                    currentEffort: entry.effort,
                    allowOff: catalogPurpose?.kind == "api" || purposeID == "inbox.triage",
                    fallbackEfforts: ModelProfilesLogic.defaultEffortLevels(agent: agent, purposeKind: catalogPurpose?.kind)
                )
                let defaultPurposeEffort = ModelConfigurationModel.resolvedDefaultEffort(
                    for: effortModel,
                    in: purposeList,
                    resolved: resolvedPurpose
                )
                Picker("Thinking Effort", selection: Binding(
                    get: { draft.purposes[purposeID]?.effort ?? "" },
                    set: { next in updatePurpose(purposeID) { $0.effort = next } }
                )) {
                    Text(defaultPurposeEffort.flatMap(ModelConfigurationModel.resolvedEffortDisplay).map { String(localized: "Follow default (\($0))") }
                         ?? String(localized: "Follow default [Model Profiles]")).tag("")
                    ForEach(purposeEfforts, id: \.self) { level in
                        Text(ModelConfigurationModel.resolvedEffortDisplay(level) ?? level).tag(level)
                    }
                }
                .lineLimit(1)
            }

            if showPermissionMode {
                Picker("Permission Mode", selection: Binding(
                    get: { draft.purposes[purposeID]?.permissionMode ?? "" },
                    set: { next in updatePurpose(purposeID) { $0.permissionMode = next } }
                )) {
                    Text("Follow default [Model Profiles]").tag("")
                    ForEach(ModelProfileRules.permissionModes, id: \.self) { mode in
                        Text(ModelProfilesLogic.permissionModeLabel(mode)).tag(mode)
                    }
                }
                .lineLimit(1)
                .accessibilityIdentifier("purpose-permission-mode-\(purposeID)")
            }
        }
    }

    @ViewBuilder
    private func tierEditorGroup(tier: Binding<ModelProfileTierDraft>, launcherProviders: [ModelProvider],
                                 hubSupportsPermissionMode: Bool) -> some View {
        let current = tier.wrappedValue
        let showPermissionMode = ModelProfileRules.showsTierPermissionMode(
            currentValue: current.permissionMode,
            hubSupportsPermissionMode: hubSupportsPermissionMode
        )
        let launcherOptions = tierLauncherOptions(launcherProviders: launcherProviders, current: current.launcher)

        VStack(alignment: .leading, spacing: Theme.Space.s) {
            TextField(String(localized: "Preset name (e.g. strong, fast) [Model Profiles]"), text: tier.name)
                .font(Theme.Font.body.monospaced())
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .accessibilityIdentifier("tier-name-\(current.id)")

            Picker("Launcher [Model Profiles]", selection: Binding(
                get: { tier.wrappedValue.launcher },
                set: { next in
                    guard tier.wrappedValue.launcher != next else { return }
                    tier.wrappedValue.launcher = next
                    tier.wrappedValue.model = ""
                    tier.wrappedValue.effort = ""
                    tier.wrappedValue.orchestrator = nil
                    tier.wrappedValue.permissionMode = ""
                }
            )) {
                ForEach(launcherOptions, id: \.id) { option in
                    Text(option.title).tag(option.id)
                }
            }
            .lineLimit(1)

            let tierRequest = tierModelRequest(current.launcher)
            let tierKeyResolved = current.originalName ?? current.name
            let tierResolved = profile.tiersResolved[tierKeyResolved]?.provider == "launcher.\(current.launcher)"
                ? profile.tiersResolved[tierKeyResolved] : nil
            let tierDefaultModel = providers.first(where: { $0.id == "launcher.\(current.launcher)" })?.model ?? tierResolved?.model ?? ""
            let tierModelBinding = Binding<String>(
                get: { tier.wrappedValue.model },
                set: { next in
                    tier.wrappedValue.model = next
                    if OrchestratorModelLogic.isOrchestratorModelID(next) {
                        tier.wrappedValue.effort = ""
                    } else if !next.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        tier.wrappedValue.orchestrator = nil
                    }
                }
            )
            profileModelField(
                request: tierRequest,
                model: tierModelBinding,
                inheritedModel: tierDefaultModel,
                defaultLabel: String(localized: "Follow default [Model Profiles]"),
                accessibilityPrefix: "tier-model-\(current.id)"
            )

            let tierEffortModel = current.model.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? tierDefaultModel : current.model
            let tierList = tierRequest.flatMap { modelLists[$0.key] }
            let tierProvider = providers.first(where: { $0.id == "launcher.\(current.launcher)" })
            let isAgyTier = current.launcher == "agy" || tierProvider?.agent == "agy"
            let tierIsOrch = isAgyTier && OrchestratorModelLogic.isOrchestratorModelID(tierEffortModel)
            if tierIsOrch {
                let tierOrchDefaults = OrchestratorModelLogic.resolveRoleDefaults(
                    models: tierList?.models ?? [],
                    selectedModel: tierEffortModel,
                    localDefault: tierList?.localDefault?.orchestrator
                )
                OrchestratorPickerSection(
                    value: tier.orchestrator,
                    models: tierList?.models ?? [],
                    defaults: tierOrchDefaults,
                    accessibilityPrefix: "tier-orchestrator-\(current.id)"
                )
            } else {
                let agent = ModelProfilesLogic.effortAgent(providerID: "launcher.\(current.launcher)", provider: tierProvider, catalog: tierList)
                let tierEfforts = ModelConfigurationModel.filteredEffortLevels(
                    for: tierEffortModel,
                    in: tierList,
                    resolved: tierResolved,
                    currentEffort: current.effort,
                    fallbackEfforts: ModelProfilesLogic.defaultEffortLevels(agent: agent)
                )
                let tierDefaultEffort = ModelConfigurationModel.resolvedDefaultEffort(
                    for: tierEffortModel,
                    in: tierList,
                    resolved: tierResolved
                )
                Picker("Thinking Effort", selection: tier.effort) {
                    Text(tierDefaultEffort.flatMap(ModelConfigurationModel.resolvedEffortDisplay).map { String(localized: "Follow default (\($0))") }
                         ?? String(localized: "Follow default [Model Profiles]")).tag("")
                    ForEach(tierEfforts, id: \.self) { level in
                        Text(ModelConfigurationModel.resolvedEffortDisplay(level) ?? level).tag(level)
                    }
                }
                .lineLimit(1)
            }

            Picker("Speed [Model Profiles]", selection: Binding(
                get: { tier.wrappedValue.speed == "standard" ? "" : tier.wrappedValue.speed },
                set: { tier.wrappedValue.speed = $0 }
            )) {
                ForEach(ModelProfileRules.tierSpeeds, id: \.self) { speed in
                    Text(ModelProfilesLogic.tierSpeedLabel(speed)).tag(speed)
                }
            }
            .lineLimit(1)

            if showPermissionMode {
                Picker("Permission Mode", selection: tier.permissionMode) {
                    Text("Follow default [Model Profiles]").tag("")
                    ForEach(ModelProfileRules.permissionModes, id: \.self) { mode in
                        Text(ModelProfilesLogic.permissionModeLabel(mode)).tag(mode)
                    }
                }
                .lineLimit(1)
                .accessibilityIdentifier("tier-permission-mode-\(current.id)")
            }

            TextField(String(localized: "When to use this preset [Model Profiles]"), text: tier.description)

            Button(role: .destructive) {
                draft.tiers.removeAll { $0.id == current.id }
            } label: {
                Label("Remove Preset [Model Profiles]", systemImage: Theme.Icon.delete).lineLimit(1)
            }
            .font(Theme.Font.label)
        }
        .padding(.vertical, Theme.Space.xs)
    }

    private func tierLauncherOptions(launcherProviders: [ModelProvider], current: String) -> [(id: String, title: String)] {
        var list = launcherProviders.map { (id: String($0.id.dropFirst("launcher.".count)), title: $0.name) }
        if !list.contains(where: { $0.id == "claude" }) {
            list.append((id: "claude", title: "Claude Code"))
        }
        let trimmed = current.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty && !list.contains(where: { $0.id == trimmed }) {
            list.append((id: trimmed, title: trimmed))
        }
        return list
    }

    private func saveBar(problems: [String], canSave: Bool) -> some View {
        VStack(spacing: Theme.Space.s) {
            if !problems.isEmpty {
                ScrollView {
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        ForEach(problems, id: \.self) { problem in
                            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                                ThemedIcon(Theme.Icon.error)
                                    .font(Theme.Font.labelStrong)
                                    .foregroundStyle(Theme.danger)
                                Text(problem)
                                    .font(Theme.Font.label)
                                    .foregroundStyle(Theme.danger)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: Theme.Size.box120)
                .accessibilityIdentifier("model-profile-editor-problems")
            }

            if let error = profiles.displayedError {
                ProfileFooterErrorBanner(
                    error: error,
                    conflict: profiles.conflict,
                    reloadTitle: String(localized: "Reload (discard edits) [Model Profiles]"),
                    busy: profiles.busy,
                    errorID: "model-profile-save-error",
                    onReload: onReload
                )
            }

            if profile.active, let onSaveAndApply {
                Button {
                    guard canSave else { return }
                    onSaveAndApply(ModelProfilesLogic.draftToSaveInput(draft, revision: revision))
                } label: {
                    Group {
                        if profiles.busyAction == .saveAndApply {
                            ProgressView()
                        } else {
                            Text("Save & Apply").buttonLabelLine()
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .disabled(!canSave)
                .accessibilityIdentifier("model-profile-save-and-apply-button")

                Button {
                    guard canSave else { return }
                    onSave(ModelProfilesLogic.draftToSaveInput(draft, revision: revision))
                } label: {
                    Group {
                        if profiles.busyAction == .save {
                            ProgressView()
                        } else {
                            Text("Save Template Only [Model Profiles]").buttonLabelLine()
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
                .themedButton()
                .disabled(!canSave)
                .accessibilityIdentifier("model-profile-save-button")
            } else {
                Button {
                    guard canSave else { return }
                    onSave(ModelProfilesLogic.draftToSaveInput(draft, revision: revision))
                } label: {
                    Group {
                        if profiles.busyAction == .save {
                            ProgressView()
                        } else {
                            Text("Save").buttonLabelLine()
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
                .themedButton(prominent: true)
                .disabled(!canSave)
                .accessibilityIdentifier("model-profile-save-button")
            }
        }
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.s)
        .background(Theme.groupedPage)
        .overlay(alignment: .top) { Divider() }
        .accessibilityIdentifier("model-profile-editor-save-bar")
    }

    private func updatePurpose(_ id: String, _ mutate: (inout ModelProfilePurposeDraft) -> Void) {
        var entry = draft.purposes[id] ?? ModelProfilePurposeDraft()
        mutate(&entry)
        draft.purposes[id] = entry
    }

    private func purposeModelRequest(_ purposeID: String, entry: ModelProfilePurposeDraft) -> ProfileModelRequest? {
        let catalogPurpose = purposes.first { $0.id == purposeID }
        if catalogPurpose?.kind == "plugin" { return nil }
        let providerID = entry.provider.isEmpty ? (catalogPurpose?.effective.provider ?? "") : entry.provider
        guard let provider = providers.first(where: { $0.id == providerID }) else { return nil }
        guard provider.kind == "launcher" || (provider.kind == "api" && provider.id.hasPrefix("launcher.")) else { return nil }
        let machine = catalogPurpose?.machineID
        return ProfileModelRequest(
            key: "\(provider.id)|\(machine ?? "")",
            providerID: provider.id,
            machineID: machine,
            isAPI: provider.kind == "api"
        )
    }

    private func tierModelRequest(_ launcher: String) -> ProfileModelRequest? {
        let trimmed = launcher.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let providerID = "launcher.\(trimmed)"
        let provider = providers.first { $0.id == providerID }
        return ProfileModelRequest(
            key: "\(providerID)|",
            providerID: providerID,
            machineID: nil,
            isAPI: provider?.kind == "api"
        )
    }

    private var neededModelRequests: [ProfileModelRequest] {
        var out: [ProfileModelRequest] = []
        var seen: Set<String> = []
        for id in draft.purposeOrder {
            guard let entry = draft.purposes[id], entry.included,
                  let req = purposeModelRequest(id, entry: entry), seen.insert(req.key).inserted else { continue }
            out.append(req)
        }
        for tier in draft.tiers {
            guard let req = tierModelRequest(tier.launcher), seen.insert(req.key).inserted else { continue }
            out.append(req)
        }
        return out
    }

    private func loadMissingModelLists() async {
        for req in neededModelRequests where modelLists[req.key] == nil && modelListErrors[req.key] == nil && !loadingModelKeys.contains(req.key) {
            await loadModelList(req, refresh: false)
        }
    }

    private func loadModelList(_ req: ProfileModelRequest, refresh: Bool) async {
        guard !loadingModelKeys.contains(req.key) else { return }
        guard let api = profiles.requestAPI else { return }
        loadingModelKeys.insert(req.key)
        modelListErrors[req.key] = nil
        defer { loadingModelKeys.remove(req.key) }
        do {
            let list: LauncherModels?
            if req.isAPI {
                list = try await api.discoverSavedProviderModels(name: String(req.providerID.dropFirst("launcher.".count)))
            } else {
                list = try await api.providerModels(req.providerID, refresh: refresh, machine: req.machineID)
            }
            if !Task.isCancelled, let list {
                modelLists[req.key] = list
            }
        } catch {
            if !Task.isCancelled {
                modelListErrors[req.key] = error.shown
            }
        }
    }

    private func profileModelField(
        request: ProfileModelRequest?,
        model: Binding<String>,
        inheritedModel: String,
        defaultLabel: String,
        accessibilityPrefix: String
    ) -> some View {
        SettingsLauncherModelField(
            list: request.flatMap { modelLists[$0.key] },
            loading: request.map { loadingModelKeys.contains($0.key) } ?? false,
            error: request.flatMap { modelListErrors[$0.key] },
            model: model,
            inheritedModel: inheritedModel,
            defaultLabel: defaultLabel,
            accessibilityPrefix: accessibilityPrefix,
            refresh: {
                if let request { await loadModelList(request, refresh: true) }
            }
        )
    }
}

/// Model binding row shared by the profile and collaboration role editors.
struct SettingsLauncherModelField: View {
    var list: LauncherModels?
    var loading: Bool
    var error: String?
    @Binding var model: String
    var inheritedModel: String
    var defaultLabel: String
    var accessibilityPrefix: String
    var refresh: () async -> Void

    var body: some View {
        if let list, let locked = list.locked {
            LabeledContent("Model [Model Configuration View 7986d5]") {
                VStack(alignment: .trailing, spacing: Theme.Space.xxs) {
                    HStack(spacing: Theme.Space.xs) {
                        Text(model.isEmpty ? defaultLabel : model).lineLimit(1)
                        ThemedIcon(Theme.Icon.locked).foregroundStyle(.secondary)
                    }
                    Text(locked).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(2)
                }
            }
            .accessibilityIdentifier("\(accessibilityPrefix)-locked")
        } else if let list, !list.models.isEmpty {
            let choice = LauncherModelChoice(
                list: list,
                picked: model,
                configured: inheritedModel,
                configuredLabel: defaultLabel
            )
            let footer: String = list.agent == "api"
                ? String(localized: "Leave empty to use this provider's default model.")
                : String(localized: "Leave empty to use this provider's default model. The list matches what you see when you type /model in the terminal\(list.machine.map { String(localized: " (from \($0))") } ?? "").")
            NavigationLink {
                LauncherModelPicker(
                    choice: choice,
                    picked: $model,
                    refresh: refresh,
                    allowsCustom: true,
                    defaultFooter: footer
                )
            } label: {
                LabeledContent("Model [Model Configuration View 7986d5]") {
                    VStack(alignment: .trailing, spacing: Theme.Space.xxs) {
                        Text(choice.selected?.displayName ?? choice.unlisted.map { SessionModes.gptModelName($0) ?? $0 } ?? defaultLabel).lineLimit(1)
                        if let detail = choice.unlisted != nil ? String(localized: "Not in list") : choice.detail {
                            Text(detail).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                        }
                    }
                }
            }
            .accessibilityIdentifier("\(accessibilityPrefix)-picker")
        } else if loading {
            HStack {
                Text("Model [Model Configuration View 7986d5]")
                Spacer()
                Text("Loading model list…").foregroundStyle(.secondary).lineLimit(1)
                ProgressView().controlSize(.small)
            }
        } else {
            TextField(String(localized: "Model (leave empty for default)"), text: $model)
                .font(Theme.Font.body.monospaced())
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .accessibilityIdentifier(accessibilityPrefix)
            ModelIDValidationHint(text: model, accessibilityPrefix: accessibilityPrefix) { slug in
                model = slug
            }
            if let error {
                HStack {
                    Text("Couldn't load the model list: \(error)").font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(2)
                    Spacer(minLength: Theme.Space.s)
                    Button("Retry [Components b8784c]") { Task { await refresh() } }
                        .buttonStyle(.borderless)
                        .lineLimit(1)
                }
            }
        }
    }
}

/// Sheet for creating a new saved model scheme from the hub's current configuration.
struct CreateModelProfileSheet: View {
    var profiles: ModelProfilesModel
    var onCreated: () async -> Void
    var onClose: () -> Void

    @Environment(AppModel.self) private var app
    @State private var name = ""
    @State private var profileID = ""
    @State private var idTouched = false
    @State private var description = ""

    private var existingIDs: [String] { profiles.catalog?.profiles.map(\.id) ?? [] }

    var body: some View {
        let validation = ModelProfilesLogic.validateNewProfile(
            name: name,
            id: profileID,
            description: description,
            existingIDs: existingIDs
        )
        NavigationStack {
            SettingsForm {
                Section {
                    Text("Saves your current model configuration into a new scheme that you can refine and switch to anytime.")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Section {
                    TextField(String(localized: "Scheme name [Model Profiles]"), text: $name)
                        .disabled(profiles.busy)
                        .onChange(of: name) { _, newValue in
                            if !idTouched {
                                profileID = ModelProfilesLogic.suggestProfileID(from: newValue, existingIDs: existingIDs)
                            }
                        }
                        .accessibilityIdentifier("create-profile-name-field")
                    if let nameError = validation.nameError, !name.isEmpty {
                        Text(nameError).font(Theme.Font.caption).foregroundStyle(Theme.danger)
                    }
                    TextField(String(localized: "Scheme ID [Model Profiles]"), text: $profileID)
                        .font(Theme.Font.body.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .disabled(profiles.busy)
                        .onChange(of: profileID) { _, newValue in
                            let suggested = ModelProfilesLogic.suggestProfileID(from: name, existingIDs: existingIDs)
                            if newValue != suggested { idTouched = true }
                        }
                        .accessibilityIdentifier("create-profile-id-field")
                    if let idError = validation.idError, (!profileID.isEmpty || !name.isEmpty) {
                        Text(idError).font(Theme.Font.caption).foregroundStyle(Theme.danger)
                    }
                    TextField(String(localized: "Description [Model Profiles]"), text: $description)
                        .disabled(profiles.busy)
                        .accessibilityIdentifier("create-profile-description-field")
                    if let descError = validation.descriptionError {
                        Text(descError).font(Theme.Font.caption).foregroundStyle(Theme.danger)
                    }
                }
            }
            .themedPage()
            .detailTitle(String(localized: "New Scheme [Model Profiles]"))
            .navigationBarTitleDisplayMode(.inline)
            .pageToolbar {
                SheetClose(disabled: profiles.busy) {
                    profiles.clearErrors()
                    onClose()
                }
            }
            .safeAreaInset(edge: .bottom, spacing: Theme.Space.flush) {
                VStack(spacing: Theme.Space.s) {
                    if let error = profiles.displayedError {
                        ProfileFooterErrorBanner(
                            error: error,
                            conflict: profiles.conflict,
                            reloadTitle: String(localized: "Reload [Lark Chat Pins View 7bdd5c]"),
                            busy: profiles.busy,
                            errorID: "create-profile-error",
                            onReload: { Task { _ = await profiles.load() } }
                        )
                    }
                    Button {
                        Task {
                            guard validation.ok else { return }
                            if await profiles.create(id: validation.id, name: validation.name, description: validation.description) {
                                Haptics.success()
                                app.toast = Toast(String(localized: "Created scheme \(validation.name) [Model Profiles]"), style: .success)
                                await onCreated()
                                onClose()
                            } else {
                                Haptics.error()
                            }
                        }
                    } label: {
                        Group {
                            if profiles.busyAction == .create {
                                ProgressView()
                            } else {
                                Text("Create Scheme [Model Profiles]").buttonLabelLine()
                            }
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .themedButton(prominent: true)
                    .disabled(profiles.busy || !validation.ok)
                    .accessibilityIdentifier("create-profile-submit-button")
                }
                .padding(.horizontal, Theme.Space.page)
                .padding(.vertical, Theme.Space.s)
                .background(Theme.groupedPage)
                .overlay(alignment: .top) { Divider() }
            }
        }
        .interactiveDismissDisabled(profiles.busy)
    }
}
