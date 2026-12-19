#if os(iOS)
import AVFoundation
import QuartzCore
import SwiftUI
import UIKit

/// The avatar's video in its box on the call screen (#29298, #30533, docs/apple/calls.md "The avatar's video"): a
/// display layer the call's avatar (`VoiceAvatar`) fills, one picture per step of a display link that runs only while
/// the video is wanted (the page seen, a mode with video, motion allowed). Each step asks the avatar which picture is due
/// by the voice the owner hears; a picture already shown is not drawn again. Drawn only; the box (`CallAvatarStage`)
/// places it by the picture's shape and decides when it is in front of the poster (`VoiceAvatar.showing`).
struct CallAvatarVideo: UIViewRepresentable {
    let avatar: VoiceAvatar
    /// The display link runs.
    let runs: Bool
    /// The pictures fill the round face (its corners cut by the circle anyway); off, the whole picture fits the box
    /// (the large video: never cut).
    var fills = true

    func makeUIView(context: Context) -> CallAvatarVideoView {
        let view = CallAvatarVideoView()
        view.avatar = avatar
        return view
    }

    func updateUIView(_ view: CallAvatarVideoView, context: Context) {
        view.avatar = avatar
        view.running = runs
        view.fills = fills
    }

    static func dismantleUIView(_ view: CallAvatarVideoView, coordinator: ()) {
        view.running = false
    }
}

/// The display layer and its display link (`CallAvatarVideo`).
final class CallAvatarVideoView: UIView {
    override class var layerClass: AnyClass { AVSampleBufferDisplayLayer.self }

    weak var avatar: VoiceAvatar?
    var fills = true {
        didSet { if fills != oldValue { display.videoGravity = fills ? .resizeAspectFill : .resizeAspect } }
    }
    var running = false {
        didSet { if running != oldValue { sync() } }
    }
    private var link: CADisplayLink?

    private var display: AVSampleBufferDisplayLayer { layer as! AVSampleBufferDisplayLayer } // swiftlint:disable:this force_cast

    override init(frame: CGRect) {
        super.init(frame: frame)
        display.videoGravity = .resizeAspectFill
        isUserInteractionEnabled = false
        isAccessibilityElement = false
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        sync()
    }

    /// The link runs while the view is in a window and running; the avatar is 25 pictures a second, so 30 steps do.
    private func sync() {
        let wanted = running && window != nil
        if wanted, link == nil {
            let link = CADisplayLink(target: CallAvatarVideoTick(self), selector: #selector(CallAvatarVideoTick.step))
            link.preferredFrameRateRange = CAFrameRateRange(minimum: 24, maximum: 30, preferred: 30)
            link.add(to: .main, forMode: .common)
            self.link = link
        } else if !wanted, let link {
            link.invalidate()
            self.link = nil
        }
    }

    fileprivate func step() {
        guard let picture = avatar?.picture(), let sample = VoiceAvatarDecoder.displaySample(picture) else { return }
        let renderer = display.sampleBufferRenderer
        if renderer.status == .failed { renderer.flush() }
        renderer.enqueue(sample)
    }
}

/// The display link's target: it holds the view weakly (a link keeps its target).
private final class CallAvatarVideoTick: NSObject {
    private weak var view: CallAvatarVideoView?

    init(_ view: CallAvatarVideoView) {
        self.view = view
    }

    @objc func step() {
        view?.step()
    }
}
#endif
