import PersonaWire
import Testing
@testable import Persona

struct ExtensionTableTests {
    @Test func sortingCyclesThroughNumericOrderAndBackToTheSourceOrder() {
        let table = ExtensionTableComponent(columns: [
            ExtensionTableColumn(title: "Quantity"),
            ExtensionTableColumn(title: "Batch"),
        ], rows: [
            ["10", "Batch 10"], ["2.2", "Batch 2"], ["-3", "Batch 3"], ["2.20", "Batch 20"], ["2.10", "Batch 21"],
        ], sortable: true)
        var display = ExtensionTablePresentation(table: table)
        #expect(display.sortedRows == nil)

        display.cycleSort(column: 0, in: table)
        #expect(display.direction(in: 0) == .ascending)
        #expect(display.sortedRows == [2, 4, 1, 3, 0])

        display.cycleSort(column: 0, in: table)
        #expect(display.direction(in: 0) == .descending)
        #expect(display.sortedRows == [0, 1, 3, 4, 2])

        display.cycleSort(column: 0, in: table)
        #expect(display.direction(in: 0) == nil)
        #expect(display.sortedRows == nil)

        display.cycleSort(column: 0, in: table)
        display.cycleSort(column: 1, in: table)
        #expect(display.direction(in: 0) == nil)
        #expect(display.direction(in: 1) == .ascending)
        #expect(display.sortedRows == [1, 2, 0, 3, 4])
    }

    @Test func stylesFollowOriginalRowsWhenSorted() throws {
        let rows = [["10", "Sun"], ["2", "Moon"], ["5", "Star"]]
        let table = ExtensionTableComponent(columns: [
            ExtensionTableColumn(title: "Score"),
            ExtensionTableColumn(title: "Name"),
        ], rows: rows, sortable: true, cellStyles: [
            ExtensionTableCellStyle(row: 0, col: 0, tone: "positive", badge: ExtensionBadge(text: "Highest")),
            ExtensionTableCellStyle(row: 1, col: 1, tone: "caution"),
            ExtensionTableCellStyle(row: 2, col: 0, badge: ExtensionBadge(text: "Midpoint")),
            ExtensionTableCellStyle(row: 8, col: 9, tone: "danger"),
        ])
        var display = ExtensionTablePresentation(table: table)

        display.cycleSort(column: 0, in: table)
        let orderedRows = try #require(display.sortedRows)
        #expect(orderedRows.map { table.rows[$0][1] } == ["Moon", "Star", "Sun"])
        #expect(orderedRows.map { display.style(row: $0, column: 0)?.badge?.text } == [nil, "Midpoint", "Highest"])
        #expect(orderedRows.map { display.style(row: $0, column: 1)?.tone } == ["caution", nil, nil])
        #expect(display.style(row: 0, column: 0)?.tone == "positive")
        #expect(display.style(row: 8, column: 9) == nil)
        #expect(table.rows == rows)
    }

    @Test func liveUpdatesReapplyOrClearTheCurrentSort() {
        var table = ExtensionTableComponent(columns: [ExtensionTableColumn(title: "Score")],
                                            rows: [["10"], ["2"]], sortable: true)
        var display = ExtensionTablePresentation(table: table)
        display.cycleSort(column: 0, in: table)
        #expect(display.sortedRows == [1, 0])

        table.rows = [["1"], ["8"], ["3"]]
        display.update(table)
        #expect(display.sortedRows == [0, 2, 1])

        table.sortable = nil
        display.update(table)
        display.cycleSort(column: 0, in: table)
        #expect(display.sortedRows == nil)
        #expect(display.direction(in: 0) == nil)
    }
}
