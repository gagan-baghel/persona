import Foundation
import PersonaWire
import Testing
@testable import Persona

#if os(iOS)
@MainActor
struct SettingsV2RepositoriesSkillsPresentationTests {
    // MARK: - RepositoriesPresentation

    private static func makeEntry(
        id: String = "repo_1",
        provider: String = "github",
        instanceURL: String = "https://github.com",
        path: String = "example/app",
        canonicalURL: String = "https://github.com/example/app",
        name: String? = "Example App",
        aliases: [String]? = ["app", "main-repo"],
        purpose: String? = "Primary application source",
        providerName: String? = nil,
        taskWorkflow: String? = nil,
        verificationStatus: String? = nil,
        verifiedAt: Date? = nil
    ) -> RepositoryCatalogEntry {
        RepositoryCatalogEntry(
            id: id,
            provider: provider,
            instanceURL: instanceURL,
            path: path,
            canonicalURL: canonicalURL,
            name: name,
            aliases: aliases,
            purpose: purpose,
            cloneURL: nil,
            providerName: providerName,
            taskWorkflow: taskWorkflow,
            agentCheckURL: nil,
            verificationStatus: verificationStatus,
            verifiedAt: verifiedAt
        )
    }

    @Test func repositoryVerificationBadgesHandleExplicitAndLegacyFields() {
        let verified = Self.makeEntry(verificationStatus: "verified")
        let unverified = Self.makeEntry(provider: "reference", verificationStatus: "unverified")
        let explicitReference = Self.makeEntry(provider: "reference", verificationStatus: "reference")
        let implicitReference = Self.makeEntry(provider: "reference", verificationStatus: nil, verifiedAt: nil)
        let legacyVerified = Self.makeEntry(verificationStatus: nil, verifiedAt: Date(timeIntervalSince1970: 1_700_000_000))
        let legacyUnknown = Self.makeEntry(verificationStatus: nil, verifiedAt: nil)

        #expect(RepositoriesPresentation.verificationBadge(for: verified) == .verified)
        #expect(RepositoriesPresentation.verificationBadge(for: unverified) == .unverified)
        #expect(RepositoriesPresentation.verificationBadge(for: explicitReference) == .reference)
        #expect(RepositoriesPresentation.verificationBadge(for: implicitReference) == .reference)
        #expect(RepositoriesPresentation.verificationBadge(for: legacyVerified) == .verified)
        #expect(RepositoriesPresentation.verificationBadge(for: legacyUnknown) == nil)
    }

    @Test func repositoryProviderLabelsAliasesAndWorkflowFormatting() {
        let customProvider = RepositoryProvider(
            id: "node:forge",
            name: "Example Forge",
            builtin: false,
            hosts: ["forge.example.com"],
            state: "available",
            linkKinds: nil,
            capabilities: nil,
            sourceKind: "node_adapter",
            machines: ["workstation"]
        )
        let offlineProvider = RepositoryProvider(
            id: "ext:archive",
            name: "Archive Host",
            builtin: false,
            hosts: ["archive.example.com"],
            state: "off",
            linkKinds: nil,
            capabilities: nil,
            sourceKind: nil,
            machines: nil
        )

        let githubEntry = Self.makeEntry(provider: "github")
        let customEntry = Self.makeEntry(provider: "node:forge", providerName: "Fallback Name", taskWorkflow: "shared_branch")
        let storedNameEntry = Self.makeEntry(provider: "node:other", providerName: "Stored Provider")
        let emptyCanonical = Self.makeEntry(path: "team/service", canonicalURL: "   ", aliases: [" svc ", "", "api"])

        #expect(RepositoriesPresentation.providerLabel(for: githubEntry) == "GitHub")
        #expect(RepositoriesPresentation.providerLabel(for: customEntry, providers: [customProvider]) == "Example Forge")
        #expect(RepositoriesPresentation.providerLabel(for: storedNameEntry, providers: [customProvider]) == "Stored Provider")
        #expect(RepositoriesPresentation.subtitleAddress(for: emptyCanonical) == "team/service")
        #expect(RepositoriesPresentation.aliasesSummary(for: emptyCanonical) == "svc, api")
        #expect(RepositoriesPresentation.workflowSummary(for: customEntry) == RepositoriesPresentation.WorkflowChoice.sharedBranch.title)
        #expect(RepositoriesPresentation.workflowSummary(for: githubEntry) == nil)

        #expect(RepositoriesPresentation.parseAliases(" alpha, beta , alpha\ngamma ") == ["alpha", "beta", "gamma"])
        #expect(RepositoriesPresentation.parseAliases("  ,  ") == nil)

        let options = RepositoriesPresentation.providerOptions(
            providers: [customProvider, offlineProvider],
            editingEntry: storedNameEntry
        )
        #expect(options.map(\.id) == ["", "github", "gitlab", "node:forge", "ext:archive", "node:other"])
        #expect(options.first(where: { $0.id == "ext:archive" })?.available == false)
        #expect(RepositoriesPresentation.customProviders(from: [customProvider, offlineProvider]).count == 2)
    }

    @Test func repositoryDraftMapsPreviewIdentityWorkflowAndReferenceMode() {
        var newDraft = RepositoriesPresentation.RepositoryDraft.empty
        #expect(!newDraft.canSubmit)

        newDraft.url = "  https://github.com/example/app  "
        newDraft.name = "  App  "
        newDraft.aliases = "app, web"
        newDraft.purpose = "  Main repo  "
        newDraft.workflow = .sharedBranch
        #expect(newDraft.canSubmit)

        let identity = RepositoryIdentity(
            provider: "github",
            instanceURL: "https://github.com",
            path: "example/app",
            canonicalURL: "https://github.com/example/app"
        )
        let createInput = newDraft.makeSaveInput(resolvedIdentity: identity)
        #expect(createInput.url == "https://github.com/example/app")
        #expect(createInput.provider == "github")
        #expect(createInput.name == "App")
        #expect(createInput.aliases == ["app", "web"])
        #expect(createInput.purpose == "Main repo")
        #expect(createInput.taskWorkflow == .sharedBranch)
        #expect(createInput.saveMode == nil)

        newDraft.saveAsReference = true
        let refInput = newDraft.makeSaveInput(resolvedIdentity: identity)
        #expect(refInput.saveMode == .reference)
        #expect(refInput.provider == nil)

        let editing = Self.makeEntry(taskWorkflow: "shared_branch")
        var editDraft = RepositoriesPresentation.RepositoryDraft(entry: editing)
        #expect(editDraft.isEditing)
        #expect(editDraft.workflow == .sharedBranch)
        editDraft.workflow = .isolated
        let editInput = editDraft.makeSaveInput()
        #expect(editInput.taskWorkflow == .isolated)

        let banner = RepositoriesPresentation.RemovedRepositoryBanner(
            id: editing.id,
            title: editing.title,
            receipt: RepositoryRemovalReceipt(manager: "work", receipt: "tok-1")
        )
        #expect(banner.message.contains("Example App"))
    }

    // MARK: - SkillsPresentation

    @Test func cliSkillsClassifyAndGroupInStableBucketOrder() {
        let workspace = SkillsPresentation.classifySource("project · /tmp/workspace")
        #expect(workspace == .init(bucket: .workspace, location: "/tmp/workspace"))

        let user = SkillsPresentation.classifySource("user · ~/.claude/skills")
        #expect(user == .init(bucket: .user, location: "~/.claude/skills"))

        let builtin = SkillsPresentation.classifySource("built-in")
        #expect(builtin == .init(bucket: .builtin, location: nil))

        let other = SkillsPresentation.classifySource("custom-plugin")
        #expect(other == .init(bucket: .other, location: nil))

        let grouped = SkillsPresentation.groupCLISkills([
            CLISkill(id: "s-other", name: "custom", description: nil, source: "plugin"),
            CLISkill(id: "s-builtin", name: "help", description: nil, source: "builtin"),
            CLISkill(id: "s-user", name: "review", description: "Review code", source: "user"),
            CLISkill(id: "s-ws", name: "deploy", description: "Deploy app", source: "workspace · repo"),
        ])
        #expect(grouped.map(\.bucket) == [.workspace, .user, .builtin, .other])
        #expect(grouped.first?.items.first?.skill.id == "s-ws")
    }

    @Test func cliSkillCatalogCompletenessAndLauncherSelection() throws {
        let partialData = Data(#"{"catalog_version":1,"complete":false,"skills":[{"id":"a","name":"review","source":"user"}]}"#.utf8)
        let completeData = Data(#"{"catalog_version":1,"complete":true,"skills":[]}"#.utf8)
        let partialCatalog = try JSON.decoder.decode(CLISkillCatalog.self, from: partialData)
        let completeCatalog = try JSON.decoder.decode(CLISkillCatalog.self, from: completeData)

        let partialStatus = SkillsPresentation.completeness(for: partialCatalog)
        #expect(partialStatus == .incomplete(count: 1))
        #expect(partialStatus.isIncomplete)
        #expect(partialStatus.noticeText != nil)

        let completeStatus = SkillsPresentation.completeness(for: completeCatalog)
        #expect(completeStatus == .complete(count: 0))
        #expect(!completeStatus.isIncomplete)
        #expect(completeStatus.noticeText == nil)

        let launchers = [
            Launcher(name: "claude-desktop", source: Launcher.claudeDesktopSource),
            Launcher(name: "claude", assistant: true, source: "path"),
            Launcher(name: "codex", agent: "codex", assistant: true, source: "path"),
            Launcher(name: "claude", assistant: true, source: "path"),
        ]
        let choices = SkillsPresentation.launcherChoices(
            launchers: launchers,
            defaultLauncher: "launcher.codex",
            fallbackLauncher: "claude"
        )
        #expect(choices.map(\.name) == ["claude", "codex"])
        #expect(choices.first(where: { $0.name == "codex" })?.isDefault == true)
        #expect(choices.first(where: { $0.name == "claude" })?.isDefault == false)

        let fallbackOnly = SkillsPresentation.launcherChoices(
            launchers: [],
            defaultLauncher: nil,
            fallbackLauncher: "agy"
        )
        #expect(fallbackOnly.map(\.name) == ["agy"])
        #expect(fallbackOnly.first?.isDefault == true)
    }

    @Test func sharedSkillsLabelsFooterAndPackageFormatting() {
        #expect(SkillsPresentation.sharedSourceLabel("builtin") == String(localized: "Built-in"))
        #expect(SkillsPresentation.sharedSourceLabel("plugin") == String(localized: "Extension [Settings Skills]"))
        #expect(SkillsPresentation.sharedSourceLabel("user") == String(localized: "Mine"))

        #expect(SkillsPresentation.sharedFooterText(machine: "Studio Mac").contains("Studio Mac"))
        #expect(!SkillsPresentation.sharedFooterText(machine: nil).isEmpty)

        let singleSummary = SkillsPresentation.packageSummary(files: 1, bytes: 2048)
        #expect(singleSummary != nil)
        #expect(SkillsPresentation.packageSummary(files: nil, bytes: nil) == nil)
        #expect(SkillsPresentation.sectionSummary(cliCount: 3, sharedCount: 2).contains("3"))
    }

    // MARK: - SharedSkillsImportModel

    @Test func sharedSkillsImportModelLoadsPreviewsInstallsAndUndoes() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/skills", json: #"""
        {"machine_id":"computer-1","machine":"Studio Mac","skills":[{"name":"Review","description":"Code review","source":"user"}]}
        """#)
        hub.onAsync("POST", "/api/v1/skills/import") { request in
            let body = try #require(request.body)
            let json = try #require(JSONSerialization.jsonObject(with: body) as? [String: Any])
            let op = try #require(json["op"] as? String)
            switch op {
            case "preview":
                return Data(#"""
                {"machine":"Studio Mac","environment":"env-1","reference":"ref-1","status":"previewed",
                "name":"deploy-check","description":"Check deploys","destination":"~/.persona/skills/deploy-check",
                "files":2,"bytes":1024}
                """#.utf8)
            case "install":
                return Data(#"""
                {"machine":"Studio Mac","environment":"env-1","reference":"ref-1","status":"installed",
                "name":"deploy-check","destination":"~/.persona/skills/deploy-check"}
                """#.utf8)
            case "undo":
                return Data(#"""
                {"machine":"Studio Mac","environment":"env-1","reference":"ref-1","status":"undone",
                "name":"deploy-check","recovery":"/tmp/recovery/deploy-check"}
                """#.utf8)
            default:
                return Data(#"{"machine":"Studio Mac","environment":"env-1","status":"cancelled"}"#.utf8)
            }
        }

        let model = SharedSkillsImportModel(deps: .init(api: { hub.client.showing("work") }))
        await model.load()
        #expect(model.inventory?.machineID == "computer-1")
        #expect(model.inventory?.skills.count == 1)

        await model.previewArchiveData(Data("zip-bytes".utf8), fileName: "deploy-check.zip")
        guard case .preview(_, let preview) = model.importPhase else {
            Issue.record("Expected preview phase")
            return
        }
        #expect(preview.name == "deploy-check")

        await model.installPreviewed()
        guard case .installed(let installed) = model.importPhase else {
            Issue.record("Expected installed phase")
            return
        }
        #expect(model.lastInstalled?.reference == "ref-1")

        await model.undoInstallation(installed)
        guard case .undone(let undone) = model.importPhase else {
            Issue.record("Expected undone phase")
            return
        }
        #expect(undone.recovery == "/tmp/recovery/deploy-check")
        #expect(model.lastInstalled == nil)
        #expect(hub.requests.allSatisfy { $0.headers[APIClient.managerHeader] == "work" })
    }

    @Test func sharedSkillsImportModelRejectsOversizedArchiveAndCancelsPreview() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/skills/import", json: #"""
        {"machine":"Studio Mac","environment":"env-2","reference":"ref-2","status":"previewed","name":"sample"}
        """#)
        let model = SharedSkillsImportModel(deps: .init(api: { hub.client }))

        let tooLarge = Data(count: SkillsPresentation.maxArchiveBytes + 1)
        await model.previewArchiveData(tooLarge, fileName: "huge.zip")
        #expect(model.importPhase == .idle)
        #expect(model.importError != nil)
        #expect(hub.sent("POST", "/api/v1/skills/import").isEmpty)

        await model.previewArchiveData(Data("small".utf8), fileName: "small.zip")
        if case .preview = model.importPhase {
            await model.cancelAndResetImport()
            #expect(model.importPhase == .idle)
            #expect(hub.sent("POST", "/api/v1/skills/import").count == 2)
        } else {
            Issue.record("Expected preview phase before cancellation")
        }
    }
}
#endif
