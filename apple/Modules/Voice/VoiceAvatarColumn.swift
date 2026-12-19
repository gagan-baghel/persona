import SwiftUI

#if os(iOS)
/// An iPad's voice chat in the app with a talking-head avatar (#30533, docs/apple/calls.md "The avatar's video"): its
/// box (`VoiceAvatarBox`, the call screen's: the poster, the video and the voice's orb cross-fading in place) in a column
/// beside the conversation, from under the conversation's top bar (`top`), as wide as the picture is at the column's
/// height between 30% and 40% of the page (`VoiceAvatarLayout.columnWidth`) and as tall as the picture is at that width
/// (`columnHeight`): the box has the video's shape, the page around it. Only on a regular width with a mode that shows
/// the avatar (⋯ › Avatar Display; Voice Only: none, and no video asked for), and while there is something of it to show
/// (the video possible, or a poster). A tap while the voice speaks interrupts it, as the orb does. It reads the call
/// itself; the page only places it.
struct VoiceAvatarColumn: View {
    let key: SessionKey
    /// The conversation's top bar's height: the column starts under it.
    let top: CGFloat
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var policy = CallMotionPolicy.shared
    /// The column's slot: its width and the height it may grow into.
    @State private var slot: CGSize = .zero

    var body: some View {
        if sizeClass == .regular, let call = VoiceCalls.shared.call(on: key), call.surface == .phone, !call.phase.isEnded,
           let avatar = call.avatar {
            let motion = policy.allows(reduceMotion: reduceMotion)
            let place = VoiceAvatarLayout.shownPlace(avatar.mode, negotiated: avatar.negotiated,
                                                     video: motion && avatar.state != .off, poster: avatar.poster.covers,
                                                     page: CGSize(width: 2, height: 1), needsRoom: false)
            if place != .none {
                Color.clear
                    .frame(maxHeight: .infinity)
                    .containerRelativeFrame(.horizontal) { width, _ in
                        VoiceAvatarLayout.columnWidth(page: width, height: slot.height, aspect: avatar.aspect)
                    }
                    .onGeometryChange(for: CGSize.self) { $0.size } action: { now in
                        if abs(slot.width - now.width) >= 1 || abs(slot.height - now.height) >= 1 { slot = now }
                    }
                    .overlay(alignment: .top) {
                        VisibleWork { visible in
                            box(call, avatar, motion: motion)
                                .modifier(CallAvatarSeen(avatar: avatar, seen: visible && motion))
                        }
                        .environment(\.scenePhase, policy.foreground ? .active : .inactive)
                        .frame(width: slot.width,
                               height: VoiceAvatarLayout.columnHeight(width: slot.width, room: slot.height, aspect: avatar.aspect))
                        .clipShape(.rect(cornerRadius: Theme.Radius.panel, style: .continuous))
                    }
                    .padding(.top, top + Theme.Space.l)
                    .padding([.leading, .bottom], Theme.Space.l)
                    .transition(.opacity)
            }
        }
    }

    private func box(_ call: VoiceConversation, _ avatar: VoiceAvatar, motion: Bool) -> some View {
        let status = VoiceBarStatus.make(phase: call.phase, link: call.link, muted: call.muted, working: false, held: call.held)
        let speaking = status.orb == .speaking
        return VoiceAvatarBox(avatar: avatar, place: .column, motion: motion, interrupt: speaking ? { call.interruptSpeech() } : nil,
                              id: "voice-avatar") { _, hidden in
            // Hidden under the poster or the video, it holds still (`idle` has no clock).
            VoiceOrb(phase: hidden ? .idle : status.orb, level: { [levels = call.levels] in Double(speaking ? levels.output : levels.input) },
                     size: Theme.Size.callAvatar)
        }
    }
}
#endif
