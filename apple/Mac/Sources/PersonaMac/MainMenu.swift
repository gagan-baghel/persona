import AppKit
import PersonaMacKit

/// The menu bar menus, with every keyboard shortcut from `Shortcuts.all` (one table, also checked for clashes in tests).
@MainActor
enum MainMenu {
    @MainActor
    final class Target: NSObject {
        unowned let controller: AppController
        init(controller: AppController) { self.controller = controller }

        @objc func run(_ sender: NSMenuItem) {
            guard let index = sender.representedObject as? Int, Shortcuts.all.indices.contains(index) else { return }
            controller.perform(Shortcuts.all[index])
        }

        @objc func signOut(_ sender: NSMenuItem) { controller.perform(.signOut) }
    }

    private static var target: Target?

    static func make(controller: AppController) -> NSMenu {
        let target = Target(controller: controller)
        self.target = target
        let main = NSMenu()

        let appMenu = NSMenu()
        let signOut = NSMenuItem(title: controller.l10n("Action.SignOut"), action: #selector(Target.signOut(_:)), keyEquivalent: "")
        signOut.target = target
        appMenu.addItem(signOut)
        appMenu.addItem(.separator())
        appMenu.addItem(withTitle: controller.l10n("Action.Quit"), action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        add(appMenu, title: "Persona", to: main)

        let edit = NSMenu()
        edit.addItem(withTitle: controller.l10n("Menu.Undo"), action: Selector(("undo:")), keyEquivalent: "z")
        edit.addItem(withTitle: controller.l10n("Menu.Redo"), action: Selector(("redo:")), keyEquivalent: "Z")
        edit.addItem(.separator())
        edit.addItem(withTitle: controller.l10n("Menu.Cut"), action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        edit.addItem(withTitle: controller.l10n("Menu.Copy"), action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: controller.l10n("Menu.Paste"), action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: controller.l10n("Menu.SelectAll"), action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        add(edit, title: controller.l10n("Menu.Edit"), to: main)

        let go = NSMenu()
        for (index, shortcut) in Shortcuts.all.enumerated() {
            let entry = NSMenuItem(title: controller.l10n(shortcut.titleKey), action: #selector(Target.run(_:)), keyEquivalent: shortcut.key)
            var mask: NSEvent.ModifierFlags = []
            if shortcut.modifiers.contains(.command) { mask.insert(.command) }
            if shortcut.modifiers.contains(.shift) { mask.insert(.shift) }
            if shortcut.modifiers.contains(.option) { mask.insert(.option) }
            if shortcut.modifiers.contains(.control) { mask.insert(.control) }
            entry.keyEquivalentModifierMask = mask
            entry.representedObject = index
            entry.target = target
            go.addItem(entry)
        }
        add(go, title: controller.l10n("Menu.Go"), to: main)

        let window = NSMenu()
        window.addItem(withTitle: controller.l10n("Menu.Minimize"), action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        window.addItem(withTitle: controller.l10n("Menu.Close"), action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")
        add(window, title: controller.l10n("Menu.Window"), to: main)
        NSApp.windowsMenu = window
        return main
    }

    private static func add(_ menu: NSMenu, title: String, to main: NSMenu) {
        let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        menu.title = title
        item.submenu = menu
        main.addItem(item)
    }
}
