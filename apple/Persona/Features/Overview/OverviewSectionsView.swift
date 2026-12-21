import PersonaWire
import SwiftUI

// Below-the-tiles sections for Morning Overview (#23301):
// - OverviewNeedsYouSection: existing Hub owner-waiting items with direct tap-through.
// - OverviewTodaySection: all-day strip, timed items in order, crisp "Now" divider at `nowIndex`, clean empty state.

struct OverviewSectionHeading: View {
    var title: String
    var symbol: String? = nil
    var tint: Color = .secondary
    var count: Int? = nil

    var body: some View {
        HStack(spacing: Theme.Space.xs) {
            if let symbol {
                ThemedIcon(symbol)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(tint)
            }
            Text(title)
                .font(Theme.Font.heading)
                .foregroundStyle(Color.primary)
                .lineLimit(1)
                .accessibilityAddTraits(.isHeader)
            if let count, count > 0 {
                CountBadge(count: count, look: .needs, label: StateName.count(.needsYou, count))
            }
            Spacer(minLength: Theme.Space.flush)
        }
        .padding(.horizontal, Theme.Space.xs)
    }
}

// MARK: - Needs You Section

struct OverviewNeedsYouSection: View {
    var items: [OverviewNeedsYouItem]
    var onOpen: (OverviewDestination) -> Void

    var body: some View {
        if !items.isEmpty {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                OverviewSectionHeading(
                    title: StateName.needsYou.text,
                    symbol: Theme.Icon.needsYou,
                    tint: StatusPalette.needsYou.text,
                    count: items.count
                )

                VStack(alignment: .leading, spacing: Theme.Space.flush) {
                    ForEach(items) { item in
                        if item.id != items.first?.id {
                            Divider()
                                .padding(.leading, Theme.Size.wellS + Theme.Space.m)
                        }
                        Button {
                            onOpen(item.destination)
                        } label: {
                            HStack(spacing: Theme.Space.m) {
                                ThemedIcon(item.symbol)
                                    .font(Theme.Font.secondaryStrong)
                                    .foregroundStyle(StatusPalette.needsYou.text)
                                    .scaledFrame(width: Theme.Size.wellS, height: Theme.Size.wellS)
                                    .background(StatusPalette.needsYou.tint, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                                    Text(item.title)
                                        .font(Theme.Font.secondaryStrong)
                                        .foregroundStyle(Color.primary)
                                        .lineLimit(1)
                                    if let subtitle = item.subtitle {
                                        Text(subtitle)
                                            .font(Theme.Font.caption)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(2)
                                    }
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)
                                ThemedIcon(Theme.Icon.disclosure)
                                    .font(Theme.Font.label)
                                    .foregroundStyle(.tertiary)
                            }
                            .padding(.vertical, Theme.Space.s)
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("overview.needsYou.\(item.id)")
                    }
                }
                .card()
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("overview.section.needsYou")
        }
    }
}

// MARK: - Today Timeline Section

struct OverviewTodaySection: View {
    var snapshot: OverviewTodaySnapshot
    var onOpen: (OverviewDestination) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            OverviewSectionHeading(
                title: String(localized: "overview.today.title", defaultValue: "Today", comment: "Overview Today timeline section title"),
                symbol: Theme.Icon.today,
                tint: Theme.accent
            )

            if snapshot.isEmpty {
                EmptyStateView(
                    symbol: Theme.Icon.calendarView,
                    title: String(localized: "overview.today.emptyTitle", defaultValue: "Nothing scheduled today", comment: "Overview Today timeline empty state title"),
                    message: String(localized: "overview.today.emptyMessage", defaultValue: "Meetings, due to-dos, and routines for today will appear here.", comment: "Overview Today timeline empty state message")
                )
                .frame(maxWidth: .infinity)
                .card()
                .accessibilityIdentifier("overview.today.empty")
            } else {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    if !snapshot.allDay.isEmpty {
                        allDayStrip
                        if !snapshot.timed.isEmpty {
                            Divider()
                        }
                    }

                    if !snapshot.timed.isEmpty {
                        timedList
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .card()
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("overview.section.today")
    }

    private var allDayStrip: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            ForEach(snapshot.allDay) { row in
                timelineRow(row, isAllDay: true)
            }
        }
        .accessibilityIdentifier("overview.today.allDay")
    }

    private var timedList: some View {
        let clampedNow = min(max(snapshot.nowIndex, 0), snapshot.timed.count)
        let beforeNow = Array(snapshot.timed.prefix(clampedNow))
        let afterNow = Array(snapshot.timed.dropFirst(clampedNow))
        return VStack(alignment: .leading, spacing: Theme.Space.xs) {
            ForEach(beforeNow) { row in
                timelineRow(row, isAllDay: false)
            }
            OverviewNowDivider(timeLabel: snapshot.nowLabel)
            ForEach(afterNow) { row in
                timelineRow(row, isAllDay: false)
            }
        }
        .accessibilityIdentifier("overview.today.timed")
    }

    @ViewBuilder
    private func timelineRow(_ row: OverviewTimelineRow, isAllDay: Bool) -> some View {
        let content = HStack(spacing: Theme.Space.s) {
            Text(row.timeText)
                .font(Theme.Font.label.monospacedDigit())
                .foregroundStyle(row.isOngoing ? Theme.accent : .secondary)
                .lineLimit(1)
                .scaledFrame(width: Theme.Size.box50, alignment: .leading)

            ThemedIcon(row.symbol)
                .font(Theme.Font.caption)
                .foregroundStyle(Self.iconColor(row))
                .scaledFrame(width: Theme.Size.markM)

            Text(row.title)
                .font(row.isOngoing ? Theme.Font.secondaryStrong : Theme.Font.secondary)
                .foregroundStyle(row.isPast ? .secondary : Color.primary)
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)

            if let statusText = row.statusText {
                Text(statusText)
                    .font(Theme.Font.label)
                    .foregroundStyle(Self.statusTextColor(row.statusTone))
                    .lineLimit(1)
            } else if let endText = row.endText, !isAllDay {
                Text(endText)
                    .font(Theme.Font.label.monospacedDigit())
                    .foregroundStyle(.tertiary)
                    .lineLimit(1)
            }
        }
        .padding(.vertical, Theme.Space.xs)
        .contentShape(.rect)

        if let destination = row.destination {
            Button { onOpen(destination) } label: { content }
                .buttonStyle(.plain)
                .accessibilityIdentifier("overview.today.row.\(row.id)")
        } else {
            content
                .accessibilityIdentifier("overview.today.row.\(row.id)")
        }
    }

    private static func iconColor(_ row: OverviewTimelineRow) -> Color {
        if let tone = row.statusTone {
            switch tone {
            case .positive: return Theme.positive
            case .working: return StatusPalette.working.dot
            case .caution: return Theme.caution
            case .danger: return Theme.danger
            case .neutral: return .secondary
            }
        }
        if row.isOngoing { return Theme.accent }
        if row.isPast { return .secondary }
        switch row.kind {
        case .meeting: return Theme.accent
        case .todo: return Theme.Hue.blue
        case .routine: return Theme.Hue.purple
        case .event: return Theme.Hue.orange
        }
    }

    private static func statusTextColor(_ tone: OverviewRowTone?) -> Color {
        switch tone {
        case .positive: return Theme.positive
        case .working: return StatusPalette.working.text
        case .caution: return Theme.cautionText
        case .danger: return Theme.danger
        case .neutral, nil: return .secondary
        }
    }
}

/// Crisp "Now" indicator line placed at `TodayTimeline.nowIndex`.
struct OverviewNowDivider: View {
    var timeLabel: String

    var body: some View {
        HStack(spacing: Theme.Space.xs) {
            Text(timeLabel)
                .font(Theme.Font.labelStrong.monospacedDigit())
                .foregroundStyle(Theme.CalendarGrid.today)
                .lineLimit(1)
                .scaledFrame(width: Theme.Size.box50, alignment: .leading)
            Circle()
                .fill(Theme.CalendarGrid.today)
                .scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
            Rectangle()
                .fill(Theme.CalendarGrid.today)
                .frame(height: Theme.Size.line)
                .frame(maxWidth: .infinity)
        }
        .padding(.vertical, Theme.Space.xxs)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(String(localized: "overview.today.now", defaultValue: "Now \(timeLabel)", comment: "VoiceOver label for the current time divider in Today timeline"))
        .accessibilityIdentifier("overview.today.now")
    }
}
