#if DEBUG
import PersonaKit
import PersonaWire
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// The offline Apple test lane hosts the production chat in a real simulator window. The same fixture and display
/// trace run in the UI suite, which also covers physical gestures and the app's launch path.
@MainActor @Suite(.serialized)
struct StreamScrollIntegrationTests {
    enum FollowingCase: String, CaseIterable, Sendable {
        case assistant, agent, clearFirst, agentClearFirst, work

        var scenario: StreamScrollFixture.Scenario {
            switch self {
            case .assistant: .assistant
            case .agent: .agent
            case .clearFirst: .clearFirst
            case .agentClearFirst: .agentClearFirst
            case .work: .work
            }
        }
    }

    @Test(arguments: FollowingCase.allCases)
    func newestEndStaysPinnedOnEachFrame(_ input: FollowingCase) async throws {
        let fixture = StreamScrollFixture.Model(scenario: input.scenario)
        let window = try mount(fixture)
        defer { close(window) }
        let list = try await transcript(in: fixture)

        await fixture.start()
        #expect(!fixture.store.liveText.isEmpty)
        let initialGap = list.contentOffset.y + list.adjustedContentInset.top
        #expect(initialGap <= 2)
        await fixture.finish()
        let sample = try await settledSample(fixture)
        print("Stream scroll \(input.rawValue): \(sample.label)")
        #expect(sample.handoffFrames > 1, "the display link sampled multiple handoff frames")
        #expect(sample.maxGapAfterStream <= 2, "largest UIKit offset from newest was \(sample.maxGapAfterStream) pt")
        #expect(sample.upwardReversals == 0)
        #expect(sample.startMends == 0)
        #expect(sample.replyBlankFrames == 0)
        #expect(sample.modeChanges == 0)
        #expect(sample.missingListFrames == 0)
        #expect(sample.readingFrames == 0)
        #expect(sample.finalReplyFrames > 0, "the finalized reply was visible")
        if input == .agent || input == .agentClearFirst {
            #expect(sample.splitParts > 1, "the rendered reply was split into lazy rows")
        }
        if input.scenario.clearBeforeItem {
            #expect(sample.lateFrames > 0, "the clear was sampled before the item committed")
        }
        if input == .work { #expect(sample.workCollapsed, "the running WorkGroup reached its finished layout") }
    }

    enum ReadingSpot: String, CaseIterable, Sendable {
        case reply, history
    }

    @Test(arguments: ReadingSpot.allCases)
    func readingStaysOnTheSameLineWhenWorkFinishes(_ spot: ReadingSpot) async throws {
        let fixture = StreamScrollFixture.Model(scenario: .work)
        let window = try mount(fixture)
        defer { close(window) }
        let list = try await transcript(in: fixture)

        await fixture.start()
        let replyHeight = try await liveReplyHeight(in: fixture)
        let viewport = list.bounds.height
        try #require(replyHeight > viewport * 2, "the live reply spans several pages")
        let gap = spot == .reply ? viewport : replyHeight + viewport
        let oldestGap = list.contentSize.height + list.adjustedContentInset.top + list.adjustedContentInset.bottom - viewport
        try #require(gap < oldestGap, "history remains above the streamed reply")
        try await read(list, gap: gap)

        await fixture.finish()
        let sample = try await settledSample(fixture)
        print("Stream scroll reading \(spot.rawValue): \(sample.label)")
        #expect(sample.handoffFrames > 1)
        #expect(sample.readingFrames == sample.handoffFrames, "the handoff kept reading mode for every sampled frame")
        #expect(sample.workCollapsed, "the running WorkGroup finished while the reader remained in place")
        #expect(sample.maxAnchorDrift <= 2, "the visible line moved by \(sample.maxAnchorDrift) pt")
        #expect(sample.anchorMissingFrames == 0)
        #expect(sample.startMends == 0)
        #expect(sample.modeChanges == 0)
        #expect(sample.missingListFrames == 0)
        if spot == .reply {
            #expect(sample.readingLiveFrames > 0, "the live reply itself was the reading anchor")
        } else {
            #expect(sample.readingLiveFrames == 0, "a transcript line was the reading anchor")
        }
    }

    private func mount(_ model: StreamScrollFixture.Model) throws -> UIWindow {
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.frame = scene.coordinateSpace.bounds
        window.rootViewController = UIHostingController(rootView: StreamScrollFixture(model))
        window.isHidden = false
        return window
    }

    private func close(_ window: UIWindow) {
        window.isHidden = true
        window.rootViewController = nil
    }

    private func transcript(in fixture: StreamScrollFixture.Model) async throws -> UIScrollView {
        let deadline = ContinuousClock.now + .seconds(5)
        while ContinuousClock.now < deadline {
            if let list = fixture.handoff.list, list.contentSize.height > list.bounds.height { return list }
            try await Task.sleep(for: .milliseconds(20))
        }
        throw TestReadiness.transcriptUnavailable
    }

    private func settledSample(_ fixture: StreamScrollFixture.Model) async throws -> ScrollTrace.HandoffSummary {
        let deadline = ContinuousClock.now + .seconds(5)
        while ContinuousClock.now < deadline {
            let sample = fixture.handoff.summary
            if sample.settled { return sample }
            try await Task.sleep(for: .milliseconds(20))
        }
        throw TestReadiness.handoffDidNotSettle(fixture.handoff.summary.label)
    }

    private func liveReplyHeight(in fixture: StreamScrollFixture.Model) async throws -> CGFloat {
        let deadline = ContinuousClock.now + .seconds(5)
        while ContinuousClock.now < deadline {
            if let frame = fixture.handoff.liveFrame, frame.height > 1 { return frame.height }
            try await Task.sleep(for: .milliseconds(20))
        }
        throw TestReadiness.liveReplyUnavailable
    }

    private func read(_ list: UIScrollView, gap: CGFloat) async throws {
        // The same DEBUG input used by the chat's scroll measurement tool runs the real drag/release follow state.
        do {
            PagePerf.touch(list, true)
            defer { PagePerf.touch(list, false) }
            let target = CGPoint(x: list.contentOffset.x, y: gap - list.adjustedContentInset.top)
            list.setContentOffset(target, animated: false)
            try await Task.sleep(for: .milliseconds(250))
        }
        // Leave a display frame to capture the baseline after the follow state settles on reading.
        try await Task.sleep(for: .milliseconds(150))
        #expect(list.contentOffset.y + list.adjustedContentInset.top > ChatFollow.tolerance)
    }

    private enum TestReadiness: Error {
        case transcriptUnavailable
        case liveReplyUnavailable
        case handoffDidNotSettle(String)
    }
}

@MainActor
struct StreamScrollInvariantTests {
    @Test func theHandoffIncludesItsPreviousFrameAndTheFullSettleWindow() {
        let trace = ScrollTrace.Handoff()
        let live = ScrollTrace.HandoffFrame(newestGap: 0, following: true, reading: false, replyVisible: true)
        #expect(trace.record(live, now: 10, measuring: false, finished: false))
        #expect(trace.summary.handoffFrames == 0)

        var detached = live
        detached.newestGap = nil
        detached.replyVisible = false
        #expect(trace.record(detached, now: 10.02, measuring: true, finished: false))
        #expect(trace.summary.handoffFrames == 2)
        #expect(trace.summary.missingListFrames == 1)
        #expect(trace.summary.replyBlankFrames == 1)

        var finalized = live
        finalized.finalReplyVisible = true
        #expect(trace.record(finalized, now: 11, measuring: true, finished: true))
        #expect(trace.record(finalized, now: 11.5, measuring: true, finished: true))
        #expect(!trace.summary.settled)
        #expect(!trace.record(finalized, now: 12, measuring: true, finished: true))
        #expect(trace.summary.settled)
        #expect(trace.summary.finalReplyFrames == 3)
    }

    @Test func aClearedLiveReplyAndSplitFinalReplyCanBothStayAtTheNewestEdge() {
        var summary = ScrollTrace.HandoffSummary()
        var frame = ScrollTrace.HandoffFrame(newestGap: 0, following: true, reading: false, replyVisible: true,
                                             workLive: true)
        summary.record(frame)
        frame.waitingForItem = true
        frame.newestGap = 2
        summary.record(frame)
        frame.waitingForItem = false
        frame.finalReplyVisible = true
        frame.newestGap = 0
        frame.splitParts = 4
        frame.workLive = false
        frame.workFinished = true
        summary.record(frame)
        #expect(summary.handoffFrames == 3)
        #expect(summary.maxGapAfterStream == 2)
        #expect(summary.upwardReversals == 0)
        #expect(summary.replyBlankFrames == 0)
        #expect(summary.finalReplyFrames == 1)
        #expect(summary.lateFrames == 1)
        #expect(summary.splitParts == 4)
        #expect(summary.workCollapsed)
    }

    @Test func aSingleBadFrameCannotBeHiddenByLandingAtTheNewestEdge() {
        var summary = ScrollTrace.HandoffSummary()
        var frame = ScrollTrace.HandoffFrame(newestGap: 0, following: true, reading: false, replyVisible: true,
                                             startMends: 3)
        summary.record(frame)
        frame.newestGap = 72
        frame.replyVisible = false
        frame.startMends = 4
        summary.record(frame)
        frame.newestGap = 0
        frame.replyVisible = true
        frame.finalReplyVisible = true
        summary.record(frame)
        #expect(summary.maxGapAfterStream == 72)
        #expect(summary.upwardReversals == 1)
        #expect(summary.startMends == 1)
        #expect(summary.replyBlankFrames == 1)
        #expect(summary.finalReplyFrames == 1)
    }

    @Test func finishingWorkCannotUseNewestGeometryToChangeReadingIntent() {
        var follow = ChatFollow()
        follow.touched()
        follow.scrolled(gap: 900)
        follow.released()
        #expect(follow.mode == .reading && follow.holdsBack)

        var summary = ScrollTrace.HandoffSummary()
        var frame = ScrollTrace.HandoffFrame(newestGap: 900, following: follow.follows, reading: follow.mode == .reading,
                                             replyVisible: true, anchorY: 210, anchorIsLive: true, workLive: true)
        summary.record(frame)
        follow.scrolled(gap: 0)
        #expect(follow.mode == .reading && follow.holdsBack && !follow.follows)
        frame.newestGap = 0
        frame.anchorY = 213
        frame.workLive = false
        frame.workFinished = true
        summary.record(frame)
        frame.anchorY = nil
        summary.record(frame)
        frame.anchorY = 210
        frame.reading = false
        frame.following = true
        summary.record(frame)
        #expect(summary.maxAnchorDrift == 3)
        #expect(summary.anchorMissingFrames == 1)
        #expect(summary.readingFrames == 3)
        #expect(summary.modeChanges == 1)
        #expect(summary.workCollapsed)
    }

    @Test func aFinishedSplitReplyIgnoresTheLiveWorkRowsOldSpan() throws {
        let prompt = Item(id: "prompt", seq: 1, ts: nil, role: "user", kind: .text, text: "Explain the route.")
        let call = Item(id: "call", seq: 2, ts: nil, role: "assistant", kind: .toolUse, toolUseID: "call", toolName: "Read")
        let result = Item(id: "result", seq: 3, ts: nil, role: "user", kind: .toolResult, text: "Notes", toolUseID: "call")
        let answerText = (1...50).map { "Section \($0). The route’s distance and surroundings are recorded at each trail marker." }
            .joined(separator: "\n\n")
        #expect(answerText.utf8.count >= AnswerPartMemo.floor)
        let answer = Item(id: "reply", seq: 4, ts: nil, role: "assistant", kind: .text, text: answerText)
        let blocks = ChatStore.rebuild([prompt, call, result, answer], settled: nil).blocks
        let projector = ChatLines(openWork: [])
        let live = projector.build(blocks, live: prompt.id, streaming: true)
        let finished = ChatLines.splitAnswers(projector.build(blocks, live: nil))
        let workID = try #require(live.last?.id)
        #expect(workID == "w-" + prompt.id)
        #expect(finished.contains { $0.id == workID })
        let parts = finished.filter { $0.holds(answer.id) }
        try #require(parts.count > 1)
        #expect(parts.first?.id == answer.id)
        let newestID = try #require(parts.last?.id)
        #expect(finished.last?.id == newestID)

        let spacing: CGFloat = 16
        func misplaced(_ span: ChatRowSpan) -> Bool {
            ChatLines.isStartMisplaced(startY: 0, newestLine: span, newestLineID: newestID, beforeNewest: nil,
                                       beforeNewestID: nil, beforeNewestIsFirst: false, newestAlone: true,
                                       newestDrawn: true, newestExpectedVisible: true, spacing: spacing, slack: 1)
        }
        #expect(!misplaced(ChatRowSpan(id: workID, minY: 320, maxY: 368)))
        #expect(!misplaced(ChatRowSpan(id: newestID, minY: spacing, maxY: 800)))
        #expect(misplaced(ChatRowSpan(id: newestID, minY: 320, maxY: 800)))
    }
}
#endif
