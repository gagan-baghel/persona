import PersonaModuleAPI

extension ChatLines {
    /// Places only the process blocks of this exchange. Other transcript rows keep their slots.
    func processRows(_ lines: ArraySlice<ChatLine>, layout: MessageProcessLayout, streaming: Bool) -> [ChatLine] {
        enum Slot {
            case process(MessageProcessBlock)
            case other(ChatLine)
        }
        let reordered = layout.order != MessageProcessBlock.allCases
        var slots: [Slot] = []
        var blocks: [MessageProcessBlock: [ChatLine]] = [:]
        var liveReply = false

        func add(_ block: MessageProcessBlock, _ rows: [ChatLine]) {
            slots.append(.process(block))
            blocks[block] = rows
        }

        for line in lines {
            switch line.content {
            case .work(let id, let items, let live, let start, let end):
                liveReply = live && streaming
                let showsWork = layout.shows(.workSteps)
                let showsThinking = layout.shows(.thinking)
                // The work disclosure still controls which steps are open. With work hidden, the thought rows
                // keep their own disclosure so the user can still inspect them.
                let separateThinking = reordered || !showsWork
                if showsThinking, separateThinking, !showsWork || isOpen(id, live: live) {
                    // If work is hidden, this is also where a saved fold loads its thoughts.
                    let thoughts = items.enumerated().filter {
                        $0.element.isThinking || (!showsWork && $0.element.hasFoldedThinking)
                    }
                    if !thoughts.isEmpty {
                        add(.thinking, thoughts.map {
                            .workStep(group: id, item: $0.element, first: $0.offset == 0)
                        })
                    }
                }
                if showsWork {
                    var work: [ChatLine] = []
                    if showsThinking {
                        appendUnfolded(line, to: &work)
                    } else {
                        // A live summary can quote the latest thought, so it also uses the visibility choice.
                        let steps = items.filter { !$0.isThinking }
                        if live || !steps.isEmpty {
                            appendUnfolded(.work(id: id, items: steps, live: live, start: start, end: end), to: &work)
                        }
                    }
                    if separateThinking { work.removeAll(where: \.isThinkingStep) }
                    if !work.isEmpty { add(.workSteps, work) }
                }
            case .row(.assistant):
                add(.answer, [line])
            case .turnChanges:
                add(.turnChanges, [line])
            default:
                slots.append(.other(line))
            }
        }
        // The live text is still its existing lazy row. An empty answer slot supplies its place in this exchange.
        if liveReply, reordered, blocks[.answer] == nil { add(.answer, []) }

        var ordered = layout.order.filter { blocks[$0] != nil }.makeIterator()
        var out: [ChatLine] = []
        var liveIndex: Int?
        for slot in slots {
            switch slot {
            case .other(let line): out.append(line)
            case .process(let original):
                let block = reordered ? ordered.next() ?? original : original
                let rows = blocks[block] ?? []
                if rows.isEmpty { liveIndex = out.count }
                out += rows
            }
        }
        if let liveIndex, out.indices.contains(liveIndex) { out[liveIndex].liveReplyBefore = true }
        if lines.first?.startsExchange == true, !out.isEmpty {
            if let previous = out.firstIndex(where: \.startsExchange) { out[previous].startsExchange = false }
            out[0].startsExchange = true
        }
        return out
    }
}

private extension ChatLine {
    var isThinkingStep: Bool {
        if case .workStep(_, let item, _) = content { return item.isThinking }
        return false
    }
}

private extension WorkItem {
    var isThinking: Bool {
        if case .step(.thought(let item)) = self { return item.kind == .thinking }
        return false
    }

    var hasFoldedThinking: Bool {
        if case .step(.folded(let item)) = self { return (item.fold?.thoughts ?? 0) > 0 }
        return false
    }
}
