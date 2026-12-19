import BeautifulUI
import SwiftUI

import UIKit

/// A piece of a page laid out on its own: in a hosting controller of its own, so what changes inside it (a text field
/// gaining a character) does not lay out the page around it. In the page's own view graph every keystroke in the chat's
/// composer laid the whole window out again from the root, the chat list re-measuring its visible rows on the way
/// (about 10 ms a character on the simulator, docs/operations/testing.md「Persona page」). The page only hears from it
/// when its height changes (a new line, a chip above the field): the content measures itself and reports the height,
/// which the page keeps as the island's fixed height.
///
/// What the content draws outside its own frame (a menu hanging above it) shows but takes no touches: the hosting
/// view only hit-tests inside its bounds, and taps there land on the page below. Such content stays out of an island.
///
/// `Content` is Equatable: the page hands it in again on every update, and only a different value reaches the island.
/// The page's environment goes in value by value (`IslandEnvironment`), not whole: `.environment(\.self, …)` also
/// replaced the island's own hosting entries (the root view it renders into, its hosting controller) with the page's,
/// and in a chat (inside the navigation stack's hosting controller) everything in the island was out of the
/// accessibility tree: the composer's field, + and send, for VoiceOver and the UI tests alike (#995, #1006).
struct LayoutIsland<Content: View & Equatable>: View {
    let content: Content
    /// The content's own height, as it last reported it (nil until it has).
    @State private var height: CGFloat?

    var body: some View {
        IslandHost(content: content) { h in if h != height { height = h } }
            .frame(height: height)
    }
}

private struct IslandHost<Content: View & Equatable>: UIViewControllerRepresentable {
    let content: Content
    let measured: (CGFloat) -> Void

    func makeUIViewController(context: Context) -> UIHostingController<AnyView> {
        let host = UIHostingController(rootView: root(context))
        // The page keeps the keyboard and the screen edges off it already.
        host.safeAreaRegions = []
        host.sizingOptions = []
        host.view.backgroundColor = .clear
        return host
    }

    func updateUIViewController(_ host: UIHostingController<AnyView>, context: Context) {
        // The environment (color scheme, type size, style) can change without the content changing; the content
        // itself is compared (`EquatableView`) and left alone when it is the same.
        host.rootView = root(context)
    }

    /// Before the content has reported its height (the first layout): ask the hosting controller.
    func sizeThatFits(_ proposal: ProposedViewSize, uiViewController host: UIHostingController<AnyView>, context: Context) -> CGSize? {
        guard let width = proposal.width, width.isFinite else { return nil }
        if let h = proposal.height, h.isFinite { return CGSize(width: width, height: h) }
        let fit = host.sizeThatFits(in: CGSize(width: width, height: .greatestFiniteMagnitude))
        return CGSize(width: width, height: ceil(fit.height))
    }

    private func root(_ context: Context) -> AnyView {
        AnyView(
            EquatableView(content: content)
                .fixedSize(horizontal: false, vertical: true)
                .onGeometryChange(for: CGFloat.self, of: { ceil($0.size.height) }) { measured($0) }
                .frame(maxHeight: .infinity, alignment: .bottom) // a frame grown taller than the last report: from the bottom
                .modifier(IslandEnvironment(context.environment))
        )
    }
}

/// A menu button drawn in a view graph of its own (#10738), for a menu inside a list that live updates redraw.
///
/// SwiftUI hands a `Menu`'s items to UIKit again (`UIContextMenuInteraction.updateVisibleMenuWithBlock:`) each time its
/// view graph updates the menu, even with the same items, and UIKit then replaces the open menu and scrolls it back to
/// its first item (`replaceVisibleMenu`, `scrollToFirstSignificantAction`). In the sidebar's list that happened several
/// times a second while agents worked: the Agents heading's menu, scrolled down to the machines, jumped back to its top
/// under the finger. Neither its items nor its environment had changed; the list's own updates reached it.
///
/// Here the menu is the root of a hosting controller that the page leaves alone: it gets a new root only when its
/// `Content` (Equatable) or the look around it changes (`IslandLook`). What the menu shows from the app model and its
/// stored choices it follows itself (Observation), as anywhere. It is as wide and as tall as its label.
///
/// The traits the page hands down stop at `MenuIslandController` (#29052): SwiftUI sets the representable's override
/// trait collection again whenever the environment where it sits changes, and in a chat's composer that is every push.
/// Each time, the island's graph ran again and the open menu was replaced, though its root, environment, size and
/// place had not changed.
struct MenuIsland<Content: View & Equatable>: View {
    let content: Content

    var body: some View { MenuIslandHost(content: content) }
}

private struct MenuIslandHost<Content: View & Equatable>: UIViewControllerRepresentable {
    let content: Content

    /// What the root was last made of.
    final class Coordinator {
        var content: Content?
        var look: IslandLook?
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeUIViewController(context: Context) -> MenuIslandController {
        let host = UIHostingController(rootView: root(context))
        host.safeAreaRegions = []
        host.sizingOptions = .intrinsicContentSize
        host.view.backgroundColor = .clear
        context.coordinator.content = content
        context.coordinator.look = IslandLook(context.environment)
        return MenuIslandController(host: host)
    }

    func updateUIViewController(_ island: MenuIslandController, context: Context) {
        // A root handed in again, even an equal one, updates the menu and replaces it if it is open.
        let look = IslandLook(context.environment)
        guard content != context.coordinator.content || look != context.coordinator.look else { return }
        context.coordinator.content = content
        context.coordinator.look = look
        island.host.rootView = root(context)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiViewController island: MenuIslandController, context: Context) -> CGSize? {
        let fit = island.host.sizeThatFits(in: CGSize(width: proposal.width ?? .greatestFiniteMagnitude,
                                                      height: proposal.height ?? .greatestFiniteMagnitude))
        return CGSize(width: ceil(fit.width), height: ceil(fit.height))
    }

    private func root(_ context: Context) -> AnyView {
        AnyView(content.modifier(IslandEnvironment(context.environment)))
    }
}

/// `MenuIsland`'s hosting controller in a container that keeps the traits it hands down to it (#29052). SwiftUI sets the
/// container's override trait collection whenever the environment where the island sits changes, a chat's composer on
/// every push, and the hosting controller took each as a trait change: its graph ran again, and SwiftUI handed the open
/// menu to UIKit again, which put it back at its first item. The container hands down the traits it had when it last
/// took them, as a whole, and takes them again only when one that changes how the island draws does (the look, the text
/// size, the size classes, the scale, the direction); a menu open at that moment is replaced, as anywhere. The traits
/// also carry the page's environment (SwiftUI hands it to a nested hosting controller with them), so the island sees it
/// as it was when the traits were last taken. What can change while the island is on screen comes in its root
/// (`IslandEnvironment`), set both ways.
final class MenuIslandController: UIViewController {
    let host: UIHostingController<AnyView>

    init(host: UIHostingController<AnyView>) {
        self.host = host
        super.init(nibName: nil, bundle: nil)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    override func loadView() {
        let view = UIView()
        view.backgroundColor = .clear
        self.view = view
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)
        keepTraits()
        registerForTraitChanges(Self.drawingTraits) { (island: MenuIslandController, _: UITraitCollection) in island.keepTraits() }
    }

    /// Made before it is in a window, it takes the traits again as it comes on screen, where they are the window's.
    override func viewIsAppearing(_ animated: Bool) {
        super.viewIsAppearing(animated)
        keepTraits()
    }

    /// The traits that change how the island draws: when one of these changes, the island takes the traits again, which
    /// replaces a menu that is open. Not the active appearance: nothing the island draws depends on it, and it can change
    /// while the user is in the menu (#29052).
    private static let drawingTraits: [UITrait] = [
        UITraitUserInterfaceStyle.self, UITraitAccessibilityContrast.self, UITraitUserInterfaceLevel.self,
        UITraitPreferredContentSizeCategory.self, UITraitLegibilityWeight.self, UITraitLayoutDirection.self,
        UITraitHorizontalSizeClass.self, UITraitVerticalSizeClass.self, UITraitDisplayScale.self,
    ]

    /// Hands the current traits down as a whole. `traitOverrides` can only set the traits it names, and what changes
    /// on every update is one SwiftUI keeps to itself, so the whole collection is the only way to hold it.
    private func keepTraits() {
        setOverrideTraitCollection(traitCollection, forChild: host)
    }
}

/// What of the page's environment a `MenuIsland` draws again for: the look and the type size, the style (its font design
/// too) and its theme color, Bold Text, and whether the page has it enabled. The rest it reads from the app model as it
/// changes.
/// The island holds the traits the page hands down (`MenuIslandController`), and with them the page's environment as it
/// was when it took them: a value that can change while the island is on screen (whether the page is enabled, the
/// style's font design) reaches it only as its root carries it (`IslandEnvironment`), so it must be in both, and the
/// root sets it both ways (#29052).
struct IslandLook: Equatable {
    var colorScheme: ColorScheme
    var dynamicTypeSize: DynamicTypeSize
    var readingTypeSize: DynamicTypeSize?
    var locale: Locale
    var layoutDirection: LayoutDirection
    var legibilityWeight: LegibilityWeight?
    var isEnabled: Bool
    var style: AppStyle
    var color: ThemeColor

    init(_ env: EnvironmentValues) {
        colorScheme = env.colorScheme
        dynamicTypeSize = env.dynamicTypeSize
        readingTypeSize = env.readingTypeSize
        locale = env.locale
        layoutDirection = env.layoutDirection
        legibilityWeight = env.legibilityWeight
        isEnabled = env.isEnabled
        style = AppStyle.current
        color = ThemeColor.current
    }
}

/// What the app's views read from the environment, taken from the page's: the model, the style's theme, the shell,
/// the type size and the look. The rest is the island's own hosting controller's (color scheme and the system's
/// settings also come with its trait collection). A view in an island that reads another value set by the page needs it
/// here.
struct IslandEnvironment: ViewModifier {
    let env: EnvironmentValues

    init(_ env: EnvironmentValues) { self.env = env }

    func body(content: Content) -> some View {
        content
            .environment(AppModel.shared)
            .environment(\.shell, env.shell)
            .environment(\.shellChat, env.shellChat)
            .environment(\.buiTheme, env.buiTheme)
            .environment(\.shellBaseTypeSize, env.shellBaseTypeSize)
            .environment(\.dynamicTypeSize, env.dynamicTypeSize)
            .environment(\.readingTypeSize, env.readingTypeSize)
            .environment(\.colorScheme, env.colorScheme)
            .environment(\.locale, env.locale)
            .environment(\.layoutDirection, env.layoutDirection)
            .environment(\.legibilityWeight, env.legibilityWeight)
            .fontDesign(AppStyle.current.fontDesign) // RootView's: the style's (Clay's rounded words)
            // Whether the page is enabled around the island (a composer that cannot send), both ways: `.disabled(false)`
            // cannot enable an island that took a disabled environment when it appeared (#29052).
            .environment(\.isEnabled, env.isEnabled)
            .tint(Theme.accent) // RootView's
    }
}

extension View where Self: Equatable {
    /// This view laid out apart from the page (`LayoutIsland`).
    @ViewBuilder func layoutIsland(enabled: Bool = true) -> some View {
        if enabled { LayoutIsland(content: self) } else { self.equatable() }
    }
}
