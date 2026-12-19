import PersonaKit
import SwiftUI
import UIKit

/// The image viewer's pages on the phone: a paging scroll view of zooming pictures that UIKit owns end to end (#5678).
/// It replaced a page-style `TabView`, which now and then stopped between two pages (a strip of the neighbour showing)
/// when the viewer re-rendered mid-swipe: a picture finishing decoding swapped its page's view, the selection changed,
/// or the pan was cancelled. Here SwiftUI updates only hand the pictures to existing pages and never move the scroll
/// view while a finger or a glide is moving it; `index` changes once a swipe has come to rest; and whenever the pages
/// come to rest off a page boundary (a cancelled pan, an interrupted animation, a new size) they move to the nearest
/// whole page (`PagerMath`).
struct ImagePagerView: UIViewRepresentable {
    var count: Int
    var images: [Int: UIImage]
    @Binding var index: Int
    var onTap: () -> Void
    var onPull: (CGFloat) -> Void
    var onPullEnd: (Bool) -> Void
    /// A page came on (or next to) the screen without its picture: load it.
    var onNeed: (Int) -> Void
    /// Pages whose picture did not load (#182): they draw `failure` instead of a spinner.
    var failed: Set<Int> = []
    var failure: (Int) -> AnyView = { _ in AnyView(EmptyView()) }
    /// What covers the page's edges now (the bars when shown, else the status bar and the Home indicator): a zoomed
    /// picture scrolls clear of it (#18225).
    var obscured: ZoomInsets = .zero
    /// The bars are hidden: the viewer's `.statusBarHidden` is on (the pager tells UIKit to look again).
    var barsHidden = false
    var presentsSheet = false

    func makeUIView(context: Context) -> PagerScrollView { PagerScrollView() }

    func updateUIView(_ v: PagerScrollView, context: Context) {
        let index = $index
        v.handlers = .init(tap: onTap, pull: onPull, pullEnd: onPullEnd, need: onNeed, failure: failure,
                           page: { i in if index.wrappedValue != i { index.wrappedValue = i } })
        v.update(count: count, images: images, failed: failed, page: index.wrappedValue)
        v.obscured = obscured
        v.setChrome(barsHidden: barsHidden, presentsSheet: presentsSheet)
    }
}

final class PagerScrollView: UIScrollView, UIScrollViewDelegate {
    struct Handlers {
        var tap: () -> Void = {}
        var pull: (CGFloat) -> Void = { _ in }
        var pullEnd: (Bool) -> Void = { _ in }
        var need: (Int) -> Void = { _ in }
        /// What a page that did not load says.
        var failure: (Int) -> AnyView = { _ in AnyView(EmptyView()) }
        /// The pages came to rest on this one.
        var page: (Int) -> Void = { _ in }
    }

    var handlers = Handlers()
    var obscured: ZoomInsets = .zero {
        didSet { if obscured != oldValue { pages.values.forEach { $0.obscured = obscured } } }
    }
    #if os(iOS)
    private weak var statusBarOwner: UIViewController?
    private weak var statusBarWindow: UIWindow?
    private var statusBarRevision = 0
    private var barsHidden = false
    private var presentsSheet = false
    #endif
    private var count = 0
    private var images: [Int: UIImage] = [:]
    private var failed: Set<Int> = []
    /// The page at rest (where a size change keeps the pages).
    private var page = 0
    private var pages: [Int: PagerPage] = [:]
    private var laidOutSize: CGSize = .zero
    /// A move to a whole page this view started is under way (`setContentOffset(_:animated:)`).
    private var moving = false
    #if DEBUG
    var testPageCount: Int { count }
    func testZoom(page i: Int) -> ZoomScrollView? { pages[i]?.testZoom }
    #endif

    init() {
        super.init(frame: .zero)
        isPagingEnabled = true
        showsHorizontalScrollIndicator = false
        showsVerticalScrollIndicator = false
        contentInsetAdjustmentBehavior = .never
        scrollsToTop = false
        backgroundColor = .clear
        delegate = self
        panGestureRecognizer.addTarget(self, action: #selector(panned(_:)))
        #if DEBUG
        ImagePagingProbe.shared.attach(self)
        #endif
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func setChrome(barsHidden: Bool, presentsSheet: Bool) {
        #if os(iOS)
        guard barsHidden != self.barsHidden || presentsSheet != self.presentsSheet else { return }
        self.barsHidden = barsHidden
        self.presentsSheet = presentsSheet
        refreshStatusBar()
        #endif
    }

    #if os(iOS)
    /// The viewer hides the status bar with its bars (`.statusBarHidden`), but its full-screen cover is presented over
    /// full screen, which leaves the status bar to the page under it unless it captures it: the status bar stayed over
    /// the picture (#18225).
    override func didMoveToWindow() {
        super.didMoveToWindow()
        statusBarRevision += 1
        statusBarOwner = nil
        guard let window else {
            let previous = statusBarWindow
            statusBarWindow = nil
            DispatchQueue.main.async { [weak previous] in
                if let previous { ToastWindowHook.refreshStatusBar(for: previous) }
            }
            return
        }
        statusBarWindow = nil
        var responder: UIResponder? = self
        while let r = responder, !(r is UIViewController) { responder = r.next }
        guard var presented = responder as? UIViewController else { return }
        while let parent = presented.parent { presented = parent }
        // A viewer pushed in the file sheet leaves status bar ownership to that sheet and its presenter.
        guard presented.presentingViewController != nil,
              presented.modalPresentationStyle == .overFullScreen || presented.modalPresentationStyle == .fullScreen else { return }
        statusBarOwner = presented
        statusBarWindow = window
        if presented.modalPresentationStyle == .overFullScreen {
            presented.modalPresentationCapturesStatusBarAppearance = true
        }
        refreshStatusBar()
    }

    private func refreshStatusBar() {
        statusBarRevision += 1
        guard statusBarOwner != nil, !presentsSheet else { return }
        followStatusBar(revision: statusBarRevision, frames: 30)
    }

    /// Wait for SwiftUI to apply the preference. An older refresh cannot reach a new window or a sheet in transition.
    private func followStatusBar(revision: Int, frames: Int) {
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(16)) { [weak self] in
            guard let self, revision == self.statusBarRevision, let owner = self.statusBarOwner,
                  let window = self.statusBarWindow, self.window === window, !owner.isBeingDismissed else { return }
            if owner.presentedViewController == nil, !owner.isBeingPresented,
               owner.prefersStatusBarHidden == self.barsHidden || frames == 0 {
                owner.setNeedsStatusBarAppearanceUpdate()
                ToastWindowHook.refreshStatusBar(for: window)
            } else if frames > 0 {
                self.followStatusBar(revision: revision, frames: frames - 1)
            }
        }
    }
    #endif

    private var resting: Bool { !isTracking && !isDragging && !isDecelerating }

    /// A drag mostly downward is the page's pull to close, not a swipe: the pages' pan would otherwise take it first
    /// (a scroll view's pan starts in any direction once it can scroll in one).
    override func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
        if g === panGestureRecognizer {
            let v = panGestureRecognizer.velocity(in: self)
            if v.y > 0, v.y > abs(v.x) { return false }
        }
        return super.gestureRecognizerShouldBegin(g)
    }

    /// From SwiftUI: how many, the pictures so far, the ones that did not load, the page it wants (a thumbnail tapped,
    /// or the one it opened on).
    func update(count: Int, images: [Int: UIImage], failed: Set<Int> = [], page wanted: Int) {
        if count != self.count { self.count = count; setNeedsLayout() }
        #if DEBUG
        ImagePagingProbe.shared.updated(images, previous: self.images)
        #endif
        self.images = images
        self.failed = failed
        for (i, p) in pages { show(p, i) }
        let target = min(max(0, wanted), max(0, count - 1))
        // A swipe under way decides where it ends; the binding catches up when it comes to rest.
        guard target != page, resting, !moving else { return }
        let jump = abs(target - page) > 1 || window == nil || bounds.width == 0 || Theme.Motion.reduced
        page = target
        if jump {
            contentOffset.x = PagerMath.offset(page: target, width: bounds.width, count: count)
            setNeedsLayout()
        } else {
            moving = true
            setContentOffset(CGPoint(x: PagerMath.offset(page: target, width: bounds.width, count: count), y: 0), animated: true)
        }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        let size = bounds.size
        let content = CGSize(width: size.width * CGFloat(count), height: size.height)
        if contentSize != content { contentSize = content }
        if size != laidOutSize {
            // First layout, rotation, a new window size: stay on the page.
            laidOutSize = size
            moving = false
            contentOffset.x = PagerMath.offset(page: page, width: size.width, count: count)
        }
        layoutPages()
        // At rest between two pages (a pan the system cancelled, a move cut short): finish on a whole page. Not from
        // inside layout: the move scrolls, which lays out again.
        if resting, !moving, !PagerMath.isAligned(offset: contentOffset.x, width: size.width, count: count) {
            DispatchQueue.main.async { [weak self] in self?.settle() }
        }
    }

    /// Lays out the pages on screen and one on each side; the rest are dropped (a picture zoomed in starts fitted
    /// again when it comes back, as in Photos).
    private func layoutPages() {
        guard bounds.width > 0, count > 0 else {
            pages.values.forEach { $0.removeFromSuperview() }
            pages = [:]
            return
        }
        let live = PagerMath.livePages(offset: contentOffset.x, width: bounds.width, count: count)
        for (i, p) in pages where !live.contains(i) {
            p.removeFromSuperview()
            pages[i] = nil
        }
        for i in live {
            let p = pages[i] ?? makePage(i)
            let frame = CGRect(x: PagerMath.offset(page: i, width: bounds.width, count: count), y: 0, width: bounds.width, height: bounds.height)
            if p.frame != frame { p.frame = frame }
        }
    }

    private func makePage(_ i: Int) -> PagerPage {
        let p = PagerPage(index: i)
        p.obscured = obscured
        p.handlers = .init(
            tap: { [weak self] in self?.handlers.tap() },
            pull: { [weak self] in self?.handlers.pull($0) },
            pullEnd: { [weak self] in self?.handlers.pullEnd($0) },
            // Pulling down only on a page at rest, never while the pages move sideways. Not `resting`: a finger on
            // the screen is already `isTracking`, before anyone knows which way it goes.
            canPull: { [weak self] in
                guard let self else { return false }
                return !isDragging && !isDecelerating && !moving && PagerMath.isAligned(offset: contentOffset.x, width: bounds.width, count: count)
            })
        pages[i] = p
        addSubview(p)
        show(p, i)
        // One that did not load waits for Retry.
        if images[i] == nil, !failed.contains(i) { handlers.need(i) }
        return p
    }

    private func show(_ p: PagerPage, _ i: Int) {
        p.show(images[i], failure: images[i] == nil && failed.contains(i) ? handlers.failure(i) : nil)
    }

    /// Ends on the nearest whole page, then says which.
    private func settle() {
        guard resting, count > 0, bounds.width > 0 else { return }
        let x = contentOffset.x
        let target = PagerMath.nearestPage(offset: x, width: bounds.width, count: count)
        let to = PagerMath.offset(page: target, width: bounds.width, count: count)
        if PagerMath.isAligned(offset: x, width: bounds.width, count: count) || Theme.Motion.reduced {
            moving = false
            if x != to { contentOffset.x = to }
            arrive(at: target)
        } else {
            moving = true
            setContentOffset(CGPoint(x: to, y: 0), animated: true)
        }
    }

    private func arrive(at i: Int) {
        for (j, p) in pages where j != i { p.resetZoom() }
        page = i
        handlers.page(i)
        #if DEBUG
        ImagePagingProbe.shared.settled(i)
        #endif
    }

    // MARK: UIScrollViewDelegate

    func scrollViewWillBeginDragging(_ scrollView: UIScrollView) { moving = false }

    func scrollViewDidEndDragging(_ scrollView: UIScrollView, willDecelerate decelerate: Bool) {
        if !decelerate { settle() }
    }

    func scrollViewDidEndDecelerating(_ scrollView: UIScrollView) { settle() }

    func scrollViewDidEndScrollingAnimation(_ scrollView: UIScrollView) {
        moving = false
        settle()
    }

    /// A pan the system took away (a call, Control Center, another gesture) may stop without the delegate's end: settle.
    @objc private func panned(_ g: UIPanGestureRecognizer) {
        // Capture the actual callback state before the DEBUG hook requests a UIKit cancellation. A changed callback
        // must not masquerade as a cancelled callback just because the hook disabled the recognizer inside it.
        let state = g.state
        #if DEBUG
        ImagePagingProbe.shared.pan(g)
        #endif
        guard state == .cancelled || state == .failed else { return }
        #if DEBUG
        ImagePagingProbe.shared.terminalAction()
        #endif
        DispatchQueue.main.async { [weak self] in self?.settle() }
    }
}

/// One page: a spinner until its picture is there, then the zooming picture; what the viewer says instead when the
/// picture did not load (#182). That is SwiftUI inside the page, so a swipe starting on it still turns the page and it
/// moves with the page.
final class PagerPage: UIView {
    var handlers = ZoomScrollView.Handlers()
    var obscured: ZoomInsets = .zero { didSet { zoom?.obscured = obscured } }
    private let index: Int
    private let spinner = UIActivityIndicatorView(style: .medium)
    private var zoom: ZoomScrollView?
    private var failure: UIHostingController<AnyView>?

    init(index: Int) {
        self.index = index
        super.init(frame: .zero)
        backgroundColor = .clear
        clipsToBounds = true
        spinner.hidesWhenStopped = true
        addSubview(spinner)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func show(_ image: UIImage?, failure said: AnyView? = nil) {
        if image == nil {
            zoom?.removeFromSuperview()
            zoom = nil
        }
        if let said, image == nil {
            spinner.stopAnimating()
            if let failure { failure.rootView = said; return }
            let host = UIHostingController(rootView: said)
            host.view.backgroundColor = .clear
            host.safeAreaRegions = [] // the viewer's bars sit over the page; the words center in the whole page
            host.view.frame = bounds
            host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            addSubview(host.view)
            failure = host
            return
        }
        failure?.view.removeFromSuperview()
        failure = nil
        guard let image else {
            spinner.startAnimating()
            return
        }
        spinner.stopAnimating()
        if let zoom {
            zoom.handlers = handlers
            zoom.setImage(image)
            return
        }
        let z = ZoomScrollView(image: image)
        z.handlers = handlers
        z.obscured = obscured
        z.frame = bounds
        z.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        // UI tests find the page under the middle of the screen by this (ImageViewerTests).
        z.accessibilityIdentifier = "viewer-page-\(index)"
        addSubview(z)
        zoom = z
    }

    func resetZoom() { zoom?.resetZoom() }

    #if DEBUG
    var testZoom: ZoomScrollView? { zoom }
    #endif

    override func layoutSubviews() {
        super.layoutSubviews()
        spinner.center = CGPoint(x: bounds.midX, y: bounds.midY)
    }
}

/// UIScrollView-backed zooming: native pinch, pan, bounce; double tap zooms in just enough to fill the page, the
/// tapped point staying under the finger (or back); a single tap calls `tap`. Fitted, the picture fills the page under
/// the bars; zoomed in, it scrolls clear of what covers the page's edges (`obscured`), so every edge of it can be
/// brought into view (#18225). At the fitted size a one-finger downward drag pulls the picture away: it follows the
/// finger and shrinks, `pull` reports how far (0…1), and `pullEnd` says whether to close.
final class ZoomScrollView: UIScrollView, UIScrollViewDelegate {
    struct Handlers {
        var tap: () -> Void = {}
        var pull: (CGFloat) -> Void = { _ in }
        var pullEnd: (Bool) -> Void = { _ in }
        var canPull: () -> Bool = { true }
    }

    let imageView = UIImageView()
    var handlers = Handlers()
    /// What covers the page's edges (the viewer's bars, the status bar, the Home indicator). Changing it never moves the
    /// picture: a side that narrows waits for the picture to be scrolled back from it (`ZoomMath.heldInsets`).
    var obscured: ZoomInsets = .zero {
        didSet { if obscured != oldValue { applyInsets(hold: true) } }
    }
    private var lastBounds: CGSize = .zero
    /// The pull recognizer's delegate: kept apart, as a UIView's own `gestureRecognizerShouldBegin` is asked about
    /// every recognizer on it, the scroll view's pan and pinch too.
    private lazy var pullGate = PullGate(view: self)

    init(image: UIImage) {
        super.init(frame: .zero)
        imageView.image = image
        imageView.contentMode = .scaleAspectFit
        addSubview(imageView)
        showsVerticalScrollIndicator = false
        showsHorizontalScrollIndicator = false
        contentInsetAdjustmentBehavior = .never
        decelerationRate = .fast
        backgroundColor = .clear
        delegate = self
        let double = UITapGestureRecognizer(target: self, action: #selector(doubleTapped(_:)))
        double.numberOfTapsRequired = 2
        let single = UITapGestureRecognizer(target: self, action: #selector(singleTapped))
        single.require(toFail: double)
        let pull = UIPanGestureRecognizer(target: self, action: #selector(pulled(_:)))
        pull.delegate = pullGate
        addGestureRecognizer(double)
        addGestureRecognizer(single)
        addGestureRecognizer(pull)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    var isFitted: Bool { zoomScale <= minimumZoomScale + 0.01 }

    func setImage(_ image: UIImage) {
        guard let previous = imageView.image, previous !== image else { return }
        let oldFit = ZoomMath.fittedSize(image: previous.size, in: bounds.size)
        let newFit = ZoomMath.fittedSize(image: image.size, in: bounds.size)
        imageView.image = image
        if abs(oldFit.width - newFit.width) < Theme.Size.rule, abs(oldFit.height - newFit.height) < Theme.Size.rule {
            maximumZoomScale = max(zoomScale, ZoomMath.maxScale(image: image.size, fitted: newFit, screenScale: traitCollection.displayScale))
            return
        }
        lastBounds = .zero
        setNeedsLayout()
    }

    func resetZoom() {
        if !isFitted { setZoomScale(minimumZoomScale, animated: false) }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard bounds.size != lastBounds, let img = imageView.image, img.size.width > 0, img.size.height > 0 else { return }
        lastBounds = bounds.size
        // Fit the image at 1x, allow up to 5x of its pixel size (at least 3x of the fitted size).
        let fit = ZoomMath.fittedSize(image: img.size, in: bounds.size)
        zoomScale = 1
        imageView.transform = .identity
        imageView.frame = CGRect(origin: .zero, size: fit)
        contentSize = fit
        minimumZoomScale = 1
        maximumZoomScale = ZoomMath.maxScale(image: img.size, fitted: fit, screenScale: traitCollection.displayScale) // this view's display (iPhone Duo has two)
        applyInsets(hold: false)
    }

    /// The scroll insets for the picture at its zoom: centered while fitted, clear of `obscured` once zoomed in.
    /// `hold`: a side that would narrow under the picture where it is stays, so it never moves by itself.
    private func applyInsets(hold: Bool) {
        let content = contentSize
        guard content.width > 0, content.height > 0, bounds.width > 0 else { return }
        let wanted = ZoomMath.scrollInsets(content: content, bounds: bounds.size, obscured: isFitted ? .zero : obscured)
        let current = ZoomInsets(top: contentInset.top, left: contentInset.left, bottom: contentInset.bottom, right: contentInset.right)
        let next = hold ? ZoomMath.heldInsets(wanted: wanted, current: current, offset: contentOffset, content: content, bounds: bounds.size) : wanted
        guard next != current else { return }
        contentInset = UIEdgeInsets(top: next.top, left: next.left, bottom: next.bottom, right: next.right)
    }

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { imageView }

    func scrollViewDidZoom(_ scrollView: UIScrollView) { applyInsets(hold: false) }

    /// A side held after the bars went narrows as the picture is scrolled back from it.
    func scrollViewDidScroll(_ scrollView: UIScrollView) { applyInsets(hold: true) }

    @objc private func singleTapped() { handlers.tap() }

    @objc private func doubleTapped(_ g: UITapGestureRecognizer) {
        let animated = !Theme.Motion.reduced
        if !isFitted {
            setZoomScale(minimumZoomScale, animated: animated)
        } else {
            let scale = ZoomMath.doubleTapScale(fitted: imageView.bounds.size, bounds: bounds.size, maximum: maximumZoomScale)
            let finger = g.location(in: self)
            let shown = CGPoint(x: finger.x - contentOffset.x, y: finger.y - contentOffset.y)
            zoom(to: ZoomMath.doubleTapRect(at: g.location(in: imageView), finger: shown, scale: scale, bounds: bounds.size), animated: animated)
        }
        Haptics.tap()
    }

    @objc private func pulled(_ g: UIPanGestureRecognizer) {
        let t = g.translation(in: self)
        let progress = ZoomMath.pullProgress(translation: t.y, height: bounds.height)
        switch g.state {
        case .changed:
            // A second finger: it was a pinch after all. Ends the pull and restores the picture.
            let pinching = pinchGestureRecognizer.map { $0.state == .began || $0.state == .changed } ?? false
            guard ZoomMath.pullGoesOn(touches: g.numberOfTouches, pinching: pinching) else {
                g.isEnabled = false
                g.isEnabled = true
                return
            }
            let scale = 1 - 0.3 * progress
            imageView.transform = CGAffineTransform(translationX: t.x, y: t.y).scaledBy(x: scale, y: scale)
            handlers.pull(progress)
        case .ended, .cancelled, .failed:
            if g.state == .ended, ZoomMath.pullCloses(translation: t.y, velocity: g.velocity(in: self).y) {
                handlers.pullEnd(true)
            } else {
                resetPull()
                handlers.pullEnd(false)
            }
        default: break
        }
    }

    private func resetPull() {
        if Theme.Motion.reduced {
            UIView.performWithoutAnimation { imageView.transform = .identity }
        } else {
            UIView.animate(withDuration: 0.25, delay: 0, usingSpringWithDamping: 0.85, initialSpringVelocity: 0) {
                self.imageView.transform = .identity
            }
        }
    }

    /// Only a one-finger downward drag at the fitted size, on a page at rest, pulls (`ZoomMath.pullBegins`); two fingers
    /// pinch, sideways goes to the pager, a zoomed picture pans.
    private final class PullGate: NSObject, UIGestureRecognizerDelegate {
        weak var view: ZoomScrollView?
        init(view: ZoomScrollView) { self.view = view }

        func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
            guard let pan = g as? UIPanGestureRecognizer, let v = view else { return false }
            return ZoomMath.pullBegins(fitted: v.isFitted, pageAtRest: v.handlers.canPull(), touches: pan.numberOfTouches,
                                       velocity: pan.velocity(in: v))
        }
    }
}
