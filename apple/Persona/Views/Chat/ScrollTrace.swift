#if DEBUG
import QuartzCore
import SwiftUI
import UIKit
typealias TracedScroll = UIScrollView

/// `-scrollTrace YES`: one line per display frame about the chat list, written to a file (`url`), to tell
/// why the chat moved while a reply streamed (StreamingScrollTests; a recording says whether it did). The numbers are
/// UIKit's own, read on the frame: SwiftUI's geometry can lag a move made
/// from inside its callbacks (#1046). Columns: wall clock (s), offset, content height, inset top, inset bottom, a finger
/// on it (tracking / a trackpad gesture), gliding (decelerating / momentum), then the chat's own state (`ChatView`).
/// On the Mac a timer at 120 Hz stands in for the display link, which does not tick while the screen is locked.
@MainActor
final class ScrollTrace: NSObject {
    static let enabled = UserDefaults.standard.bool(forKey: "scrollTrace")
    static let shared = ScrollTrace()

    private var list: () -> TracedScroll? = { nil }
    private var state: () -> String = { "" }
    private var lines: [String] = []
    private var lastLine = ""
    private var lastFlush: CFTimeInterval = 0
    private var owner: ObjectIdentifier?
    private var link: CADisplayLink?
    private var started = false
    /// The app's Documents.
    private let url = URL.documentsDirectory.appending(path: "scroll-trace.txt")

    func start(owner: ObjectIdentifier, list: @escaping () -> TracedScroll?, state: @escaping () -> String) {
        self.owner = owner
        self.list = list
        self.state = state
        guard link == nil else { return }
        if !started {
            started = true
            Self.keepEarlier(url)
            try? Data().write(to: url)
        }
        let link = CADisplayLink(target: self, selector: #selector(tick))
        link.add(to: .main, forMode: .common)
        self.link = link
    }

    func stop(owner: ObjectIdentifier) {
        guard self.owner == owner else { return }
        link?.invalidate()
        link = nil
        self.owner = nil
        list = { nil }
        state = { "" }
    }

    /// The traces of the launches before this one stay beside it, `.1` the one just before, up to 16: a UI test run
    /// launches the app once per test, and only the last test's was left to read.
    private static func keepEarlier(_ url: URL) {
        let fm = FileManager.default, ext = url.pathExtension
        func earlier(_ n: Int) -> URL { url.deletingPathExtension().appendingPathExtension("\(n)").appendingPathExtension(ext) }
        try? fm.removeItem(at: earlier(16))
        for n in stride(from: 15, through: 1, by: -1) { try? fm.moveItem(at: earlier(n), to: earlier(n + 1)) }
        try? fm.moveItem(at: url, to: earlier(1))
    }

    @objc private func tick() {
        guard let l = list() else { return }
        let i = l.adjustedContentInset
        let (offset, height, top, bottom) = (l.contentOffset.y, l.contentSize.height, i.top, i.bottom)
        let (finger, glide) = (l.isTracking, l.isDecelerating)
        let body = String(format: "%.1f %.1f %.1f %.1f %d %d ", offset, height, top, bottom, finger ? 1 : 0, glide ? 1 : 0) + state()
        // Only frames where something changed: a minute at rest is one line.
        if body != lastLine {
            lines.append(String(format: "%.4f ", Date.now.timeIntervalSince1970) + body)
            lastLine = body
        }
        let now = CACurrentMediaTime()
        if now - lastFlush > 1, !lines.isEmpty {
            lastFlush = now
            let text = lines.joined(separator: "\n") + "\n"
            lines = []
            if let h = try? FileHandle(forWritingTo: url) {
                h.seekToEndOfFile()
                h.write(Data(text.utf8))
                try? h.close()
            }
        }
    }
}

extension ScrollTrace {
    struct HandoffFrame {
        var newestGap: CGFloat?
        var following: Bool
        var reading: Bool
        var replyVisible: Bool
        var finalReplyVisible = false
        var waitingForItem = false
        var anchorY: CGFloat?
        var anchorIsLive = false
        var startMends = 0
        var splitParts = 0
        var workLive = false
        var workFinished = false
    }

    struct HandoffSummary {
        static let tolerance: CGFloat = 2
        var handoffFrames = 0
        var maxGapAfterStream: CGFloat = 0
        var upwardReversals = 0
        var startMends = 0
        var replyBlankFrames = 0
        var finalReplyFrames = 0
        var readingFrames = 0
        var readingLiveFrames = 0
        var anchorMissingFrames = 0
        var maxAnchorDrift: CGFloat = 0
        var modeChanges = 0
        var missingListFrames = 0
        var lateFrames = 0
        var splitParts = 0
        var workCollapsed = false
        var settled = false

        private var firstFrame: HandoffFrame?
        private var excursion: CGFloat?
        private var sawLiveWork = false

        mutating func record(_ frame: HandoffFrame) {
            if firstFrame == nil { firstFrame = frame }
            guard let first = firstFrame else { return }
            handoffFrames += 1
            if frame.following != first.following || frame.reading != first.reading { modeChanges += 1 }
            if frame.newestGap == nil { missingListFrames += 1 }
            startMends = max(startMends, frame.startMends - first.startMends)
            splitParts = max(splitParts, frame.splitParts)
            if frame.waitingForItem { lateFrames += 1 }
            if frame.finalReplyVisible { finalReplyFrames += 1 }
            sawLiveWork = sawLiveWork || frame.workLive
            workCollapsed = workCollapsed || sawLiveWork && frame.workFinished
            if first.following {
                if let gap = frame.newestGap {
                    maxGapAfterStream = max(maxGapAfterStream, abs(gap))
                    if let peak = excursion, abs(gap) < peak - Self.tolerance {
                        upwardReversals += 1
                        excursion = nil
                    }
                    if abs(gap) > Self.tolerance { excursion = max(excursion ?? 0, abs(gap)) }
                }
                if !frame.replyVisible { replyBlankFrames += 1 }
            }
            if first.reading {
                if frame.reading { readingFrames += 1 }
                if frame.anchorIsLive { readingLiveFrames += 1 }
                if let start = first.anchorY, let now = frame.anchorY {
                    maxAnchorDrift = max(maxAnchorDrift, abs(now - start))
                } else {
                    anchorMissingFrames += 1
                }
            }
        }

        var label: String {
            let decimals = "maxGapAfterStream=\(maxGapAfterStream) maxAnchorDrift=\(maxAnchorDrift)"
            return "handoffFrames=\(handoffFrames) settled=\(settled ? 1 : 0) " + decimals
                + " upwardReversals=\(upwardReversals) startMends=\(startMends) replyBlankFrames=\(replyBlankFrames)"
                + " finalReplyFrames=\(finalReplyFrames) readingFrames=\(readingFrames) readingLiveFrames=\(readingLiveFrames)"
                + " anchorMissingFrames=\(anchorMissingFrames) modeChanges=\(modeChanges) missingListFrames=\(missingListFrames)"
                + " lateFrames=\(lateFrames) splitParts=\(splitParts) workCollapsed=\(workCollapsed ? 1 : 0) "
        }
    }

    /// The offline fixture reads real UIKit geometry once per display refresh, including frames between AX queries.
    @MainActor final class Handoff {
        static let liveID = "streaming-reply"
        private(set) var summary = HandoffSummary()
        weak var list: UIScrollView?
        fileprivate var views: [String: DrawnProbe.Weak] = [:]
        private var ticker: FrameTicker?
        private var finishedAt: CFTimeInterval?
        private var readingAnchor: String?
        private var beforeHandoff: HandoffFrame?

        var liveFrame: CGRect? { frame(Self.liveID) }

        func start(_ sample: @escaping (_ time: CFTimeInterval) -> Bool) {
            stop()
            ticker = FrameTicker(sample)
        }

        func stop() {
            ticker?.stop()
            ticker = nil
        }

        func frame(_ id: String) -> CGRect? {
            guard let view = views[id]?.view, let window = view.window else { return nil }
            if let presentation = view.layer.presentation(), let w = window.layer.presentation() {
                return presentation.convert(presentation.bounds, to: w)
            }
            return view.convert(view.bounds, to: window)
        }

        func anchor(in viewport: CGRect, locking: Bool) -> (y: CGFloat?, live: Bool) {
            if !locking || readingAnchor == nil {
                readingAnchor = views.keys.min { a, b in
                    distance(a, in: viewport) < distance(b, in: viewport)
                }.flatMap { distance($0, in: viewport).isFinite ? $0 : nil }
            }
            guard let id = readingAnchor else { return (nil, false) }
            return (frame(id)?.minY, id == Self.liveID)
        }

        private func distance(_ id: String, in viewport: CGRect) -> CGFloat {
            guard let box = frame(id), box.height > 1, box.intersects(viewport) else { return .infinity }
            if box.minY <= viewport.midY, viewport.midY <= box.maxY { return 0 }
            return min(abs(box.minY - viewport.midY), abs(box.maxY - viewport.midY))
        }

        func record(_ frame: HandoffFrame, now: CFTimeInterval, measuring: Bool, finished: Bool) -> Bool {
            guard measuring else {
                beforeHandoff = frame
                return true
            }
            if summary.handoffFrames == 0, let beforeHandoff { summary.record(beforeHandoff) }
            summary.record(frame)
            if finished, finishedAt == nil { finishedAt = now }
            summary.settled = finishedAt.map { now - $0 >= 0.75 } ?? false
            return !summary.settled
        }
    }

    struct RowProbe: UIViewRepresentable {
        let handoff: Handoff
        let id: String

        func makeUIView(context: Context) -> Probe {
            let view = Probe()
            view.isUserInteractionEnabled = false
            return view
        }

        func updateUIView(_ view: Probe, context: Context) {
            view.handoff = handoff
            view.id = id
            view.register()
        }

        final class Probe: UIView {
            weak var handoff: Handoff?
            var id = ""

            override func didMoveToWindow() {
                super.didMoveToWindow()
                register()
            }

            func register() {
                guard let handoff else { return }
                if window != nil {
                    handoff.views[id] = DrawnProbe.Weak(view: self)
                } else if handoff.views[id]?.view === self {
                    handoff.views[id] = nil
                }
            }
        }
    }
}
#endif
