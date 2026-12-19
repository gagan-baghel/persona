import Foundation
import PersonaWire
import SwiftUI

/// Screenshots and UI checks without a hub (DEBUG): `-showWeeklyReviewSample YES` gives Settings › Weekly Review a
/// sample review whose presenter opens on page `-weeklyReviewPage <n>` (0 first). Its words stand for the hub's, which
/// come in the owner's language, so the sample is in Chinese or English after the device. Release builds have none.
nonisolated enum WeeklyReviewSample {
    struct Sample {
        let settings: WeeklyReviewSettings
        let list: [WeeklyReviewSummary]
        let review: WeeklyReview
    }

    /// The page a presenter opens on: 0, or the sample's chosen page.
    static var startPage: Int {
        #if DEBUG
        max(0, UserDefaults.standard.integer(forKey: "weeklyReviewPage"))
        #else
        0
        #endif
    }

    /// DEBUG `-openWeeklyReviewSample YES`: Settings › Weekly Review opens at launch and presents the sample review.
    @MainActor static func launch() {
        #if DEBUG
        // `-weeklyReviewPushLink /reviews/2026-W49`: what a tap on the review's push runs (#19126; there is no push in
        // a test build): the push's link through `PushLink` to the modules, once the shell is up.
        if let link = UserDefaults.standard.string(forKey: "weeklyReviewPushLink"), let url = PushLink.url([PushLink.key: link]) {
            Task { @MainActor in
                for _ in 0..<40 where AppModel.shared.tabRouter == nil { try? await Task.sleep(for: .milliseconds(250)) }
                try? await Task.sleep(for: .milliseconds(300))
                _ = Modules.registry.handle(url)
            }
            return
        }
        #if os(iOS)
        // `-showReviewCallSample YES`: the review meeting's call page on the sample review (#19127).
        if UserDefaults.standard.bool(forKey: "showReviewCallSample") {
            Task { @MainActor in
                // Once the shell is up, then two seconds, as the urgent call's sample waits.
                for _ in 0..<40 where AppModel.shared.tabRouter == nil { try? await Task.sleep(for: .milliseconds(250)) }
                try? await Task.sleep(for: .seconds(2))
                WeeklyReviewCalls.shared.showSample()
            }
            return
        }
        #endif
        guard UserDefaults.standard.bool(forKey: "openWeeklyReviewSample") else { return }
        // `-weeklyReviewPresent NO`: the settings page alone.
        presentsOnOpen = UserDefaults.standard.string(forKey: "weeklyReviewPresent") == nil || UserDefaults.standard.bool(forKey: "weeklyReviewPresent")
        Task { @MainActor in
            // The shell opens Settings only once it is up (`showSettings`): wait for it, at most ten seconds.
            for _ in 0..<40 where AppModel.shared.tabRouter == nil { try? await Task.sleep(for: .milliseconds(250)) }
            try? await Task.sleep(for: .milliseconds(300))
            AppModel.shared.settingsPath = NavigationPath([SettingsPage.module(WeeklyReviewModule.page)])
            AppModel.shared.showSettings()
        }
        #endif
    }

    #if DEBUG
    /// The settings page presents the sample review once when it first opens (`-openWeeklyReviewSample`).
    @MainActor static var presentsOnOpen = false

    @MainActor static let current: Sample? = UserDefaults.standard.bool(forKey: "showWeeklyReviewSample")
        || UserDefaults.standard.bool(forKey: "openWeeklyReviewSample") ? make() : nil

    private static func make() -> Sample {
        let zh = Locale.preferredLanguages.first?.hasPrefix("zh") == true
        func w(_ en: String, _ chinese: String) -> String { zh ? chinese : en }
        let id = WeeklyReviewID(rawValue: "2026-W49")
        let from = "2026-11-28T00:00:00+08:00", to = "2026-12-04T17:00:00+08:00"
        let title = w("Week 49 review", "第 49 周回顾") // i18n-ignore: sample hub data
        func m(_ label: String, _ v: Int, _ unit: WeeklyReviewUnit) -> WeeklyReviewMeasure { .init(label: label, value: v, unit: unit) }
        func hours(_ peak: Int) -> [Int] {
            (0..<24).map { h in (9...11).contains(h) ? peak + h % 3 : (14...17).contains(h) ? max(0, peak - 2) : h == 22 ? 1 : 0 }
        }
        let dates = ["2026-11-28", "2026-11-29", "2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04"]
        let pages: [WeeklyReviewPage] = [
            .init(kind: .summary, title: w("The week in numbers", "这周的几个数字"), lead: w("12 done, 8 new.", "完成 12 件，新增 8 件。"), // i18n-ignore: sample hub data
                  measures: [m(w("Done", "完成"), 12, .todos), m(w("New", "新增"), 8, .todos), // i18n-ignore: sample hub data
                             m(w("Messages to Persona", "发给 Persona 的消息"), 64, .messages)], // i18n-ignore: sample hub data
                  script: w("A busy week: you finished 12 to-dos and added 8, and wrote to me 64 times.", // i18n-ignore: sample hub data
                            "这周挺忙：完成了 12 件待办，新增 8 件，给我发了 64 条消息。")), // i18n-ignore: sample hub data
            .init(kind: .highlights, title: w("What mattered", "这周的要点"), // i18n-ignore: sample hub data
                  items: [.init(text: w("The sign-in redesign shipped", "登录页改版上线了"), detail: w("Tests pass; it goes out on Monday", "测试都过了，周一发布")), // i18n-ignore: sample hub data
                          .init(text: w("The billing proposal has its outline", "账单方案有了大纲"), detail: w("Decided in the weekly sync", "周会上定下来的")), // i18n-ignore: sample hub data
                          .init(text: w("Two days went to reviewing Agents' work", "两天主要在看 Agent 的产出"))], // i18n-ignore: sample hub data
                  script: w("The sign-in redesign shipped, and the billing proposal now has its outline. Two days went to reviewing the Agents' work.", // i18n-ignore: sample hub data
                            "登录页改版上线了，账单方案也有了大纲。另外有两天主要在看 Agent 的产出。")), // i18n-ignore: sample hub data
            .init(kind: .done, title: w("What got done", "做成了什么"), // i18n-ignore: sample hub data
                  items: [.init(text: w("Ship the sign-in redesign", "登录页改版上线"), project: "example-app", at: "2026-12-03T15:20:00+08:00"), // i18n-ignore: sample hub data
                          .init(text: w("Write the release notes", "写完发布说明"), project: "example-app", at: "2026-12-03T10:05:00+08:00"), // i18n-ignore: sample hub data
                          .init(text: w("Draft the billing proposal", "账单方案初稿"), project: "example-billing", at: "2026-12-02T18:40:00+08:00")], // i18n-ignore: sample hub data
                  more: 9),
            .init(kind: .stuck, title: w("What has not moved", "卡在哪"), // i18n-ignore: sample hub data
                  lead: w("3 open to-dos have not changed in three days or more.", "3 件待办三天以上没有变化。"), // i18n-ignore: sample hub data
                  items: [.init(text: w("Review the billing proposal", "评审账单方案"), detail: w("Unchanged for 6 days", "6 天没有变化"), project: "example-billing"), // i18n-ignore: sample hub data
                          .init(text: w("Confirm the icons with the designer", "联系设计师确认图标"), detail: w("Unchanged for 4 days", "4 天没有变化"))], // i18n-ignore: sample hub data
                  script: w("Three to-dos haven't moved. Reviewing the billing proposal has sat for six days; it may need a time on the calendar.", // i18n-ignore: sample hub data
                            "有 3 件待办没动。评审账单方案已经放了 6 天，可能得给它排个时间。")), // i18n-ignore: sample hub data
            .init(kind: .effort, title: w("Where the work went", "精力花在哪"), // i18n-ignore: sample hub data
                  lead: w("example-app took the most: 45% of the to-dos worked on.", "example-app 占得最多：经手的待办里占 45%。"), // i18n-ignore: sample hub data
                  measures: [m("example-app", 9, .todos), m("example-billing", 5, .todos), m("example-site", 3, .todos),
                             m(w("No project", "不属于任何项目"), 3, .todos)]), // i18n-ignore: sample hub data
            .init(kind: .rhythm, title: w("When you were active", "你什么时候在忙"), // i18n-ignore: sample hub data
                  lead: w("64 messages to Persona, most between 09:00 and 12:00.", "给 Persona 发了 64 条消息，多在 09:00 到 12:00 之间。"), // i18n-ignore: sample hub data
                  days: zip(dates, [1, 0, 3, 4, 3, 2, 2]).map { .init(date: $0, hours: hours($1)) }),
            .init(kind: .next, title: w("First up next week", "下周先做"), // i18n-ignore: sample hub data
                  items: [.init(text: w("Send the billing proposal", "把账单方案发出去"), detail: w("Due next week", "下周截止")), // i18n-ignore: sample hub data
                          .init(text: w("Confirm the icons with the designer", "和设计师确认图标"))]), // i18n-ignore: sample hub data
            .init(kind: .sources, title: w("What this review read", "这份回顾读了什么"), // i18n-ignore: sample hub data
                  items: [.init(text: w("To-dos", "待办"), detail: w("42 to-dos", "42 件待办")), // i18n-ignore: sample hub data
                          .init(text: w("When you wrote to Persona", "你给 Persona 发消息的时间"), detail: w("Times only, no text", "只看时间，不读内容")), // i18n-ignore: sample hub data
                          .init(text: w("What you wrote to Persona", "你对 Persona 说的话"), detail: w("64 messages", "64 条消息")), // i18n-ignore: sample hub data
                          .init(text: w("What the Agents concluded", "Agent 的结论"), detail: w("31 turns", "31 轮")), // i18n-ignore: sample hub data
                          .init(text: w("Chats and mail", "聊天和邮件"), detail: w("12 chats, counted per day", "12 个聊天（按天计）")), // i18n-ignore: sample hub data
                          .init(text: w("Projects and meetings", "项目和会议"), detail: w("Project updates: 9 · Meetings: 2", "项目动态 9 条 · 会议 2 场"))]), // i18n-ignore: sample hub data
        ]
        // `-weeklyReviewMeeting booked`: the meeting as booked; offered otherwise. `-weeklyReviewMeetingCall missed`: what
        // came of the booked time's call (#19127).
        let slots = ["2026-12-05T10:00:00+08:00", "2026-12-06T10:00:00+08:00", "2026-12-07T14:00:00+08:00"]
        let call = UserDefaults.standard.string(forKey: "weeklyReviewMeetingCall").map(WeeklyReviewMeetingCall.init(rawValue:))
        let meeting = UserDefaults.standard.string(forKey: "weeklyReviewMeeting") == "booked"
            ? WeeklyReviewMeeting(state: .booked, slots: [slots[0], slots[2]], at: slots[1], todoId: TodoID("todo_sample"), minutes: 30, call: call)
            : WeeklyReviewMeeting(state: .offered, slots: slots, minutes: 30)
        var review = WeeklyReview(id: id, state: .ready, from: from, to: to, version: 1, title: title, updatedAt: to, pages: pages)
        review.meeting = meeting
        let summary = WeeklyReviewSummary(id: id, state: .ready, from: from, to: to, version: 1, title: title, updatedAt: to)
        return Sample(settings: .init(enabled: true, weekday: 5, time: "17:00", sources: .init(todos: true, assistant: true, conversations: true, agents: true, chats: true, knowledge: true),
                                      call: .ring),
                      list: [summary], review: review)
    }

    /// The sample's answer to a meeting pick, as the hub would give it.
    static func picked(_ review: WeeklyReview?, _ pick: WeeklyReviewMeetingPick) -> WeeklyReview? {
        guard var review, var m = review.meeting else { return review }
        let all = (m.slots ?? []) + [m.at].compactMap { $0 }
        switch pick.choice {
        case .slot:
            (m.state, m.at, m.todoId) = (.booked, pick.at, TodoID("todo_sample"))
            m.slots = all.filter { $0 != pick.at }.sorted()
        case .document: (m.state, m.at, m.todoId, m.slots) = (.document, nil, nil, all.sorted())
        case .skip: (m.state, m.at, m.todoId, m.slots) = (.skipped, nil, nil, all.sorted())
        case .call: m.call = .ringing
        case .unknown: return review
        }
        review.meeting = m
        return review
    }
    #endif
}
