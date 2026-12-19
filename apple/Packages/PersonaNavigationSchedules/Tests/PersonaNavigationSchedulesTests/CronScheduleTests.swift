import Foundation
import Testing
import PersonaNavigationSchedules

@Test func visualPresetsCompileAndParseWithLocalizationArguments() throws {
    let morning = try #require(CronTime(hour: 9, minute: 30))
    let late = try #require(CronTime(hour: 23, minute: 59))
    let examples: [(CronPreset, String)] = [
        (.daily(morning), "30 9 * * *"),
        (.weekdays(morning), "30 9 * * 1-5"),
        (.weekly(morning, [.monday, .wednesday, .sunday]), "30 9 * * 1,3,7"),
        (.monthly(late, day: 31), "59 23 31 * *"),
        (.interval(.minutes(5)), "*/5 * * * *"),
        (.interval(.minutes(15)), "*/15 * * * *"),
        (.interval(.hours(1, minute: 0)), "0 * * * *"),
        (.interval(.hours(6, minute: 17)), "17 */6 * * *")
    ]
    for (preset, expression) in examples {
        let compiled = try CronSchedule(preset: preset)
        #expect(compiled.validatedExpression == expression)
        #expect(compiled.description == .preset(preset))
        #expect(CronSchedule(expression: expression) == compiled)
    }
    #expect(try CronPreset.weekly(morning, [.sunday, .monday, .monday]).compile() == "30 9 * * 1,7")
    #expect(CronSchedule(expression: "30 9 * * 1,0").description == .preset(.weekly(morning, [.monday, .sunday])))
    #expect(CronSchedule(expression: "30 9 * * 1,0").validatedExpression == "30 9 * * 1,0")
}

@Test(arguments: [
    "  */30 9-18 * * MON-FRI  ", "\t0 9,18 * * *\n", "0 9 1,15 * *", "0 9 * * 5,1",
    "0 9 * * 1,1", "0 9 * * 1-5/2", "0 9 * jAn,JUL SUN", "0 9 * * 5-7",
    "@daily", "@HOURLY", "@annually", "@midnight", "@weekly", "@monthly", "@yearly",
    "00 09 * * *", "5/15 * * * *", "0 9 ? * MON", "*/25 * * * *", "0 */5 * * *",
    "0 9 */2 * MON", "0 0 30 FEB MON"
])
func validCustomCronRoundTripsExactly(expression: String) {
    let schedule = CronSchedule(expression: expression)
    #expect(schedule.description == .custom)
    #expect(schedule.expression.utf8.elementsEqual(expression.utf8))
    #expect(schedule.validatedExpression == expression)
}

@Test func cronValidationRejectsBadSyntaxAndImpossibleOrTooFrequentRules() {
    let examples: [(String, CronValidationError)] = [
        ("", .empty), (" \t ", .empty), ("0 9 * *", .fieldCount(4)), ("0 0 9 * * *", .fieldCount(6)),
        ("60 * * * *", .invalidField(.minute)), ("0 24 * * *", .invalidField(.hour)),
        ("0 0 0 * *", .invalidField(.dayOfMonth)), ("0 0 * 13 *", .invalidField(.month)),
        ("0 0 * * 8", .invalidField(.dayOfWeek)), ("0 0 * * NODAY", .invalidField(.dayOfWeek)),
        ("0 18-9 * * *", .invalidField(.hour)), ("0 9 * * 5-7/2", .invalidField(.dayOfWeek)),
        ("*/0 * * * *", .invalidField(.minute)), ("@reboot", .unsupportedAlias),
        ("@daily 9", .unsupportedAlias), ("@every 5m", .elapsedIntervalAlias),
        ("TZ=Asia/Tokyo 0 9 * * *", .embeddedTimeZone), ("cron_tz=UTC 0 9 * * *", .embeddedTimeZone),
        ("0 0 30 2 *", .noMatchingDate),
        ("*/3 * * * *", .tooFrequent(gap: 3, minimum: 5)),
        ("0,58 9,10 * * *", .tooFrequent(gap: 2, minimum: 5)),
        ("0,58 23,0 * * *", .tooFrequent(gap: 2, minimum: 5)),
        ("*/7 * * * *", .tooFrequent(gap: 4, minimum: 5))
    ]
    for (expression, problem) in examples {
        let draft = CronSchedule(expression: expression)
        #expect(draft.description == .invalid(problem), "\(expression)")
        #expect(draft.validatedExpression == nil)
        #expect(draft.expression == expression)
    }
}

@Test func matchesVixieDayRulesAndPermitsLeapDaysAndMonthly31st() throws {
    let date = try #require(ISO8601DateFormatter().date(from: "2027-03-01T00:00:00Z"))
    #expect(CronSchedule(expression: "0 0 29 FEB *", referenceDate: date).description == .custom)
    #expect(CronSchedule(expression: "0 0 31 * *", referenceDate: date).validatedExpression != nil)
    // A restricted weekday can match even if the equally restricted day of month never exists.
    #expect(CronSchedule(expression: "0 0 30 FEB MON", referenceDate: date).description == .custom)
    // A leading wildcard step requires both day fields to match (February has no 31st).
    #expect(CronSchedule(expression: "0 0 31 FEB */2", referenceDate: date).description == .invalid(.noMatchingDate))
    #expect(CronSchedule(expression: "0,58 9,11 * * *", referenceDate: date).description == .custom)
}

@Test func incompletePresetsCannotCompile() throws {
    let time = try #require(CronTime(hour: 9, minute: 0))
    #expect(CronTime(hour: 24, minute: 0) == nil)
    #expect(CronTime(hour: 9, minute: 60) == nil)
    #expect(throws: CronPresetError.weekdaysRequired) { try CronPreset.weekly(time, []).compile() }
    #expect(throws: CronPresetError.invalidMonthDay) { try CronPreset.monthly(time, day: 32).compile() }
    #expect(throws: CronPresetError.invalidInterval) { try CronPreset.interval(.minutes(25)).compile() }
    #expect(throws: CronPresetError.invalidInterval) { try CronPreset.interval(.hours(5, minute: 0)).compile() }
    #expect(throws: CronPresetError.invalidInterval) { try CronPreset.interval(.hours(1, minute: 60)).compile() }
}
