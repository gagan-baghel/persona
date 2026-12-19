#if canImport(CarPlay) && os(iOS)
import CarPlay
import UIKit

/// The CarPlay scene (docs/apple/carplay.md). Instantiated by name from Info.plist
/// (`$(PRODUCT_MODULE_NAME).CarPlaySceneDelegate`), so it keeps its name and stays in the app's core: the voice screen
/// itself is the voice module's (`CarVoice.sceneHandler`, #13431). Without the module the car shows one line.
@MainActor
final class CarPlaySceneDelegate: UIResponder, CPTemplateApplicationSceneDelegate {
    /// The voice module's screen for this scene; nil without the module.
    private var handler: (any CarPlaySceneHandler)?

    func templateApplicationScene(_ templateApplicationScene: CPTemplateApplicationScene,
                                  didConnect interfaceController: CPInterfaceController) {
        guard let car = CarVoiceEntry.current else {
            interfaceController.setRootTemplate(Self.offTemplate(), animated: false, completion: nil)
            return
        }
        let handler = car.sceneHandler()
        self.handler = handler
        handler.didConnect(interfaceController)
    }

    func templateApplicationScene(_ templateApplicationScene: CPTemplateApplicationScene,
                                  didDisconnectInterfaceController interfaceController: CPInterfaceController) {
        handler?.didDisconnect()
        handler = nil
    }

    func sceneWillEnterForeground(_ scene: UIScene) { handler?.sceneWillEnterForeground() }
    func sceneDidBecomeActive(_ scene: UIScene) { handler?.sceneDidBecomeActive() }
    func sceneDidEnterBackground(_ scene: UIScene) { handler?.sceneDidEnterBackground() }

    /// The car's screen without the voice module: a list, one of the templates this app category may use.
    private static func offTemplate() -> CPListTemplate {
        let item = CPListItem(text: "Persona", detailText: CarVoiceEntry.offLine)
        return CPListTemplate(title: "Persona", sections: [CPListSection(items: [item])])
    }
}
#endif
