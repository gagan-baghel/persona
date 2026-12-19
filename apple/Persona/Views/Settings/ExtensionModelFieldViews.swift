import SwiftUI
import PersonaWire

/// A model field (`format: model`, #26266): Use launcher default first, then the listed models of the launcher its
/// sibling picks, each by name and id. A channel that passes models on (`passthrough`) also takes a typed ID; a fixed one
/// only its own. A saved value the list doesn't have stays, with a warning, until the user picks another.
struct ExtensionModelPicker: View {
    var title: String
    var value: String
    var launcher: String
    var entry: ExtensionModelCatalogEntry?
    /// The hub's launcher names; nil while they are being read, or when they could not be.
    var launchers: [String]?
    var disabled = false
    var identifier: String
    var onPick: (String?) -> Void

    /// Custom model ID… was chosen: the typed ID's field shows even while it is empty.
    @State private var customOpen = false
    private static let customTag = "\u{0}custom"

    var body: some View {
        let state = ExtensionModelFields.modelState(launcher: launcher, model: value, launchers: launchers, entry: entry)
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            if launcher.isEmpty {
                if value.isEmpty {
                    Picker(selection: .constant("")) {
                        Text("Choose a launcher first").tag("")
                    } label: {
                        Text(title).lineLimit(2)
                    }
                    .disabled(true)
                    .accessibilityIdentifier(identifier)
                } else {
                    labeledField(state: state, placeholder: String(localized: "Use launcher default"))
                }
            } else {
                picker(state)
            }
            if entry?.loading == true {
                Text("Loading models…").font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
            }
            if let warning = state.warning {
                Text(warning.text)
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.cautionText)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("\(identifier)-warning")
            }
        }
        .onChange(of: launcher) { customOpen = false }
        // As the web: a value the list has, or a channel that turns out fixed, closes the typed ID's field.
        .onChange(of: state.matched == nil && state.policy == .passthrough, initial: true) { _, typedAllowed in
            if !typedAllowed { customOpen = false }
        }
    }

    @ViewBuilder private func picker(_ state: ExtensionModelFields.ModelState) -> some View {
        // The row the value names, when it is one the picker lists (an alias picks its row).
        let listed = state.matched.flatMap { m in state.choices.contains { $0.id == m.id } ? m : nil }
        let passthrough = state.policy == .passthrough
        let typed = !value.isEmpty && listed == nil
        let showsPicker = !state.choices.isEmpty || !passthrough
        let showsTyped = passthrough && (customOpen || typed || (state.choices.isEmpty && entry?.loading != true))
        if showsPicker {
            Picker(selection: Binding(get: {
                if let listed { return listed.id }
                if typed { return passthrough ? Self.customTag : value }
                return customOpen ? Self.customTag : ""
            }, set: { tag in
                if tag == Self.customTag {
                    customOpen = true
                    return
                }
                customOpen = false
                onPick(tag.isEmpty ? nil : tag)
            })) {
                Text("Use launcher default").tag("")
                if !passthrough && typed {
                    Text("\(value) (unavailable)").tag(value)
                }
                ForEach(state.choices) { m in
                    Text(verbatim: ExtensionModelFields.label(m)).tag(m.id)
                }
                if passthrough {
                    Text("Custom model ID…").tag(Self.customTag)
                }
            } label: {
                Text(title).lineLimit(2)
            }
            .disabled(disabled)
            .accessibilityIdentifier(identifier)
        }
        if showsTyped {
            if showsPicker {
                typedField(placeholder: String(localized: "Enter model ID"))
            } else {
                labeledField(state: state, placeholder: String(localized: "Use launcher default"))
            }
        }
    }

    private func labeledField(state: ExtensionModelFields.ModelState, placeholder: String) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(title).font(Theme.Font.labelStrong).foregroundStyle(.secondary).lineLimit(2)
            typedField(placeholder: placeholder)
        }
    }

    private func typedField(placeholder: String) -> some View {
        TextField(placeholder, text: Binding(get: { value }, set: { onPick($0.isEmpty ? nil : $0) }))
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .disabled(disabled)
            .accessibilityIdentifier("\(identifier)-typed")
    }
}

/// A thinking effort field (`format: effort`, #26266): Default first (with the model's own level when the list says it),
/// then only the levels the model its sibling picks takes. A saved level it doesn't take stays, marked, with a warning.
struct ExtensionEffortPicker: View {
    var title: String
    var value: String
    var launcher: String
    var model: String
    var entry: ExtensionModelCatalogEntry?
    var disabled = false
    var identifier: String
    var onPick: (String?) -> Void

    var body: some View {
        let state = ExtensionModelFields.effortState(launcher: launcher, model: model, effort: value, entry: entry)
        let unavailable = launcher.isEmpty
            || (state.supported.isEmpty && value.isEmpty && (state.knownModel || entry?.loading != true))
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Picker(selection: Binding(get: { value }, set: { onPick($0.isEmpty ? nil : $0) })) {
                Text(defaultLabel(state)).tag("")
                if !value.isEmpty && !state.supported.contains(value) {
                    Text("\(ExtensionModelFields.effortTitle(value)) (unsupported)").tag(value)
                }
                ForEach(state.supported, id: \.self) { level in
                    Text(verbatim: ExtensionModelFields.effortTitle(level)).tag(level)
                }
            } label: {
                Text(title).lineLimit(2)
            }
            .disabled(disabled || unavailable)
            .accessibilityIdentifier(identifier)
            if value.isEmpty && state.knownModel && state.supported.isEmpty {
                Text("This model doesn't take a thinking effort setting.")
                    .font(Theme.Font.label).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let warning = state.warning {
                Text(warning.text)
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.cautionText)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("\(identifier)-warning")
            }
        }
    }

    private func defaultLabel(_ state: ExtensionModelFields.EffortState) -> String {
        guard let level = state.defaultEffort, !level.isEmpty else { return String(localized: "Default [Extension Effort Field]") }
        return String(localized: "Default · \(ExtensionModelFields.effortTitle(level))")
    }
}

/// A plain object list (#26266): a card per row with its title, a one-line summary and its fields, and Remove (no
/// confirmation: a row holds no secret); then Add entry, and Restore defaults once every default row was removed.
/// Rows come from the saved list, else the schema's default rows; editing a default row saves the whole list.
struct ExtensionObjectListSection: View {
    var field: ExtensionField
    @Bindable var page: ExtensionModel
    var templates: [ExtensionTextTemplate]
    var numberFocus: FocusState<String?>.Binding

    private struct Row: Identifiable {
        var id: String
        var index: Int
        var values: [String: JSONValue]
    }

    private var title: String {
        field.required == true && field.default == nil ? String(localized: "\(field.label) (required)") : field.label
    }

    var body: some View {
        let rows = page.objectListRows(field)
        let items = rows.enumerated().map { Row(id: page.entryKey(for: field.name, at: $0.offset, entry: $0.element), index: $0.offset, values: $0.element) }
        let subFields = field.items?.fields ?? []
        let canRemove = !page.saving && !(field.required == true && rows.count <= (field.minItems ?? 0))
        let canAdd = !page.saving && rows.count < (field.maxItems ?? ExtensionModel.defaultMaxObjectRows)
        let listError = page.fieldError([field.name])
        Section {
            if let description = field.description, !description.isEmpty {
                Text(description).font(Theme.Font.label).foregroundStyle(.secondary)
            }
            if let listError {
                Text(listError)
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.danger)
                    .accessibilityIdentifier("plugin-field-\(field.name)")
            }
            ForEach(items) { row in
                let rowTitle = ExtensionText.entryTitle(list: field, entry: row.values, index: row.index)
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    HStack(alignment: .top, spacing: Theme.Space.s) {
                        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                            Text(rowTitle).font(Theme.Font.bodyStrong).lineLimit(2)
                            let summary = ExtensionText.objectRowSummary(row.values)
                            if !summary.isEmpty {
                                Text(verbatim: summary).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        Button(role: .destructive) {
                            page.removeObjectListRow(from: field.name, key: row.id)
                        } label: {
                            ThemedIcon(Theme.Icon.close)
                                .foregroundStyle(canRemove ? Theme.danger : Color.secondary)
                                .tapTargetFrame()
                                .contentShape(.rect)
                        }
                        .buttonStyle(.borderless)
                        .disabled(!canRemove)
                        .opacity(canRemove ? 1 : Theme.Fade.unavailable)
                        .accessibilityLabel(String(localized: "Remove \(rowTitle)"))
                        .accessibilityIdentifier("plugin-object-remove-\(field.name)-\(row.index)")
                    }
                    Divider()
                    ForEach(subFields) { sub in
                        ExtensionFieldRow(field: sub, path: [field.name, String(row.index), sub.name], page: page,
                                          templates: templates, numberFocus: numberFocus, scopeFields: subFields)
                    }
                }
                .padding(.vertical, Theme.Space.xs)
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("plugin-object-row-\(field.name)-\(row.index)")
            }
            Button {
                page.addObjectListRow(to: field.name)
            } label: {
                Label {
                    Text("Add entry").lineLimit(1).minimumScaleFactor(0.8)
                } icon: {
                    ThemedIcon(Theme.Icon.add)
                }
            }
            .themedButton()
            .disabled(!canAdd)
            .opacity(canAdd ? 1 : Theme.Fade.unavailable)
            .accessibilityIdentifier("plugin-object-add-\(field.name)")
            if page.objectListClearedToEmpty(field) {
                Button {
                    page.restoreObjectListDefaults(field.name)
                } label: {
                    Text("Restore defaults").lineLimit(1).minimumScaleFactor(0.8)
                }
                .themedButton()
                .disabled(page.saving)
                .accessibilityIdentifier("plugin-object-restore-\(field.name)")
            }
        } header: {
            SettingsHeading(title)
                .accessibilityIdentifier("plugin-object-list-\(field.name)")
        }
    }
}
