import Foundation
import SwiftUI
import Testing
@testable import Persona

/// Persona's conversation's tasks in the composer's @ list (`MentionRows.taskRows`, `MentionMenuKeys`): a conversation
/// with dozens of tasks opens a compact list whose first rows are the ones that need the user or run, finished ones out
/// of the way, a typed word narrowing by title, computer and name, and a last row counting what it leaves out. The web's
/// list follows the same rules.
@MainActor
struct TaskMentionTests {
    private func task(_ id: String, _ title: String, _ state: TaskState, minutes: Double, place: String = "MacBook · app",
                      names: [String] = []) -> TaskMentionCandidate {
        TaskMentionCandidate(id: id, title: title, place: place, names: names, state: state,
                             recent: Date(timeIntervalSince1970: 1_000_000 - minutes * 60))
    }

    /// Forty-four tasks as a busy conversation has them: two that need the user, three running or waiting, eight
    /// finished or never started, the rest stopped, newest first by their number.
    private var many: [TaskMentionCandidate] {
        var out: [TaskMentionCandidate] = []
        for i in 0..<44 {
            let state: TaskState = switch i {
            case 3, 30: .needsYou
            case 5, 20: .working
            case 41: .waiting
            case 1, 2, 7, 9, 11, 13, 15, 17: i % 4 == 1 ? .done : (i == 2 ? .failed : .done)
            default: i % 3 == 0 ? .followup : .unread
            }
            out.append(task("t\(i)", "Task \(i)", state, minutes: Double(i)))
        }
        return out
    }

    private func ids(_ page: TaskMentionPage) -> [String] { page.rows.map(\.id) }

    // MARK: - Nothing typed

    @Test func nothingTypedPutsWhatNeedsYouThenWhatRunsFirstAndLeavesFinishedOut() {
        let page = MentionRows.taskRows(many, query: "")
        // Needs You (newest first), then working and waiting (newest first), then the newest of the rest.
        #expect(Array(ids(page).prefix(5)) == ["task:t3", "task:t30", "task:t5", "task:t20", "task:t41"])
        #expect(Array(ids(page).dropFirst(5)) == ["task:t0", "task:t4", "task:t6"])
        #expect(page.rows.allSatisfy { !MentionRows.isFinished($0.state ?? .done) })
        #expect(page.rows.allSatisfy { $0.isTask })
        #expect(page.rows.allSatisfy { !$0.isContext })
    }

    @Test func nothingTypedListsAtMostEightAndCountsTheOpenOnesLeft() {
        let page = MentionRows.taskRows(many, query: "")
        #expect(page.rows.count == MentionRows.taskLimit)
        // 44 tasks, 8 finished: 36 open, 8 shown.
        #expect(page.more == 28)
        let few = MentionRows.taskRows(Array(many.prefix(4)), query: "")
        #expect(few.more == 0)
        #expect(ids(few) == ["task:t3", "task:t0"]) // t1 is done, t2 failed: left out
    }

    @Test func aRowCarriesItsStatePlaceAndGroup() throws {
        let row = try #require(MentionRows.taskRows([task("a", "Fix the widget", .working, minutes: 1, place: "MacBook · weather")],
                                                    query: "").rows.first)
        #expect(row.name == "Fix the widget")
        #expect(row.detail == "MacBook · weather")
        #expect(row.state == .working)
        #expect(row.kind == .task(id: "a"))
        // Tasks lead every other group of the list.
        let session = MentionRow(id: "session:m/x", name: "x", detail: "", kind: .session(SessionKey(machineID: "m", sessionID: "x")))
        #expect(row.group < session.group)
        #expect(row.group < MentionRow(id: "role:r", name: "@r", detail: "", kind: .role(handle: "r")).group)
    }

    // MARK: - A typed word

    @Test func aWordNarrowsByTitleComputerFolderAndName() {
        let tasks = [
            task("widget", "Fix the widget crash", .working, minutes: 1, place: "MacBook · weather", names: ["MacBook", "weather"]),
            task("blog", "Move the blog to Astro", .unread, minutes: 2, place: "Studio · blog", names: ["Studio", "blog", "Codex"]),
            task("orders", "Profile /orders", .followup, minutes: 3, place: "Server · shop-api", names: ["Server", "shop-api"]),
        ]
        #expect(ids(MentionRows.taskRows(tasks, query: "widget")) == ["task:widget"])
        #expect(ids(MentionRows.taskRows(tasks, query: "studio")) == ["task:blog"]) // the computer
        #expect(ids(MentionRows.taskRows(tasks, query: "shop")) == ["task:orders"]) // the folder
        #expect(ids(MentionRows.taskRows(tasks, query: "codex")) == ["task:blog"]) // the Agent's name
        #expect(ids(MentionRows.taskRows(tasks, query: "nothing")).isEmpty)
    }

    @Test func matchingIgnoresCaseWidthAndAccents() {
        let tasks = [task("w", "Fix the Widget crash", .working, minutes: 1), task("c", "Café menu", .unread, minutes: 2),
                     task("k", "ｶﾀｶﾅ title", .unread, minutes: 3)]
        #expect(ids(MentionRows.taskRows(tasks, query: "WIDGET")) == ["task:w"])
        #expect(ids(MentionRows.taskRows(tasks, query: "ｗｉｄｇｅｔ")) == ["task:w"]) // full-width Latin
        #expect(ids(MentionRows.taskRows(tasks, query: "cafe")) == ["task:c"])
        #expect(ids(MentionRows.taskRows(tasks, query: "カタカナ")) == ["task:k"]) // half-width kana
        #expect(MentionRows.folded("ＡＢＣ") == MentionRows.folded("abc"))
    }

    @Test func aWordFindsFinishedTasksTooButAfterTheOpenOnes() {
        let tasks = [task("done", "Release notes", .done, minutes: 1), task("open", "Release checklist", .working, minutes: 9),
                     task("old", "Draft release", .followup, minutes: 5)]
        #expect(ids(MentionRows.taskRows(tasks, query: "")) == ["task:open", "task:old"])
        // Titles starting with the word first, finished last whatever its title.
        #expect(ids(MentionRows.taskRows(tasks, query: "release")) == ["task:open", "task:old", "task:done"])
        #expect(ids(MentionRows.taskRows(tasks, query: "notes")) == ["task:done"])
    }

    @Test func aWordListsAtMostTwentyAndCountsTheRest() {
        let page = MentionRows.taskRows(many, query: "task")
        #expect(page.rows.count == MentionRows.taskMatchLimit)
        #expect(page.more == 44 - MentionRows.taskMatchLimit)
        let narrow = MentionRows.taskRows(many, query: "Task 4") // Task 4, 40…43
        #expect(narrow.more == 0)
        #expect(Set(ids(narrow)) == ["task:t4", "task:t40", "task:t41", "task:t42", "task:t43"])
        #expect(ids(narrow).first == "task:t41") // the waiting one first among the prefixes
    }

    @Test func spacesAroundTheWordDoNotCount() {
        #expect(ids(MentionRows.taskRows(many, query: " ")) == ids(MentionRows.taskRows(many, query: "")))
    }

    // MARK: - The hardware keys

    @Test func arrowsMoveAndWrapAndReturnPicksTheOneTheyAreOn() {
        let keys = MentionMenuKeys()
        let token = MentionToken(start: 0, end: 1, query: "")
        keys.rows(["a", "b", "c"])
        #expect(keys.target == 0) // Return with no arrow pressed: the first row
        #expect(keys.press(.down, token: token))
        #expect(keys.highlight == 1)
        #expect(keys.press(.down, token: token))
        #expect(keys.press(.down, token: token))
        #expect(keys.highlight == 0) // wrapped
        #expect(keys.press(.up, token: token))
        #expect(keys.highlight == 2)
        #expect(keys.press(.pick, token: token))
        #expect(keys.pendingPick == "c")
        #expect(keys.takePick() == "c")
        #expect(keys.pendingPick == nil)
        // New rows: the arrows stay on their row where it still is, and start over where it is gone.
        keys.rows(["x", "c", "y"])
        #expect(keys.highlight == 1)
        keys.rows(["x", "y"])
        #expect(keys.highlight == nil)
    }

    @Test func aListWithNoRowsLeavesTheArrowsAndReturnToTheField() {
        let keys = MentionMenuKeys()
        let token = MentionToken(start: 0, end: 1, query: "zzz")
        keys.rows([])
        #expect(!keys.press(.down, token: token))
        #expect(!keys.press(.up, token: token))
        #expect(!keys.press(.pick, token: token))
        #expect(keys.press(.escape, token: token)) // Escape still puts it away
    }

    @Test func escapePutsTheListAwayUntilTheWordGoes() {
        let keys = MentionMenuKeys()
        let token = MentionToken(start: 4, end: 6, query: "ab")
        keys.rows(["a", "b"])
        #expect(keys.shows(token))
        #expect(keys.press(.escape, token: token))
        #expect(!keys.shows(token))
        // Typing on in the same @word keeps it away.
        #expect(!keys.shows(MentionToken(start: 4, end: 7, query: "abc")))
        keys.follow(4)
        #expect(!keys.shows(token))
        // The @word deleted (or sent, or the keyboard gone), then typed again: the list is back.
        keys.follow(nil)
        #expect(keys.shows(token))
        // Another @word opens its own list.
        keys.dismiss(token)
        keys.follow(9)
        #expect(keys.shows(MentionToken(start: 9, end: 10, query: "")))
    }
}

/// The @ list's hardware keys as a pure step (`MentionKeyStep`): every key, at the first and last rows, with no row
/// marked yet and over an empty list, and the presses that are not the list's. `MentionMenuKeys` only applies these.
struct MentionKeyStepTests {
    private typealias Step = MentionKeyStep

    @Test func downMovesAndWrapsAtTheLastRow() {
        #expect(Step.step(.down, highlight: nil, count: 3) == .move(to: 1)) // the first is the one marked: ↓ goes past it
        #expect(Step.step(.down, highlight: 0, count: 3) == .move(to: 1))
        #expect(Step.step(.down, highlight: 1, count: 3) == .move(to: 2))
        #expect(Step.step(.down, highlight: 2, count: 3) == .move(to: 0)) // last → first
        #expect(Step.step(.down, highlight: nil, count: 1) == .move(to: 0))
    }

    @Test func upMovesAndWrapsAtTheFirstRow() {
        #expect(Step.step(.up, highlight: nil, count: 3) == .move(to: 2)) // none yet: the last
        #expect(Step.step(.up, highlight: 0, count: 3) == .move(to: 2)) // first → last
        #expect(Step.step(.up, highlight: 2, count: 3) == .move(to: 1))
        #expect(Step.step(.up, highlight: 0, count: 1) == .move(to: 0))
    }

    @Test func returnAndTabPickTheMarkedRowOrTheFirst() {
        #expect(Step.step(.pick, highlight: nil, count: 4) == .pick(0))
        #expect(Step.step(.pick, highlight: 0, count: 4) == .pick(0))
        #expect(Step.step(.pick, highlight: 3, count: 4) == .pick(3))
        // A row the list no longer has (it got shorter): the last one it has.
        #expect(Step.step(.pick, highlight: 9, count: 4) == .pick(3))
        #expect(Step.key(.return, modifiers: [], composing: false) == .pick)
        #expect(Step.key(.tab, modifiers: [], composing: false) == .pick)
    }

    @Test func escapePutsTheListAwayEvenWithNoRows() {
        #expect(Step.step(.escape, highlight: nil, count: 3) == .dismiss)
        #expect(Step.step(.escape, highlight: 2, count: 3) == .dismiss)
        #expect(Step.step(.escape, highlight: nil, count: 0) == .dismiss)
        #expect(Step.key(.escape, modifiers: [], composing: false) == .escape)
    }

    @Test func aListWithNoRowsLeavesTheOtherKeysToTheField() {
        for key in [Step.Key.up, .down, .pick] {
            #expect(Step.step(key, highlight: nil, count: 0) == .ignored)
            #expect(Step.step(key, highlight: 2, count: 0) == .ignored)
        }
    }

    @Test func theArrowsAreTheListsOnlyWithoutModifiers() {
        #expect(Step.key(.upArrow, modifiers: [], composing: false) == .up)
        #expect(Step.key(.downArrow, modifiers: [], composing: false) == .down)
        #expect(Step.key(.downArrow, modifiers: .shift, composing: false) == nil) // selecting text
        #expect(Step.key(.upArrow, modifiers: .command, composing: false) == nil) // to the top of the text
    }

    @Test func modifiedReturnAndTabStayTheFields() {
        #expect(Step.key(.return, modifiers: .shift, composing: false) == nil) // a new line
        #expect(Step.key(.return, modifiers: .option, composing: false) == nil)
        #expect(Step.key(.return, modifiers: .command, composing: false) == nil) // the send shortcut
        #expect(Step.key(.tab, modifiers: .shift, composing: false) == nil)
        // Caps Lock and the keypad's Enter are no modifiers.
        #expect(Step.key(.return, modifiers: .capsLock, composing: false) == .pick)
        #expect(Step.key(.return, modifiers: .numericPad, composing: false) == .pick)
    }

    @Test func aKeyboardStillComposingKeepsEveryKey() {
        for key in [KeyEquivalent.upArrow, .downArrow, .return, .tab, .escape] {
            #expect(Step.key(key, modifiers: [], composing: true) == nil) // Return confirms the Pinyin, ↑ ↓ pick a candidate
        }
    }

    @Test func otherKeysAreNotTheLists() {
        for key in [KeyEquivalent.leftArrow, .rightArrow, .space, .delete, "a", "@"] {
            #expect(Step.key(key, modifiers: [], composing: false) == nil)
        }
    }

    @MainActor @Test func theKeysObjectAppliesTheSteps() {
        let keys = MentionMenuKeys()
        let token = MentionToken(start: 0, end: 1, query: "")
        keys.rows([])
        #expect(!keys.press(.down, token: token)) // empty: the field's
        #expect(!keys.press(.pick, token: token))
        keys.rows(["a", "b"])
        #expect(keys.press(.down, token: token))
        #expect(keys.highlight == 1)
        #expect(keys.press(.pick, token: token))
        #expect(keys.pendingPick == "b")
        #expect(keys.target == 1)
        #expect(keys.press(.escape, token: token))
        #expect(!keys.shows(token))
    }
}

/// What the review of the first version found: the tiers, the frozen order, the height cap, the keys' row count and the
/// typed-Return fallback.
@MainActor
struct TaskMentionFollowUpTests {
    private func task(_ id: String, _ title: String, _ state: TaskState, recent: Date? = nil, place: String = "MacBook · app",
                      names: [String] = []) -> TaskMentionCandidate {
        TaskMentionCandidate(id: id, title: title, place: place, names: names, state: state, recent: recent)
    }

    @Test func aTaskStillStartingRanksWithTheRunningOnes() {
        let t = Date(timeIntervalSince1970: 1_000)
        let tasks = [task("idle", "Idle", .followup, recent: t.addingTimeInterval(60)),
                     task("starting", "Starting", .notStarted, recent: t),
                     task("asks", "Asks", .needsYou, recent: t.addingTimeInterval(-60))]
        #expect(MentionRows.taskRows(tasks, query: "").rows.map(\.id) == ["task:asks", "task:starting", "task:idle"])
        #expect(MentionRows.taskTier(.notStarted) == MentionRows.taskTier(.working))
        #expect(MentionRows.taskTier(.waiting) == 1)
        #expect(MentionRows.taskTier(.unread) == 2)
    }

    @Test func aComputerNameStartingWithTheWordDoesNotOutrankATitle() {
        let tasks = [task("place", "Fix the cache", .working, place: "Studio · blog", names: ["Studio"]),
                     task("title", "Studio lights", .followup)]
        // The title prefix first even though the other task runs; the computer's match still counts.
        #expect(MentionRows.taskRows(tasks, query: "stu").rows.map(\.id) == ["task:title", "task:place"])
    }

    @Test func equalOrUnknownTimesKeepTheStoresOrder() {
        let tasks = [task("a", "A", .followup), task("b", "B", .followup),
                     task("c", "C", .followup, recent: Date(timeIntervalSince1970: 5))]
        #expect(MentionRows.taskRows(tasks, query: "").rows.map(\.id) == ["task:c", "task:a", "task:b"])
    }

    @Test func aTypedWordSaysSoInThePage() {
        let tasks = (0..<30).map { task("t\($0)", "Task \($0)", .followup) }
        #expect(!MentionRows.taskRows(tasks, query: "").filtered)
        let typed = MentionRows.taskRows(tasks, query: "task")
        #expect(typed.filtered)
        #expect(typed.more == 30 - MentionRows.taskMatchLimit)
    }

    @Test func refreshingKeepsTheOrderAndUpdatesInPlace() {
        let page = MentionRows.taskRows([task("a", "A", .needsYou), task("b", "B", .working), task("c", "C", .followup)],
                                        query: "")
        // b now asks the user, c is gone, a new task d came: nothing moves, c leaves, d waits for the next word.
        let next = MentionRows.refreshed(page, with: [task("a", "A", .working), task("b", "B renamed", .needsYou),
                                                      task("d", "D", .needsYou)])
        #expect(next.rows.map(\.id) == ["task:a", "task:b"])
        #expect(next.rows.map(\.state) == [.working, .needsYou])
        #expect(next.rows[1].name == "B renamed")
    }

    @Test func theCapTakesTheLeastOfRowsPageShareAndTheRoomLeft() {
        let row: CGFloat = 44
        // No page measured: five and a half rows.
        #expect(MentionMenu.cap(row: row, page: 0, reserved: 0, footer: 0, own: 0) == row * 5.5)
        // A tall page: the rows.
        #expect(MentionMenu.cap(row: row, page: 2_000, reserved: 100, footer: 300, own: 200) == row * 5.5)
        // A portrait phone with the keyboard up: 40% of the page.
        #expect(MentionMenu.cap(row: row, page: 450, reserved: 100, footer: 260, own: 160) == 180)
        // Landscape: what the header and the rest of the footer leave (300 − 90 − 120).
        #expect(MentionMenu.cap(row: row, page: 300, reserved: 90, footer: 200, own: 80) == 90)
        // Never under one row, even when nothing is left.
        #expect(MentionMenu.cap(row: row, page: 200, reserved: 150, footer: 200, own: 40) == row)
    }

    @Test func aNewListStartsWithItsOwnRowsNotTheLastOnes() {
        let keys = MentionMenuKeys()
        let token = MentionToken(start: 0, end: 1, query: "")
        keys.rows(["a", "b", "c"])
        #expect(keys.press(.down, token: token))
        // The @word went (or another began): the count goes with it, so a list that opens with no rows of its own
        // leaves the arrows and Return to the field.
        keys.follow(nil)
        #expect(keys.count == 0)
        #expect(!keys.press(.down, token: token))
        #expect(!keys.press(.pick, token: token))
        #expect(keys.highlight == nil)
    }

    @Test func aReturnOrTabTypedIntoTheDraftIsFound() {
        #expect(MentionKeyStep.pickTyped(from: "see @ab", to: "see @ab\n") == 7)
        #expect(MentionKeyStep.pickTyped(from: "see @ab more", to: "see @ab\n more") == 7)
        #expect(MentionKeyStep.pickTyped(from: "@ab", to: "@ab\t") == 3)
        #expect(MentionKeyStep.pickTyped(from: "@ab", to: "@abc") == nil) // a letter
        #expect(MentionKeyStep.pickTyped(from: "@ab", to: "@ab\n\n") == nil) // two at once (a paste)
        #expect(MentionKeyStep.pickTyped(from: "@ab", to: "@a\n") == nil) // something else changed
        #expect(MentionKeyStep.pickTyped(from: "👋 @a", to: "👋 @a\n") == 5) // UTF-16, as the caret
    }

    @Test func aTypedReturnPicksOnlyRightAfterTheOpenListsWord() {
        let keys = MentionMenuKeys()
        keys.rows(["task:a", "task:b"])
        // A hardware Return the key handler did not get: the marked row (or the first) is picked, the draft keeps "@ab".
        #expect(keys.takesTypedPick(from: "see @ab", to: "see @ab\n", hardware: true, composing: false, keyHeld: false))
        #expect(keys.takePick() == "task:a")
        // Not: the software keyboard's Return, Shift or Option held, a keyboard composing, a line break elsewhere.
        #expect(!keys.takesTypedPick(from: "see @ab", to: "see @ab\n", hardware: false, composing: false, keyHeld: false))
        #expect(!keys.takesTypedPick(from: "see @ab", to: "see @ab\n", hardware: true, composing: false, keyHeld: true))
        #expect(!keys.takesTypedPick(from: "see @ab", to: "see @ab\n", hardware: true, composing: true, keyHeld: false))
        #expect(!keys.takesTypedPick(from: "see @ab", to: "see\n @ab", hardware: true, composing: false, keyHeld: false))
        #expect(!keys.takesTypedPick(from: "see ab", to: "see ab\n", hardware: true, composing: false, keyHeld: false))
        // A list put away, or one with no rows, takes nothing.
        keys.dismiss(MentionToken(start: 4, end: 7, query: "ab"))
        #expect(!keys.takesTypedPick(from: "see @ab", to: "see @ab\n", hardware: true, composing: false, keyHeld: false))
        keys.follow(nil)
        #expect(!keys.takesTypedPick(from: "see @ab", to: "see @ab\n", hardware: true, composing: false, keyHeld: false))
        #expect(keys.pendingPick == nil)
    }
}
