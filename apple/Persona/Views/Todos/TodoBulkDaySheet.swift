import SwiftUI

/// Change Date › Pick a Date… while selecting several to-dos (#23288): one day for every picked to-do, as the web's day
/// picker does; a to-do due at a time keeps its time on that day (`TodoBulkPlan.due`), which the line under it says.
struct TodoBulkDaySheet: View {
    var count: Int
    var save: (Date) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var day = Date.now

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    DatePicker("Due", selection: $day, displayedComponents: [.date])
                        .datePickerStyle(.graphical)
                        .accessibilityIdentifier("todos.bulk.day")
                } header: {
                    Text("\(count) to-dos [To-dos Select]")
                } footer: {
                    Text("To-dos due at a time keep their time.")
                }
            }
            .themedPage()
            .navigationTitle(String(localized: "Change Due Date"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose { dismiss() }
                SheetConfirm(id: "todos.bulk.daySave", name: String(localized: "Save")) {
                    save(day)
                    dismiss()
                }
            }
        }
    }
}
