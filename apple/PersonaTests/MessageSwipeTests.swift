import Testing
@testable import Persona

@MainActor
struct MessageSwipeTests {
    @Test func assistantQuotesUnlessTheShellPagerIsMounted() {
        #expect(ChatStyle.assistant.allowsSwipeQuotes(inHorizontalPager: false)) // Tab Bar, Merged, regular width
        #expect(!ChatStyle.assistant.allowsSwipeQuotes(inHorizontalPager: true)) // Separate on the phone
        #expect(ChatStyle.dev.allowsSwipeQuotes(inHorizontalPager: false))
        #expect(ChatStyle.dev.allowsSwipeQuotes(inHorizontalPager: true))
    }

    @Test func onlyARightSwipeInsideTheEdgeBandOpensTheTabBarDrawer() {
        #expect(DrawerPan.opensFromEdge(x: 43, dx: 20))
        #expect(!DrawerPan.opensFromEdge(x: 44, dx: 20))
        #expect(!DrawerPan.opensFromEdge(x: 43, dx: -20))
        #expect(!MessageSwipe.takes(dx: 20, dy: 0))
        #expect(MessageSwipe.takes(dx: -20, dy: 4))
        #expect(!MessageSwipe.takes(dx: -20, dy: 20))
    }
}
