import AppKit
import LoomCore
import PersonaMacKit

/// The menu bar item: the Needs-you count, the sessions waiting or working, compatibility guidance when blocked,
/// and the main commands.
@MainActor
final class StatusMenu: NSObject {
    private unowned let controller: AppController
    private var item: NSStatusItem?
    private let menu = NSMenu()

    init(controller: AppController) {
        self.controller = controller
    }

    func install() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        item.button?.image = NSImage(systemSymbolName: "circle.hexagongrid", accessibilityDescription: "Persona")
        item.button?.imagePosition = .imageLeading
        item.menu = menu
        self.item = item
        update(model: .empty, sessions: [], guide: nil, checking: false)
    }

    func update(model: IslandModel, sessions: [Value], guide: HubCompatibilityGuide? = nil, checking: Bool = false) {
        menu.removeAllItems()
        if let guide {
            item?.button?.image = NSImage(systemSymbolName: guide.menuSymbolName,
                                          accessibilityDescription: controller.l10n(guide.menuHeaderKey))
            item?.button?.title = ""

            let header = NSMenuItem(title: controller.l10n(guide.menuHeaderKey),
                                    action: #selector(showCompatibilityGuide), keyEquivalent: "")
            header.target = self
            header.image = NSImage(systemSymbolName: guide.menuSymbolName, accessibilityDescription: nil)
            menu.addItem(header)

            add(controller.l10n(guide.primaryActionKey), #selector(openCompatibilityPrimary))

            let checkTitle = checking ? controller.l10n("Compat.Checking") : controller.l10n("Compat.CheckAgain")
            let check = NSMenuItem(title: checkTitle, action: #selector(checkCompatibilityAgain), keyEquivalent: "")
            check.target = self
            check.isEnabled = !checking
            menu.addItem(check)

            menu.addItem(.separator())
            add(controller.l10n("Action.ShowMainWindow"), #selector(showWindow))
            add(controller.l10n("Nav.Settings"), #selector(openSettings))
            menu.addItem(.separator())
            add(controller.l10n("Action.Quit"), #selector(NSApplication.terminate(_:)), target: NSApp, key: "q")
            return
        }

        item?.button?.image = NSImage(systemSymbolName: "circle.hexagongrid", accessibilityDescription: "Persona")
        item?.button?.title = model.badge > 0 ? " \(model.badge)" : ""
        let header = NSMenuItem(title: model.badge > 0 ? controller.l10n("Menu.NeedsYou", "\(model.badge)") : controller.l10n("Menu.Nothing"),
                                action: nil, keyEquivalent: "")
        header.isEnabled = false
        menu.addItem(header)
        let waiting = sessions.compactMap { value -> (String, String, String, String)? in
            guard case let .record(r) = value, let mid = r["machine_id"]?.asString, let sid = r["session_id"]?.asString else { return nil }
            let state = r["state"]?.asString ?? ""
            guard state == "needs_you" || state == "working" else { return nil }
            return (mid, sid, r["title"]?.asString ?? sid, state)
        }
        for (mid, sid, title, state) in waiting.sorted(by: { $0.3 == "needs_you" && $1.3 != "needs_you" }).prefix(8) {
            let row = NSMenuItem(title: title, action: #selector(openSession(_:)), keyEquivalent: "")
            row.target = self
            row.representedObject = AppRoute.sessionPath(machineID: mid, sessionID: sid)
            row.image = NSImage(systemSymbolName: state == "needs_you" ? "exclamationmark.circle.fill" : "circle.dotted",
                                accessibilityDescription: nil)
            menu.addItem(row)
        }
        menu.addItem(.separator())
        add(controller.l10n("Action.ShowMainWindow"), #selector(showWindow))
        add(controller.l10n("Action.NewChat"), #selector(newChat))
        add(controller.l10n("Nav.Settings"), #selector(openSettings))
        menu.addItem(.separator())
        add(controller.l10n("Action.Quit"), #selector(NSApplication.terminate(_:)), target: NSApp, key: "q")
    }

    private func add(_ title: String, _ action: Selector, target: AnyObject? = nil, key: String = "") {
        let entry = NSMenuItem(title: title, action: action, keyEquivalent: key)
        entry.target = target ?? self
        menu.addItem(entry)
    }

    @objc private func openSession(_ sender: NSMenuItem) {
        guard let path = sender.representedObject as? String else { return }
        controller.window.show()
        controller.open(path: path)
    }

    @objc private func showCompatibilityGuide() { controller.openCompatibilityGuide() }
    @objc private func openCompatibilityPrimary() { controller.openCompatibilityPrimaryAction() }
    @objc private func checkCompatibilityAgain() { controller.retryConnection() }

    @objc private func showWindow() { controller.perform(.showMainWindow) }

    @objc private func newChat() {
        controller.window.show()
        controller.perform(.newChat)
    }

    @objc private func openSettings() {
        controller.window.show()
        controller.navigate(routeName: "settings")
    }
}
