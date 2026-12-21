import CoreGraphics
import Testing
@testable import Persona

struct AttachLayoutTests {
    @MainActor @Test func theTwoTabsStartWithMediaAndFiles() {
        #expect(AttachTab.allCases == [.media, .context])
        #expect(AttachTab.allCases.map(\.accessibilityID) == ["attach-tab-media", "attach-tab-context"])
        #expect(AttachLayout.barWidth(width: 402) == 240)
        #expect(AttachLayout.barWidth(width: 200) == 156)
        #expect(AttachLayout.barWidth(width: 0) == 0)
    }

    @MainActor @Test func theContextCardCombinesMentionsAndAllThreePickers() {
        let actions = AttachContextAction.all(in: nil)
        #expect(actions == [.mention, .pick(.knowledge), .pick(.todo), .pick(.inbox)])
        #expect(actions.map(\.id) == [
            "composer-menu-mention", "attach-context-knowledge", "attach-context-todo", "attach-context-inbox",
        ])
        let menu = AttachMenuSection.common(camera: nil, mention: { _ in }, context: { _ in })
        #expect(menu.flatMap(\.rows).map(\.id) == actions.map(\.id))
    }

    /// Three equal square columns that fit the width, on the pixel (#4312): the camera's cell is one of them.
    @Test func theGridsCellsAreEqualAndFit() {
        #expect(AttachLayout.cell(width: 402) == 400.0 / 3)
        for width in [320.0, 375, 390, 393, 402, 430, 440] as [CGFloat] {
            let cell = AttachLayout.cell(width: width)
            let row = cell * CGFloat(Theme.Attach.columns) + Theme.Attach.gridSpacing * CGFloat(Theme.Attach.columns - 1)
            #expect(row <= width, "a row is wider than \(width)")
            #expect(width - row < 1, "a row leaves a gap at \(width)")
            #expect((cell * 3).rounded() == cell * 3, "the cell is off the pixel at \(width)")
            let twice = AttachLayout.cell(width: width, scale: 2)
            #expect((twice * 2).rounded() == twice * 2, "the cell is off a 2x pixel at \(width)")
        }
    }
}
