nonisolated enum WorkspaceTreeBuilder {
    struct Row: Identifiable, Sendable, Equatable {
        let node: DisclosureNode
        let depth: Int
        let hasChildren: Bool
        let expanded: Bool
        var id: String { node.key }
    }

    struct Tree: Sendable {
        private let roots: [DisclosureNode]
        private let children: [String: [DisclosureNode]]

        init(_ nodes: [DisclosureNode]) {
            var keys: Set<String> = []
            let unique = nodes.filter { !$0.key.isEmpty && keys.insert($0.key).inserted }
            var parents: [String: String] = [:]
            for node in unique {
                if let parent = node.parentID, keys.contains(parent), parent != node.key {
                    parents[node.key] = parent
                }
            }

            // Break each cycle once, at the first repeated node. Each parent chain is walked at most once.
            var checked: Set<String> = []
            for node in unique where !checked.contains(node.key) {
                var chain: Set<String> = []
                var next: String? = node.key
                while let key = next, !checked.contains(key) {
                    guard chain.insert(key).inserted else {
                        parents[key] = nil
                        break
                    }
                    next = parents[key]
                }
                checked.formUnion(chain)
            }

            roots = unique.filter { parents[$0.key] == nil }
            var children: [String: [DisclosureNode]] = [:]
            for node in unique {
                if let parent = parents[node.key] { children[parent, default: []].append(node) }
            }
            self.children = children
        }

        func rows(expansion: [String: Bool] = [:]) -> [Row] {
            var stack = roots.reversed().map { ($0, 0) }
            var rows: [Row] = []
            while let (node, depth) = stack.popLast() {
                let descendants = children[node.key] ?? []
                let expanded = !descendants.isEmpty && (expansion[node.key] ?? node.defaultExpanded ?? true)
                rows.append(Row(node: node, depth: depth, hasChildren: !descendants.isEmpty, expanded: expanded))
                if expanded {
                    stack.append(contentsOf: descendants.reversed().map { ($0, depth + 1) })
                }
            }
            return rows
        }
    }
}
