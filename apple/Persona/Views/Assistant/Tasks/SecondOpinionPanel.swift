import PersonaWire
import SwiftUI

/// Request lifecycle & cancellation controller for `SecondOpinionPanel`.
/// Guarantees target switches, re-evaluations, and view dismissal cancel stale requests and never surface
/// stale or cancelled failures as error banners.
@MainActor @Observable
final class SecondOpinionController {
    private(set) var opinion: SecondOpinionResponse?
    private(set) var loading = false
    private(set) var error: SecondOpinionPresentation.ErrorKind?
    var showUncovered = true

    @ObservationIgnored private var requestGeneration: UInt64 = 0
    @ObservationIgnored private var activeTask: Task<Void, Never>?
    @ObservationIgnored private var boundTargetKey = ""

    /// Binds to a target identity (plan ID or todo ID + asked_at). Switching targets cancels any in-flight
    /// request and clears previous opinion/error state. Returns `true` when the target changed.
    @discardableResult
    func bindTarget(_ targetKey: String) -> Bool {
        guard targetKey != boundTargetKey else { return false }
        cancel()
        boundTargetKey = targetKey
        opinion = nil
        error = nil
        loading = false
        showUncovered = true
        return true
    }

    func cancel() {
        requestGeneration &+= 1
        activeTask?.cancel()
        activeTask = nil
        loading = false
    }

    func evaluate(request: SecondOpinionRequest, group: String, manager: String?, apiOverride: APIClient? = nil) {
        activeTask?.cancel()
        requestGeneration &+= 1
        let gen = requestGeneration
        loading = true
        error = nil

        guard let api = apiOverride ?? AppModel.shared.api(group) else {
            loading = false
            error = .other(String(localized: "Not connected to a hub [Todo Store 04f822]"))
            return
        }

        activeTask = Task { [weak self] in
            guard let self else { return }
            do {
                let response = try await api.requestSecondOpinion(request, manager: manager)
                guard !Task.isCancelled, self.requestGeneration == gen else { return }
                self.opinion = response
                self.showUncovered = SecondOpinionPresentation.initialUncoveredExpanded(outcome: response.outcome)
                self.loading = false
            } catch {
                guard !error.isCancellation, !Task.isCancelled, self.requestGeneration == gen else { return }
                let body = (error as? APIError)?.secondOpinionError
                self.error = SecondOpinionPresentation.classifyError(body: body, fallbackMessage: error.localizedDescription)
                self.loading = false
            }
        }
    }
}

/// Advisory Second Opinion panel for `TaskPlan` (open card & edit sheet) and `needs_user` `DecisionRow`.
/// Enforces anti-rubber-stamp UX: `no_blocking_found` is strictly neutral gray (never green/positive),
/// `uncovered_scope` starts expanded, advisory disclaimer is always pinned in the footer, and any edit
/// immediately surfaces an orange stale warning + Re-evaluate button.
struct SecondOpinionPanel: View {
    enum Target {
        case plan(plan: TaskPlan, draftTasks: [PlanTask]?)
        case decision(todo: TodoItem, ask: TodoAsk)
    }

    var target: Target
    var group: String
    var manager: String? = nil
    var autoRun = true
    var onClose: (() -> Void)? = nil

    @State private var controller = SecondOpinionController()

    private var kind: SecondOpinionKind {
        switch target {
        case .plan: .plan
        case .decision: .decision
        }
    }

    private var targetKey: String {
        switch target {
        case .plan(let plan, _):
            "plan:\(plan.id)"
        case .decision(let todo, let ask):
            "decision:\(todo.id):\(ask.askedAt)"
        }
    }

    private var currentHash: String {
        switch target {
        case .plan(let plan, let draftTasks):
            let source = (draftTasks ?? plan.tasks).map(\.secondOpinionDraftTask)
            return SecondOpinionHash.planContentHash(planID: plan.id, tasks: source)
        case .decision(let todo, let ask):
            return SecondOpinionHash.decisionContentHash(ask.secondOpinionHashInput(todoID: todo.id, title: todo.title))
        }
    }

    private var stale: Bool {
        SecondOpinionPresentation.isStale(opinion: controller.opinion, currentHash: currentHash)
    }

    private var resolvedManager: String? {
        if let manager { return AppModel.shared.itemManager(manager) }
        if case .decision(let todo, _) = target { return AppModel.shared.itemManager(todo.manager) }
        return nil
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            headerRow
            if stale { staleBanner }
            if controller.loading { loadingRow }
            if let err = controller.error { errorBanner(err) }
            if let opinion = controller.opinion, !controller.loading {
                opinionBody(opinion)
            }
        }
        .padding(Theme.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        .onAppear {
            let changed = controller.bindTarget(targetKey)
            if autoRun, changed || (controller.opinion == nil && controller.error == nil && !controller.loading) {
                runReview(forceRefresh: false)
            }
        }
        .onChange(of: targetKey) { _, nextKey in
            if controller.bindTarget(nextKey), autoRun {
                runReview(forceRefresh: false)
            }
        }
        .onDisappear {
            controller.cancel()
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("second-opinion.panel")
    }

    // MARK: Subviews

    private var headerRow: some View {
        HStack(alignment: .center, spacing: Theme.Space.s) {
            FlowLayoutRow(spacing: Theme.Space.xs) {
                Text(kind == .plan ? String(localized: "Plan second opinion") : String(localized: "Decision second opinion"))
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.primary)
                if let opinion = controller.opinion {
                    outcomeBadge(opinion.outcome)
                    if opinion.cached {
                        Chip(text: String(localized: "Cached"), look: .neutral, compact: true)
                            .accessibilityIdentifier("second-opinion.cached")
                    }
                }
            }
            Spacer(minLength: Theme.Space.xs)
            Button {
                Haptics.tap()
                runReview(forceRefresh: true)
            } label: {
                HStack(spacing: Theme.Space.xxs) {
                    ThemedIcon(Theme.Icon.retry)
                    Text("Re-evaluate").lineLimit(1)
                }
                .font(Theme.Font.labelStrong)
                .foregroundStyle(controller.loading ? .secondary : Theme.accent)
                .fixedSize()
            }
            .buttonStyle(.plain)
            .disabled(controller.loading)
            .accessibilityIdentifier("second-opinion.re-evaluate")

            if let onClose {
                Button {
                    Haptics.tap()
                    controller.cancel()
                    onClose()
                } label: {
                    ThemedIcon(Theme.Icon.close)
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(String(localized: "Hide"))
                .accessibilityIdentifier("second-opinion.close")
            }
        }
    }

    private func outcomeBadge(_ outcome: SecondOpinionOutcome) -> some View {
        let look: Chip.Look = switch SecondOpinionPresentation.outcomeTone(for: outcome) {
        case .danger: .tint(Theme.danger)
        case .neutral: .neutral
        }
        let text = outcome == .blockingFound
            ? String(localized: "Blocking issues found")
            : String(localized: "No blocking issues found")
        return Chip(text: text, look: look, compact: true)
            .accessibilityIdentifier("second-opinion.outcome.\(outcome.rawValue)")
    }

    private var staleBanner: some View {
        HStack(alignment: .center, spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.error)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(Theme.cautionText)
            Text("Content changed — review is outdated")
                .font(Theme.Font.caption)
                .foregroundStyle(Theme.cautionText)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            Button {
                Haptics.tap()
                runReview(forceRefresh: true)
            } label: {
                Text("Re-evaluate").lineLimit(1)
            }
            .font(Theme.Font.labelStrong)
            .themedButton()
            .controlSize(.small)
            .disabled(controller.loading)
            .accessibilityIdentifier("second-opinion.stale.re-evaluate")
        }
        .padding(Theme.Space.s)
        .background(Theme.caution.opacity(0.14), in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("second-opinion.stale")
    }

    private var loadingRow: some View {
        HStack(spacing: Theme.Space.s) {
            ProgressView().controlSize(.small)
            Text("Getting second opinion…")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
        }
        .padding(.vertical, Theme.Space.xs)
        .accessibilityIdentifier("second-opinion.loading")
    }

    private func errorBanner(_ kind: SecondOpinionPresentation.ErrorKind) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
            ThemedIcon(Theme.Icon.error)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(Theme.danger)
            Text(Self.errorMessage(kind))
                .font(Theme.Font.caption)
                .foregroundStyle(Theme.danger)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
        .padding(Theme.Space.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.danger.opacity(0.12), in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        .accessibilityIdentifier("second-opinion.error")
    }

    @ViewBuilder
    private func opinionBody(_ opinion: SecondOpinionResponse) -> some View {
        if !opinion.summary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            Text(opinion.summary)
                .font(Theme.Font.secondary)
                .foregroundStyle(.primary)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                .accessibilityIdentifier("second-opinion.summary")
        }

        if !opinion.findings.isEmpty {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                ForEach(Array(opinion.findings.enumerated()), id: \.offset) { _, finding in
                    findingRow(finding)
                }
            }
            .accessibilityIdentifier("second-opinion.findings")
        }

        if !opinion.uncoveredScope.isEmpty {
            DisclosureSection(isExpanded: Binding(get: { controller.showUncovered }, set: { controller.showUncovered = $0 })) {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    ForEach(Array(opinion.uncoveredScope.enumerated()), id: \.offset) { _, item in
                        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                            Text(verbatim: "•")
                                .font(Theme.Font.caption)
                                .foregroundStyle(.secondary)
                            Text(item)
                                .font(Theme.Font.caption)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                                .textSelection(.enabled)
                        }
                    }
                }
                .padding(Theme.Space.s)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Theme.Fill.chip, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                .padding(.top, Theme.Space.xs)
            } label: {
                Text("Uncovered scope & assumptions (\(opinion.uncoveredScope.count))")
                    .font(Theme.Font.captionMedium)
                    .foregroundStyle(.secondary)
            }
            .accessibilityIdentifier("second-opinion.uncovered")
        }

        if let files = opinion.contextFiles, !files.isEmpty {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text("Context files read (\(files.count))")
                    .font(Theme.Font.labelStrong)
                    .foregroundStyle(.secondary)
                ForEach(files) { file in
                    HStack(spacing: Theme.Space.xs) {
                        ThemedIcon(Theme.Icon.document)
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                        Text(verbatim: "\(file.path) (\(String(file.sha256.prefix(12))))")
                            .font(Theme.Font.code)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                }
            }
            .accessibilityIdentifier("second-opinion.files")
        }

        Divider()

        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            Text("Advisory only — never auto-approves")
                .font(Theme.Font.label)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: Theme.Space.xs)
            Text(footerMeta(opinion))
                .font(Theme.Font.label)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.trailing)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityIdentifier("second-opinion.footer")
    }

    private func findingRow(_ finding: SecondOpinionFinding) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                severityBadge(finding.severity)
                Text(finding.title)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !finding.detail.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Text(finding.detail)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
            if !finding.evidenceRef.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Text("Evidence: \(finding.evidenceRef)")
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
            if !finding.whatWouldChangeDecision.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Text("What would change this: \(finding.whatWouldChangeDecision)")
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
        }
        .padding(Theme.Space.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.Fill.chip, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
    }

    private func severityBadge(_ severity: SecondOpinionFindingSeverity) -> some View {
        let look: Chip.Look = switch SecondOpinionPresentation.severityTone(for: severity) {
        case .danger: .tint(Theme.danger)
        case .caution: .tint(Theme.caution.opacity(0.14), text: Theme.cautionText)
        case .neutral: .neutral
        }
        let label = switch severity {
        case .blocking: String(localized: "Blocking [Second Opinion]")
        case .concern: String(localized: "Concern [Second Opinion]")
        case .note: String(localized: "Note [Second Opinion]")
        }
        return Chip(text: label, look: look, compact: true)
    }

    private func footerMeta(_ opinion: SecondOpinionResponse) -> String {
        let modelName = !opinion.model.isEmpty ? opinion.model : opinion.provider
        let quotaLine = String(localized: "Daily quota: \(opinion.quota.used)/\(opinion.quota.limit)")
        var parts: [String] = []
        if !modelName.isEmpty { parts.append(modelName) }
        parts.append(quotaLine)
        return parts.joined(separator: " · ")
    }

    private func runReview(forceRefresh: Bool) {
        let request: SecondOpinionRequest = switch target {
        case .plan(let plan, let draftTasks):
            SecondOpinionRequest(
                kind: .plan,
                planID: plan.id,
                draftTasks: draftTasks.map { SecondOpinionHash.planDraftTasks($0.map(\.secondOpinionDraftTask)) },
                forceRefresh: forceRefresh
            )
        case .decision(let todo, _):
            SecondOpinionRequest(
                kind: .decision,
                todoID: todo.id,
                forceRefresh: forceRefresh
            )
        }
        controller.evaluate(request: request, group: group, manager: resolvedManager)
    }

    static func errorMessage(_ kind: SecondOpinionPresentation.ErrorKind) -> String {
        switch kind {
        case .notConfigured:
            String(localized: "Configure a direct API reviewer in Settings › Model configuration › Plan & decision review first.")
        case .quotaExceeded(let used, let limit):
            String(localized: "Daily second-opinion limit reached (\(used)/\(limit)).")
        case .targetNotFound:
            String(localized: "The target plan or decision could not be found.")
        case .reviewerUnavailable:
            String(localized: "The reviewer model is currently unavailable. Try again later.")
        case .other(let message):
            String(localized: "Second opinion failed: \(message)")
        }
    }
}
