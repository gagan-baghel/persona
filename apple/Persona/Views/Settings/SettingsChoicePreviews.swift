#if os(iOS)
import SwiftUI

/// Two examples of the same content. The setting remains the only control that changes the choice.
private struct SettingsChoicePreview<Example: View>: View {
    var title: String
    var identifier: String
    var selected: Bool?
    var firstLabel = String(localized: "Off")
    var secondLabel = String(localized: "On")
    var selectionLabel: String? = nil
    @ViewBuilder var example: (Bool) -> Example

    var body: some View {
        HStackLayout(alignment: .top, spacing: Theme.Space.s) {
            panel(firstLabel, alternative: false)
            panel(secondLabel, alternative: true)
        }
        .padding(.vertical, Theme.Space.xs)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("Preview of \(title) [Settings Preview]"))
        .accessibilityValue(selectionLabel ?? selected.map { $0 ? secondLabel : firstLabel } ?? "")
        .accessibilityIdentifier(identifier)
    }

    private func panel(_ label: String, alternative: Bool) -> some View {
        let chosen = selected == alternative
        let shape = RoundedRectangle(cornerRadius: Theme.Radius.control)

        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                Text(label).font(Theme.Font.captionStrong)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
                if chosen {
                    ThemedIcon(Theme.Icon.done).font(Theme.Font.captionStrong).foregroundStyle(Theme.accent)
                }
            }
            example(alternative)
        }
        .font(Theme.Font.caption)
        .foregroundStyle(.primary)
        .padding(Theme.Space.s)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Theme.card, in: shape)
        .overlay(shape.strokeBorder(chosen ? Theme.accent : Theme.cardStroke,
                                    lineWidth: chosen ? Theme.Size.rule : Theme.Size.hairline))
    }
}

struct SidebarConversationTreeSettingsPreview: View {
    let title: String
    let enabled: Bool

    var body: some View {
        SettingsChoicePreview(title: title, identifier: "settings-preview-sidebar-conversation-tree", selected: enabled) { expanded in
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                HStack(spacing: Theme.Space.xs) {
                    PersonaFace(size: Theme.Size.iconS, design: .mochi, state: expanded ? .working : .idle)
                    Text("Main Chat").font(Theme.Font.captionStrong)
                    if expanded {
                        Spacer(minLength: 0)
                        ThemedIcon(Theme.Icon.expand)
                    }
                }
                if expanded {
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        Label("Pick a meetup time [Sidebar Preview]", systemImage: Theme.Icon.todo)
                        Label("Check the forecast [Sidebar Preview]", systemImage: Theme.Icon.agents)
                    }
                    .foregroundStyle(.secondary)
                    .padding(.leading, Theme.Space.s)
                }
            }
        }
    }
}

struct DirectionBadgeSettingsPreview: View {
    let showsBadge: Bool
    var available: Bool = true

    var body: some View {
        SettingsChoicePreview(
            title: String(localized: "Direction Badge"),
            identifier: "settings-preview-direction-badge",
            selected: available ? showsBadge : nil,
            firstLabel: String(localized: "Hidden [Sidebar Visibility]"),
            secondLabel: String(localized: "Shown [Sidebar Visibility]"),
            selectionLabel: available ? nil : String(localized: "Unavailable [Settings Preview]")
        ) { shown in
            HStack(spacing: Theme.Space.xs) {
                Text("Weekend Trip [Direction Badge Preview]")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)
                if shown {
                    DirectionRowIndicator()
                }
                Spacer(minLength: 0)
            }
            .padding(Theme.Space.xs)
            .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control))
        }
        .opacity(available ? 1 : Theme.Fade.unavailable)
    }
}

#if os(iOS)
struct AgentIconSettingsPreview: View {
    var backdrop: AgentIconPrefs.Backdrop
    var badge: Bool

    private static let agent = CodingAgentAvatarModel(
        identity: CodingAgentIdentity(brand: Theme.Brand.claude, name: "Claude Code"), engine: .orca
    )

    var body: some View {
        SettingsChoicePreview(
            title: String(localized: "Agent Icon Backdrop"),
            identifier: "settings-preview-agent-icon",
            selected: backdrop == .circle,
            firstLabel: AgentIconPrefs.Backdrop.none.title,
            secondLabel: AgentIconPrefs.Backdrop.circle.title,
            selectionLabel: String(localized: "\(backdrop.title), \(badgeLabel(badge)) [Agent Icon Preview]")
        ) { framed in
            HStack(alignment: .top, spacing: Theme.Space.xs) {
                sample(framed ? .circle : .none, withBadge: false)
                sample(framed ? .circle : .none, withBadge: true)
            }
        }
    }

    private func sample(_ frame: AgentIconPrefs.Backdrop, withBadge: Bool) -> some View {
        let active = backdrop == frame && badge == withBadge
        return VStack(spacing: Theme.Space.xs) {
            CodingAgentAvatar(model: Self.agent, side: Theme.Size.wellL, decorative: true,
                             backdropOverride: frame, engineBadgeOverride: withBadge)
                .padding(Theme.Space.xs)
                .background(active ? Theme.Fill.well : Color.clear, in: RoundedRectangle(cornerRadius: Theme.Radius.control))
            Text(badgeLabel(withBadge))
                .foregroundStyle(Theme.Reply.secondaryInk)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity)
    }

    private func badgeLabel(_ withBadge: Bool) -> String {
        withBadge ? String(localized: "Badge On [Agent Icon Preview]") : String(localized: "Badge Off [Agent Icon Preview]")
    }
}

struct ComposerGlowSettingsPreview: View {
    var enabled: Bool

    var body: some View {
        SettingsChoicePreview(title: String(localized: "Glow While Replying"), identifier: "settings-preview-composer-glow",
                              selected: enabled) { glowing in
            HStack(spacing: Theme.Space.xs) {
                Text("Message [Settings Preview]").foregroundStyle(Theme.Reply.secondaryInk)
                Spacer(minLength: 0)
                ThemedIcon(Theme.Icon.send).foregroundStyle(Theme.Shell.ink)
            }
            .padding(.horizontal, Theme.Space.s)
            .padding(.vertical, Theme.Space.xs)
            .background(Theme.Shell.composer, in: Capsule())
            .overlay {
                if glowing {
                    Capsule().strokeBorder(
                        LinearGradient(colors: Theme.Shell.composerGlow, startPoint: .leading, endPoint: .trailing),
                        lineWidth: Theme.Size.rule
                    )
                    .shadow(color: Theme.Hue.purple, radius: Theme.Space.xs)
                } else {
                    Capsule().strokeBorder(Theme.Shell.composerStroke, lineWidth: Theme.Size.rule)
                }
            }
        }
    }
}

struct ReplyMotionSettingsPreview: View {
    var enabled: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var replay = 0

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            SettingsChoicePreview(title: String(localized: "Reply Animation"), identifier: "settings-preview-reply-motion",
                                  selected: enabled) { animated in
                ReplyMotionExample(animate: animated && enabled && !reduceMotion, replay: replay)
            }
            if enabled && !reduceMotion {
                Button { replay += 1 } label: {
                    Label("Replay Preview", systemImage: Theme.Icon.retry)
                        .lineLimit(1)
                        .scaledFrame(minHeight: Theme.Size.tapTarget)
                }
                .font(Theme.Font.caption)
                .buttonStyle(.borderless)
                .accessibilityIdentifier("settings-preview-reply-replay")
            }
        }
    }
}

private struct ReplyMotionExample: View {
    var animate: Bool
    var replay: Int
    @State private var wordCount = 2

    private struct Playback: Equatable {
        var animate: Bool
        var replay: Int
    }

    var body: some View {
        HStack(spacing: Theme.Space.xxs) {
            Text("See you [Reply Preview]").opacity(!animate || wordCount >= 1 ? 1 : 0)
            Text("soon. [Reply Preview]").opacity(!animate || wordCount >= 2 ? 1 : 0)
        }
        .padding(Theme.Space.xs)
        .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control))
        .task(id: Playback(animate: animate, replay: replay)) {
            guard animate else { return }
            wordCount = 0
            for word in 1...2 {
                do { try await Task.sleep(for: .seconds(Theme.Motion.revealTime)) }
                catch { return }
                withAnimation(Theme.Motion.reveal) { wordCount = word }
            }
        }
    }
}

struct CaptureHeaderSettingsPreview: View {
    var enabled: Bool

    var body: some View {
        SettingsChoicePreview(title: String(localized: "Persona Banner in Screenshots"), identifier: "settings-preview-capture-header",
                              selected: enabled) { banner in
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                HStack(spacing: Theme.Space.xs) {
                    if banner {
                        PersonaFace(size: Theme.Size.iconS, design: .mochi, state: .idle)
                        Text("Mochi").font(Theme.Font.captionStrong)
                        Spacer(minLength: 0)
                    } else {
                        ThemedIcon(Theme.Icon.back)
                        Text("Main Chat").font(Theme.Font.captionStrong)
                        Spacer(minLength: 0)
                        ThemedIcon(Theme.Icon.more)
                    }
                }
                .padding(Theme.Space.xs)
                .background(Theme.Fill.well, in: RoundedRectangle(cornerRadius: Theme.Radius.control))
                Text("The meeting starts at three. [Settings Preview]")
            }
        }
    }
}

struct LockScreenDetailsSettingsPreview: View {
    var showDetails: Bool?

    var body: some View {
        SettingsChoicePreview(title: String(localized: "Show Details on Lock Screen"), identifier: "settings-preview-lock-details",
                              selected: showDetails) { details in
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Label("1 Action Needs You [Lock Screen Preview]", systemImage: Theme.Icon.locked)
                    .font(Theme.Font.captionStrong)
                if details {
                    Text("Release Notes [Lock Screen Preview]")
                    Text("Allow sharing the draft? [Lock Screen Preview]").foregroundStyle(Theme.Reply.secondaryInk)
                } else {
                    Text("A permission is waiting. [Lock Screen Preview]").foregroundStyle(Theme.Reply.secondaryInk)
                }
            }
        }
    }
}

struct TranslationDisplaySettingsPreview: View {
    var mode: ReplyTranslationMode

    var body: some View {
        SettingsChoicePreview(
            title: String(localized: "Show Translation As"), identifier: "settings-preview-translation",
            selected: mode == .translation, firstLabel: ReplyTranslationMode.bilingual.title,
            secondLabel: ReplyTranslationMode.translation.title
        ) { translationOnly in
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                if !translationOnly {
                    Text(verbatim: "La reunión empieza a las tres.")
                }
                Text("The meeting starts at three. [Settings Preview]")
                    .foregroundStyle(translationOnly ? Color.primary : Theme.Reply.secondaryInk)
            }
        }
    }
}
#endif
#endif
