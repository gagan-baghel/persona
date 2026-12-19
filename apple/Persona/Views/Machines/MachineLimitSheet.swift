import PersonaWire
import SwiftUI

/// Which limit sheet is up: the machine and the alert its chip showed when tapped. The sheet reads the machine's latest
/// sample again while it is open (`MachineLimitItem.live`), and keeps this one if the problem has gone meanwhile.
nonisolated struct MachineLimitItem: Identifiable, Hashable, Sendable {
    var ref: MachineRef
    var name: String
    var alert: MetricAlert

    struct ID: Hashable, Sendable {
        var ref: MachineRef
        var kind: MetricAlert.Kind
    }

    var id: ID { ID(ref: ref, kind: alert.kind) }

    /// The same alert in the machine's latest sample, or the one tapped when the sample no longer has it.
    func live(_ metrics: MachineMetrics?, cores: Int?) -> MetricAlert {
        guard let s = metrics?.latest else { return alert }
        return MetricAlert.of(s, cores: cores).first { $0.kind == alert.kind } ?? alert
    }
}

/// What a Too many processes or Too many open files chip opens (#20496, docs/server/machines.md "Health problems"), the
/// web's `AlertLimits.tsx` in three parts: what is wrong (the count against its limit, the program holding ended
/// processes when the node names one), why it matters (and that Persona starts no new Agents there while it is
/// critical), and what to do.
struct MachineLimitSheet: View {
    var machineName: String
    var alert: MetricAlert
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    figure
                    if let culprit {
                        Text("\(culprit) holds \(Int64(alert.problem?.culpritCount ?? 0).formatted()) processes that ended but were never cleaned up.")
                            .font(Theme.Font.secondary)
                            .accessibilityIdentifier("machine.limit.culprit")
                    }
                } header: {
                    Text("What's Wrong")
                }
                Section {
                    Text(Self.why(alert.kind)).font(Theme.Font.secondary)
                    if alert.level == .critical {
                        Text("Persona doesn't start new Agents here until this is resolved.")
                            .font(Theme.Font.secondaryMedium)
                            .accessibilityIdentifier("machine.limit.refused")
                    }
                } header: {
                    Text("Why [Machine Limits]")
                }
                Section {
                    Text(Self.whatToDo(alert.kind, culprit: culprit)).font(Theme.Font.secondary)
                } header: {
                    Text("What You Can Do")
                }
            }
            .navigationTitle(machineName)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { SheetClose(id: "machine.limit.close") { dismiss() } }
        }
        // Large: what to do is the point, and a medium sheet cut it off below the fold.
        .presentationDetents([.large])
        .accessibilityIdentifier("machine.limit.\(alert.kind == .openFiles ? "open_files" : "processes")")
    }

    /// The alert's name with its level's icon, then the count against its limit over a bar.
    private var figure: some View {
        let p = alert.problem
        let color = MetricColor.level(alert.level)
        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(spacing: Theme.Space.sm) {
                ThemedIcon(alert.level == .critical ? Theme.Icon.critical : Theme.Icon.errorFilled).foregroundStyle(color)
                Text(MetricAlert.title(alert.kind)).font(Theme.Font.heading)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(alert.level == .critical ? String(localized: "Critical: \(MetricAlert.title(alert.kind))")
                                                         : String(localized: "Warning: \(MetricAlert.title(alert.kind))"))
            HStack(spacing: Theme.Space.s) {
                Text(alert.kind == .openFiles ? String(localized: "Files Persona has open") : String(localized: "Processes"))
                    .font(Theme.Font.secondary).foregroundStyle(.secondary).lineLimit(1)
                Spacer(minLength: Theme.Space.s)
                Text(MetricFormat.ofLimit(p?.used ?? 0, p?.limit ?? 0))
                    .font(Theme.Font.bodyStrong.monospacedDigit()).lineLimit(1)
                    .accessibilityIdentifier("machine.limit.count")
            }
            ProgressView(value: p?.share ?? 0)
                .tint(color)
                .accessibilityHidden(true)
        }
        .padding(.vertical, Theme.Space.xs)
    }

    private var culprit: String? {
        guard let c = alert.problem?.culprit?.trimmingCharacters(in: .whitespacesAndNewlines), !c.isEmpty else { return nil }
        return c
    }

    /// What the limit is and what fails at it.
    static func why(_ kind: MetricAlert.Kind) -> String {
        kind == .openFiles
            ? String(localized: "Persona on this computer keeps a file open for every terminal, connection and log, up to a limit. At the limit it can't open more: new Agents and terminals fail.")
            : String(localized: "Every program the computer's user runs, Agents and their tools included, counts toward a limit set for that user (or for the service Persona runs as). At the limit nothing new can start: Agents fail to start, and commands inside them fail.")
    }

    /// What the user can do about it.
    static func whatToDo(_ kind: MetricAlert.Kind, culprit: String?) -> String {
        if kind == .openFiles { return String(localized: "Restart Persona on this computer.") }
        if let culprit {
            return String(localized: "Quit \(culprit) (or restart the computer) to free its ended processes. If it keeps happening, update \(culprit) or raise the limit for that user or service.")
        }
        return String(localized: "Quit programs you don't need, or restart the computer. If it keeps happening, raise the limit for that user or service.")
    }
}
