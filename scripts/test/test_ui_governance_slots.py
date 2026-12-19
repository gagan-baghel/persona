"""Registered hosts must survive the proposed merge, including in sparse checkouts."""
import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ci"))
from test_changed_ratchets import CommandCase, HEADER, HEADER_PATH, ROOT, WEB, WEB_TS, placement
from ui_governance import discovery, registry, slots


class CatalogTests(unittest.TestCase):
    def test_all_declared_sources_are_included(self):
        catalog = slots.local()
        paths = {part for entry in catalog.entries for part in entry if discovery.production(part)}
        self.assertEqual(catalog.source_paths, paths)

    def test_catalog_without_web_includes_placement_bindings(self):
        path = "apple/Placement.swift"
        row = dict(client="apple", surface="header", adapter="swift",
                   binding={path: {"bindings": ["headerPlacements"]}})
        self.assertEqual(slots.Catalog(json.dumps({"slots": [row]})).source_paths, {path})


class SlotSourceTests(CommandCase):
    def ui(self):
        return self.run_main("--head", "change", "--ui-only")

    def register(self, *paths):
        data = json.loads((self.repo / slots.PATH).read_bytes())
        data["slots"].append(dict(client="web", surface="toolbar", adapter="react",
                                  binding={path: {"containers": ["Demo"]} for path in paths}))
        self.write(slots.PATH, json.dumps(data))

    def test_rejects_noncanonical_and_test_paths_before_lookup(self):
        fixture = "web/src/__tests__/Demo.tsx"
        self.write(fixture, "export function Demo() { return null }")
        paths = ("", "  ", fixture, "web/src/ /Demo.tsx", "web/src/views/../views/Demo.tsx", "web/src//views/Demo.tsx",
                 "web/src/./views/Demo.tsx", "web/src/views\\Demo.tsx", "docs/Demo.tsx")
        self.register(*paths)
        self.commit("Register invalid host paths")
        code, _, error = self.ui()
        self.assertEqual(code, 1, error)
        for path in paths:
            with self.subTest(path=path):
                self.assertIn(f"invalid slot source path {path!r}", error)

    def test_missing_host_fails_on_registration(self):
        absent = "web/src/views/Absent.tsx"
        self.register(absent)
        self.commit("Register a missing source without editing any client")
        code, _, error = self.ui()
        self.assertEqual(code, 1, error)
        self.assertIn(f"{absent}: missing or empty slot source", error)

    def test_missing_web_header_child_fails_on_registration(self):
        child = "web/src/views/chat/MissingChild.tsx"
        data = json.loads((self.repo / slots.PATH).read_bytes())
        header = next(row["binding"] for row in data["slots"] if "container" in row["binding"])
        header["bindings"]["children"].append(child)
        self.write(slots.PATH, json.dumps(data))
        self.commit("Register a missing child in the Web header graph")
        code, _, error = self.ui()
        self.assertEqual(code, 1, error)
        self.assertIn(f"{child}: missing or empty slot source", error)

    def test_registration_checks_the_merge_when_main_removed_the_host(self):
        self.register(WEB)
        self.commit("Register an existing host")
        self.assertEqual(self.ui()[0], 0)
        self.on_main(lambda: (self.repo / WEB).unlink())
        self.assertIn(f"{WEB}: missing or empty slot source", self.ui()[2])

    def test_copy_and_style_edits_pass_but_empty_or_deleted_hosts_fail(self):
        path = "apple/PersonaWatch/WatchMeetingViews.swift"
        self.on_main(lambda: self.write(path, 'struct WatchMinutesList { var body: some View { Text("One") } }'))
        self.git("merge", "-q", "main")
        self.write(path, 'struct WatchMinutesList { var body: some View { Text("Two").padding() } }')
        self.commit("Change copy and spacing")
        self.assertEqual(self.ui()[0], 0)
        for content in ("", "  \n", None):
            with self.subTest(content=content):
                if content is None:
                    (self.repo / path).unlink()
                else:
                    self.write(path, content)
                self.commit("Remove host content without editing the catalog")
                code, _, error = self.ui()
                self.assertEqual(code, 1, error)
                self.assertIn(f"{path}: missing or empty slot source", error)

    def test_new_host_registered_in_same_change_survives_sparse_checkout(self):
        path = "apple/PersonaWatch/Status.swift"
        data = json.loads((self.repo / slots.PATH).read_bytes())
        data["slots"].append(dict(client="watchos", surface="status", adapter="swift",
                                  binding={path: {"containers": ["Status"]}}))
        self.write(slots.PATH, json.dumps(data))
        self.write(path, 'struct Status: View { var body: some View { Text("Ready") } }')
        self.commit("Register a new host with its source")
        self.git("sparse-checkout", "set", "--no-cone", "/scripts/ci/")
        self.assertFalse((self.repo / path).exists())
        code, _, error = self.ui()
        self.assertEqual(code, 0, error)


OLD = "apple/PersonaWatch/Actions.swift"
NEW = "apple/PersonaWatch/Shell/Actions.swift"
SOURCE = 'struct Actions { func menu() { Button(action: share) { Text("Share") } } }'
MOVE = {"from": OLD, "to": NEW}


def catalog(path, moves=None, **changes):
    row = dict(client="watchos", surface="toolbar", adapter="swiftui",
               binding={path: {"containers": ["Actions"], "builders": ["menu"]}})
    data = {"slots": [{**row, **changes}]}
    if moves is not None:
        data["migrations"] = moves
    return json.dumps(data)


class MigrationContractTests(unittest.TestCase):
    def test_old_catalog_needs_no_migrations_and_a_declaration_alone_grants_nothing(self):
        rows = json.loads((ROOT / slots.PATH).read_bytes())["slots"]
        legacy = slots.Catalog(json.dumps({"slots": rows}))
        self.assertEqual(legacy.migrations, {})
        self.assertEqual(legacy.source_paths, slots.local().source_paths)
        self.assertEqual(legacy.losses(legacy), [])
        original = slots.Catalog(catalog(OLD))
        candidate = slots.Catalog(catalog(NEW, [MOVE]))
        self.assertIn("removed managed slot", str(original.losses(candidate)))
        self.assertEqual(candidate.losses(candidate), [])
        reused = slots.Catalog(catalog(NEW, [MOVE], binding={NEW: {"containers": ["Actions"]}}))
        self.assertIn("builders / menu", str(candidate.losses(reused)))
        self.assertEqual(candidate.losses(slots.Catalog(catalog(NEW))), [])

    def test_malformed_overlapping_or_unregistered_endpoints(self):
        for moves in ({}, [None], [{"from": OLD}], [{**MOVE, "reason": "skip"}],
                      [{**MOVE, "from": NEW}], [MOVE, MOVE],
                      [MOVE, {"from": OLD, "to": "apple/Other.swift"}],
                      [MOVE, {"from": "apple/Other.swift", "to": NEW}],
                      [MOVE, {"from": NEW, "to": OLD}], [{**MOVE, "to": "apple/Absent.swift"}]):
            with self.subTest(moves=moves), self.assertRaisesRegex(ValueError, "migration"):
                slots.Catalog(catalog(NEW, moves))

    def test_must_preserve_every_role_and_its_scope(self):
        original = slots.Catalog(catalog(OLD))
        for changes in ({"client": "ios"}, {"surface": "menu"}, {"adapter": "appkit"},
                        {"binding": {NEW: {"containers": ["Actions"]}}},
                        {"binding": {NEW: {"builders": ["Actions"], "containers": ["menu"]}}},
                        {"binding": {NEW: {"containers": ["Actions"], "builders": ["menu", "other"]}}}):
            with self.subTest(changes=changes):
                candidate = slots.Catalog(catalog(NEW, [MOVE], **changes))
                errors = original.losses(candidate, before={OLD: SOURCE.encode()}, after={NEW: SOURCE.encode()})
                self.assertIn("changes managed roles or bindings", str(errors))
                self.assertIn("removed managed slot", str(errors))

    def test_native_placement_and_web_graph_deletions_are_still_losses(self):
        text = (ROOT / slots.PATH).read_text(encoding="utf-8")
        original = slots.Catalog(text)
        for name in ("headerPlacements", "ChatHeaderActionItem", "offeredHeaderActions"):
            with self.subTest(name=name):
                changed = slots.Catalog(text.replace(name, "unrelated"))
                self.assertIn(name, str(original.losses(changed)))

    def test_a_valid_pair_cannot_pay_for_an_unrelated_deletion(self):
        other = "apple/PersonaWatch/Other.swift"
        original = slots.Catalog(catalog(OLD, binding={
            OLD: {"containers": ["Actions"], "builders": ["menu"]}, other: {"bindings": ["Row"]}}))
        candidate = slots.Catalog(catalog(NEW, [MOVE]))
        error, = original.losses(candidate, before={OLD: SOURCE.encode()}, after={NEW: SOURCE.encode()})
        self.assertIn(other, error)

    def test_unknown_source_and_already_registered_destination(self):
        original = slots.Catalog(catalog(OLD, binding={
            OLD: {"containers": ["Actions"], "builders": ["menu"]},
            NEW: {"containers": ["Actions"], "builders": ["menu"]}}))
        for move in (MOVE, {**MOVE, "from": "apple/Missing.swift"}):
            with self.subTest(move=move):
                candidate = slots.Catalog(catalog(NEW, [move]))
                errors = original.losses(candidate, before={OLD: SOURCE.encode()}, after={NEW: SOURCE.encode()})
                self.assertIn("registered source and a fresh destination", str(errors))
                self.assertIn(OLD, str(errors))


# A ChatView move carries the page and active conversation bindings along with the header, and every other name the
# registry binds on ChatView (the composer's since #33911), so these tests stay about the header.
CHAT_HOST = HEADER + " function ActiveChatView() { const page = <Header />; return page; }" + "".join(
    f" {name};" for name in sorted({name for group in slots.local().roles.get(HEADER_PATH, {}).values() for name in group}))


class MigrationTests(CommandCase):
    def seed(self, path=OLD, source=SOURCE, data=None):
        def install():
            if data:
                self.write(slots.PATH, data)
            self.write(path, source)
        self.on_main(install)
        self.git("merge", "-q", "main")
        (self.repo / path).unlink()

    def ui(self):
        return self.run_main("--head", "change", "--ui-only")

    def move_host(self, old, new, source):
        text = (self.repo / slots.PATH).read_text(encoding="utf-8")
        data = json.loads(text.replace(json.dumps(old), json.dumps(new)))
        data["migrations"] = [{"from": old, "to": new}]
        self.write(slots.PATH, json.dumps(data))
        self.write(new, source)
        self.commit("Move the registered host and its bindings")
        code, _, error = self.ui()
        self.assertEqual(code, 0, error)

    def test_html_roles_are_element_ids_only(self):
        old, new = "browser-extension/popup.html", "browser-extension/shell/popup.html"
        source = (ROOT / old).read_text(encoding="utf-8")
        self.seed(old, source)
        self.move_host(old, new, source.replace('id="pick-element-btn"', "id='pick-element-btn'"))
        for attr in ('id="pick-element-btn-extra"', 'class="pick-element-btn"'):
            self.write(new, source.replace('id="pick-element-btn"', attr) + '<!-- <button id="pick-element-btn"> -->')
            self.commit("Remove a required popup id")
            self.assertIn("missing source bindings ['pick-element-btn']", self.ui()[2])

    @unittest.skipUnless(WEB_TS.is_file(), "requires the trusted Web TypeScript install")
    def test_shell_header_and_caller_move_once_and_keep_distinct_surfaces(self):
        old, new = "web/src/views/shell/overlays/PersonaAssistant.tsx", "web/src/views/AssistantShell.tsx"
        old_source = '''import {ChatView} from "../../chat/ChatView";
            function Starter() { return <header><ShellHeaderSlots end={<button onClick={share} />} /></header> }
            function Pane() { return <ChatView headerActions={<button onClick={publish} />} /> }'''
        # The move returns the host to views/, so its ChatView import loses two directory levels.
        new_source = old_source.replace("../../chat/ChatView", "./chat/ChatView")
        self.on_main(lambda: self.write(HEADER_PATH, HEADER))
        self.seed(old, old_source)
        self.move_host(old, new, new_source)
        for action in ("share", "publish"):
            self.write(new, new_source.replace(action, "other"))
            self.commit("Change a supplied action during the move")
            self.assertIn("migration loses", self.ui()[2])

    @unittest.skipUnless(WEB_TS.is_file(), "requires the trusted Web TypeScript install")
    def test_cross_directory_move_resolves_the_same_child_and_checks_its_actions(self):
        child = "web/src/views/chat/Tools.tsx"
        tools = "export default function Tools() { return <button onClick={share} /> }"
        # ChatView now lives under views/shell/chat, so the same child in views/chat is two levels up.
        source = ('import Tools from "../../chat/Tools";'
                  + CHAT_HOST.replace("</header>", "<Tools /></header>"))
        new = "web/src/views/chat/shell/ChatView.tsx"
        moved = source.replace("../../chat/Tools", "../Tools")
        self.on_main(lambda: self.write(child, tools))
        self.seed(HEADER_PATH, source)
        self.move_host(HEADER_PATH, new, moved)
        extra = "<><button onClick={share} /><button onClick={publish} /></>"
        for button, message in (("null", "migration loses"), (extra, "publish")):
            self.write(child, tools.replace("<button onClick={share} />", button))
            self.commit("Change a nested control while moving its parent")
            self.assertIn(message, self.ui()[2])

    @unittest.skipUnless(WEB_TS.is_file(), "requires the trusted Web TypeScript install")
    def test_renamed_host_preserves_supplied_actions_and_checks_later_callers(self):
        caller = "web/src/views/tasks/TaskSessionPane.tsx"
        # ChatView now lives under views/shell/chat; the rename destination stays in views/chat.
        old_spec = "../shell/chat/ChatView"
        new_spec = "../chat/AssistantShell"
        source = ('import Panel, {Header as Bar} from "' + old_spec + '";'
                  'function TaskPane() { return <><Bar actions={<button onClick={share} />} />'
                  '<Panel headerActions={<button onClick={save} />} /></> }')
        new = "web/src/views/chat/AssistantShell.tsx"
        updated = source.replace(old_spec, new_spec)
        self.on_main(lambda: self.write(caller, source))
        self.seed(HEADER_PATH, CHAT_HOST)
        self.write(caller, updated)
        self.move_host(HEADER_PATH, new, CHAT_HOST)
        renamed = self.git("rev-parse", "HEAD")
        for action in ("share", "save"):
            self.write(caller, updated.replace("<button onClick={" + action + "} />", "null"))
            self.commit("Drop a supplied action during the rename")
            self.assertIn("migration loses", self.ui()[2])

        # A later edit outside the registered callers still reaches the renamed host.
        self.git("branch", "-f", "main", renamed)
        self.write(caller, updated)
        self.write("web/src/views/Another.tsx", updated.replace("../chat", "./chat"))
        self.commit("Expose the existing action on a new caller")
        self.assertIn("toolbar from web/src/views/Another.tsx", self.ui()[2])

    @unittest.skipUnless(WEB_TS.is_file(), "requires the trusted Web TypeScript install")
    def test_callers_follow_a_moved_header_only_through_the_new_import(self):
        caller = "web/src/views/tasks/TaskSessionPane.tsx"
        old_spec = "../shell/chat/ChatView"
        new_spec = "../chat/shell/ChatView"
        source = ('import {Header} from "' + old_spec + '";'
                  'function TaskPane() { return <Header actions={<button onClick={share} />} /> }')
        header = CHAT_HOST.replace("</header>", "<button onClick={publish} /></header>")
        self.on_main(lambda: self.write(caller, source))
        self.seed(HEADER_PATH, header)
        self.write(caller, source.replace(old_spec, new_spec))
        self.move_host(HEADER_PATH, "web/src/views/chat/shell/ChatView.tsx", header)
        self.write(caller, source)
        self.commit("Leave a caller pointing to the retired path")
        self.assertIn("migration loses", self.ui()[2])

    def test_move_a_real_action_in_a_sparse_merge_then_drop_the_record(self):
        self.seed(data=catalog(OLD))
        self.write(slots.PATH, catalog(NEW, [MOVE]))
        self.write(NEW, SOURCE.replace("Share", "Share now"))
        self.commit("Move a watch menu without changing the action")
        self.git("sparse-checkout", "set", "--no-cone", "/scripts/ci/")
        self.assertFalse((self.repo / NEW).exists())
        code, _, error = self.ui()
        self.assertEqual(code, 0, error)
        self.git("sparse-checkout", "disable")
        self.git("branch", "-f", "main", "HEAD")
        self.write(slots.PATH, catalog(NEW))
        self.commit("Remove the consumed migration")
        self.assertEqual(self.ui()[0], 0)
        (self.repo / NEW).unlink()
        self.commit("Remove the new source")
        self.assertIn(f"{NEW}: missing or empty", self.ui()[2])

    def test_undeclared_move_and_missing_roles_or_controls_fail(self):
        self.seed(data=catalog(OLD))
        self.write(NEW, SOURCE)
        self.write(slots.PATH, catalog(NEW))
        self.commit("Omit the move")
        self.assertIn("removed managed slot", self.ui()[2])
        self.write(slots.PATH, catalog(NEW, [MOVE]))
        for source, message in (("// Actions menu\nstruct Other {}", "missing source bindings"),
                                ('let hint = "Actions menu"', "missing source bindings"),
                                ("struct Actions { func menu() {} }", "migration loses"),
                                (SOURCE.replace("share", "publish"), "publish"),
                                (SOURCE + "\nButton(action: publish) {}", "publish")):
            with self.subTest(source=source):
                self.write(NEW, source)
                self.commit("Change a managed binding during a move")
                code, _, error = self.ui()
                self.assertEqual(code, 1, error)
                self.assertIn(message, error)

    def test_nonproduction_missing_and_empty_destinations(self):
        self.seed(data=catalog(OLD))
        for dest, content in (("apple/Tests/Actions.swift", SOURCE), ("apple/../Actions.swift", None),
                              (NEW, None), (NEW, ""), (NEW, "  \n")):
            with self.subTest(dest=dest, content=content):
                self.write(slots.PATH, catalog(dest, [{**MOVE, "to": dest}]))
                if content is not None:
                    self.write(dest, content)
                self.commit("Declare a move without a production host")
                code, _, error = self.ui()
                self.assertEqual(code, 1, error)
                self.assertIn("missing or empty" if dest == NEW else "invalid slot source path", error)
                self.assertIn(dest, error)

    def test_a_copy_or_symlink_does_not_prove_a_move(self):
        self.seed(data=catalog(OLD))
        self.write(OLD, SOURCE)
        self.write(NEW, SOURCE)
        self.write(slots.PATH, catalog(NEW, [MOVE]))
        self.commit("Copy a host without retiring the original")
        self.assertIn("expected a source move", self.ui()[2])
        (self.repo / OLD).unlink()
        (self.repo / NEW).unlink()
        (self.repo / NEW).symlink_to("Actions.menu")
        self.commit("Substitute a symlink for the new host")
        self.assertIn("requires regular files", self.ui()[2])

    def test_hidden_placement_still_needs_the_same_local_and_wire_identity(self):
        def declarations(path, moves=None):
            return catalog(path, moves, client="apple", binding={path: {"bindings": ["headerPlacements"]}})
        source = """enum ConversationHeaderPlacement {
            case share = "core/conversation.share"
            var defaultVisibility: Visibility { switch self { case .share: .hidden } }
        }"""
        self.seed(source=source, data=declarations(OLD))
        self.write(NEW, source)
        self.write(slots.PATH, declarations(NEW, [MOVE]))
        self.commit("Move a hidden header placement")
        code, _, error = self.ui()
        self.assertEqual(code, 0, error)
        for changed in (source.replace("core/conversation.share", "core/conversation.other"),
                        source.replace(".hidden", ".pinned"), source.replace("case share", "case another")):
            self.write(NEW, changed)
            self.commit("Change the binding while moving the declaration")
            self.assertIn("migration changes header placement bindings", self.ui()[2])

    @unittest.skipUnless(WEB_TS.is_file(), "requires the trusted Web TypeScript install")
    def test_web_header_moves_with_its_controls_and_keeps_the_anchor(self):
        new = "web/src/views/chat/Shell/ChatView.tsx"
        source = CHAT_HOST.replace("</header>", '<button onClick={share} /></header>')
        self.seed(HEADER_PATH, source)
        self.move_host(HEADER_PATH, new, source)
        self.write(new, CHAT_HOST)
        self.commit("Drop the button during the move")
        self.assertIn("migration loses", self.ui()[2])
        self.write(new, CHAT_HOST.replace(HEADER, "function Header() { return null }"))
        self.commit("Lose the header slot")
        self.assertIn("header action slot not found", self.ui()[2])

    def test_path_specific_guards_must_survive_removal_of_the_move_record(self):
        old = "apple/Mac/Sources/PersonaMac/StatusMenu.swift"
        new = "apple/Mac/Sources/PersonaMac/Shell/StatusMenu.swift"
        self.seed(old, data=catalog(old, client="macos"))
        self.write(new, SOURCE)
        self.write(slots.PATH, catalog(new, [{"from": old, "to": new}], client="macos"))
        self.commit("Move a host selected by path")
        self.assertIn("path-specific host guard", self.ui()[2])

    def test_migration_keeps_scoped_defaults_even_when_both_registries_agree(self):
        def seed():
            self.write(OLD, SOURCE)
            self.write(slots.PATH, catalog(OLD))
            for path in placement.parity_paths(ROOT) | {registry.PROJECTIONS}:
                self.write(path, (ROOT / path).read_text(encoding="utf-8"))
        self.on_main(seed)
        self.git("merge", "-q", "main")
        (self.repo / OLD).unlink()
        self.write(NEW, SOURCE)
        self.write(slots.PATH, catalog(NEW, [MOVE]))
        for path, old, new in (
                (placement.parity.CATALOG + "recommendation_navigation.go", '"core/navigation.theme", pinned',
                 '"core/navigation.theme", hidden'),
                ("web/src/views/sidebar-placements.ts", '[NAV_THEME]: { defaultVisibility: "pinned"',
                 '[NAV_THEME]: { defaultVisibility: "hidden"'),
                (registry.PROJECTIONS, "core/navigation.theme=pinned", "core/navigation.theme=hidden")):
            text = (ROOT / path).read_text(encoding="utf-8")
            self.assertIn(old, text)
            self.write(path, text.replace(old, new))
        self.commit("Lower the default while moving a host")
        code, _, error = self.ui()
        self.assertEqual(code, 1, error)
        self.assertIn("core/navigation.theme: migration changes placement", error)

        web = placement.parity.WEB
        surface = 'protectedSurface("core/composer.input-and-delivery")'
        text = (ROOT / web).read_text(encoding="utf-8")
        self.assertIn(surface, text)
        self.write(web, text.replace(surface, 'surface("core/composer.input-and-delivery")'))
        self.commit("Drop a host protection during the move")
        self.assertIn("loses a protected entry or its protection", self.ui()[2])


# --- Managed-slot retirement ledger (issue #34278, step 1: mechanism only) ---

RET_PATH = "android/feature/agents/src/main/kotlin/persona/feature/agents/TodoCalendar.kt"
RET_OTHER = "android/feature/agents/src/main/kotlin/persona/feature/agents/TodosScreen.kt"
RET_SOURCE = b"private fun CalendarOptionsButton() { JMenu() }"
RET_SOURCE_TEXT = "private fun CalendarOptionsButton() { JMenu() }\n"


def ret_row(path, roles, client="android", surface="task-toolbar", adapter="compose"):
    return dict(client=client, surface=surface, adapter=adapter, binding={path: roles})


def ret_key(symbol="CalendarOptionsButton", role="bindings", **over):
    key = dict(client="android", surface="task-toolbar", adapter="compose", role=role, symbol=symbol)
    key.update(over)
    return key


def ret_record(path=RET_PATH, slots=None, reason="The unreachable legacy calendar subtree was removed (#34278).",
               issue="#34278"):
    return dict(path=path, slots=[ret_key()] if slots is None else slots, reason=reason, issue=issue)


def ret_catalog(rows, retirements=None):
    data = {"slots": rows}
    if retirements is not None:
        data["retirements"] = retirements
    return json.dumps(data)


class RetirementContractTests(unittest.TestCase):
    def setUp(self):
        self.calendar = ret_row(RET_PATH, {"bindings": ["CalendarOptionsButton"]})
        self.shell = ret_row(RET_OTHER, {"builders": ["TodosScreen"]})
        self.base = slots.Catalog(ret_catalog([self.calendar, self.shell]))
        self.record = ret_record()

    def candidate(self, *, drop_calendar=True, retirements=None, keep_calendar_entry=False):
        rows = [self.shell]
        if not drop_calendar or keep_calendar_entry:
            rows.append(self.calendar)
        if retirements is None:
            retirements = [self.record]
        return slots.Catalog(ret_catalog(rows, retirements))

    def test_the_shipped_catalog_locks_the_deleted_calendar_slot(self):
        ledger = slots.local().retirements
        self.assertIn(RET_PATH, ledger)
        keys, reason, issue = ledger[RET_PATH]
        self.assertEqual(issue, "#34278")
        self.assertTrue(reason.strip())
        self.assertEqual(keys, ((
            "android", "task-toolbar", "compose", RET_PATH, "bindings", "CalendarOptionsButton"),))

    def test_a_verified_deletion_accounts_for_exactly_the_locked_slot(self):
        candidate = self.candidate()
        errors = self.base.losses(
            candidate, before={RET_PATH: RET_SOURCE}, after={RET_PATH: None})
        self.assertEqual(errors, [])

    def test_retirement_requires_the_file_gone_in_the_merge(self):
        candidate = self.candidate()
        live = self.base.losses(candidate, before={RET_PATH: RET_SOURCE}, after={RET_PATH: RET_SOURCE})
        self.assertTrue(any("source still exists in the merge" in e for e in live), live)
        # A missing snapshot must never be read as a deletion.
        for after in (None, {}):
            errors = self.base.losses(candidate, before={RET_PATH: RET_SOURCE}, after=after)
            self.assertTrue(any("requires the merged source snapshot" in e for e in errors), errors)

    def test_retirement_requires_a_nonempty_base_source(self):
        candidate = self.candidate()
        for prior in (None, b"", b"   \n"):
            with self.subTest(prior=prior):
                errors = self.base.losses(candidate, before={} if prior is None else {RET_PATH: prior},
                                          after={RET_PATH: None})
                self.assertTrue(any("non-empty source in the base tree" in e for e in errors), errors)

    def test_a_live_file_cannot_be_ungoverned_by_a_ledger_record(self):
        # The slot declaration is dropped but the source survives: the hard invariant refuses it,
        # and the un-accounted removal is still reported too (fail closed, not double-passed).
        candidate = self.candidate()
        errors = self.base.losses(candidate, before={RET_PATH: RET_SOURCE}, after={RET_PATH: b"still live"})
        self.assertTrue(any("cannot ungovern a live file" in e for e in errors), errors)
        self.assertTrue(any("removed managed slot" in e and "CalendarOptionsButton" in e for e in errors), errors)

    def test_declared_key_must_match_the_base_catalog(self):
        for mutation in (
                dict(symbol="CalendarOptions"), dict(role="builders"), dict(client="ios"),
                dict(surface="menu"), dict(adapter="swiftui")):
            with self.subTest(mutation=mutation):
                bad = ret_record(slots=[ret_key(**mutation)])
                candidate = self.candidate(retirements=[bad])
                errors = self.base.losses(candidate, before={RET_PATH: RET_SOURCE}, after={RET_PATH: None})
                self.assertTrue(any("absent from the base catalog" in e for e in errors), errors)
                # The real removal is still reported, so a wrong key cannot launder the slot.
                self.assertTrue(any("removed managed slot" in e and "CalendarOptionsButton" in e for e in errors), errors)

    def test_an_under_claim_leaves_the_other_slot_as_a_loss(self):
        # The file owns two bindings; the ledger locks only one.
        two = ret_row(RET_PATH, {"bindings": ["CalendarOptionsButton", "CalendarZoomButton"]})
        base = slots.Catalog(ret_catalog([two, self.shell]))
        record = ret_record(slots=[ret_key()])
        candidate = slots.Catalog(ret_catalog([self.shell], [record]))
        errors = base.losses(candidate, before={RET_PATH: RET_SOURCE}, after={RET_PATH: None})
        self.assertTrue(any("CalendarZoomButton" in e and "removed managed slot" in e for e in errors), errors)
        self.assertFalse(any("CalendarOptionsButton" in e and "removed managed slot" in e for e in errors), errors)

    def test_a_key_still_registered_in_the_merge_is_rejected(self):
        candidate = self.candidate(keep_calendar_entry=True)
        errors = self.base.losses(candidate, before={RET_PATH: RET_SOURCE}, after={RET_PATH: None})
        self.assertTrue(any("still registered in the merge" in e for e in errors), errors)

    def test_an_inherited_record_cannot_authorize_a_new_deletion(self):
        base_with_record = slots.Catalog(ret_catalog([self.calendar, self.shell], [self.record]))
        # The same record is carried into the candidate: it is not a new authorization.
        candidate = self.candidate()
        self.assertEqual(candidate.retirements_from(base_with_record), {})
        errors = base_with_record.losses(
            candidate, before={RET_PATH: RET_SOURCE}, after={RET_PATH: None})
        self.assertTrue(any("removed managed slot" in e and "CalendarOptionsButton" in e for e in errors), errors)
        # Editing the prose of a parent record does not make it a new retirement either.
        edited = self.candidate(retirements=[ret_record(reason="A corrected justification.")])
        self.assertEqual(edited.retirements_from(base_with_record), {})

    def test_only_new_records_are_returned_by_retirements_from(self):
        older = ret_record(issue="#1")
        newer = ret_record(path=RET_OTHER, slots=[ret_key(symbol="TodosScreen", role="builders")], issue="#2")
        base = slots.Catalog(ret_catalog([self.calendar, self.shell], [older]))
        candidate = slots.Catalog(ret_catalog([self.shell], [older, newer]))
        self.assertEqual(set(candidate.retirements_from(base)), {RET_OTHER})

    def test_a_record_cannot_pay_for_an_unrelated_deletion(self):
        # The ledger retires TodoCalendar; TodosScreen is removed in the same change without a record.
        third = ret_row("android/feature/agents/src/main/kotlin/persona/feature/agents/AgentsScreen.kt",
                        {"builders": ["AgentsListSettingsMenu"]})
        candidate = slots.Catalog(ret_catalog([third], [self.record]))
        errors = self.base.losses(
            candidate,
            before={RET_PATH: RET_SOURCE, RET_OTHER: b"fun TodosScreen() {}"},
            after={RET_PATH: None, RET_OTHER: None})
        self.assertTrue(any("TodosScreen" in e and "removed managed slot" in e for e in errors), errors)
        self.assertFalse(any("TodoCalendar.kt" in e and "removed managed slot" in e for e in errors), errors)

    def test_malformed_records_are_rejected_at_parse_time(self):
        bad_records = [
            {},
            [None],
            "nope",
            [{**self.record, "issue": "no-tracker"}],
            [{**self.record, "issue": "12345"}],
            [{**self.record, "reason": "   "}],
            [{**self.record, "reason": ""}],
            [{**self.record, "path": ""}],
            [{**self.record, "path": "android/feature/agents/src/test/kotlin/persona/FooTest.kt"}],
            [{**self.record, "path": "android/feature/agents/../TodoCalendar.kt"}],
            [{**self.record, "slots": []}],
            [{**self.record, "slots": "nope"}],
            [{**self.record, "slots": [{"client": "android", "surface": "task-toolbar", "adapter": "compose",
                                        "role": "bindings"}]}],  # missing symbol
            [{**self.record, "slots": [{**ret_key(), "extra": 1}]}],
            [{**self.record, "slots": [{**ret_key(), "role": "nope"}]}],
            [{**self.record, "slots": [ret_key(), ret_key()]}],
            [self.record, self.record],
            [{**self.record, "unexpected": True}],
        ]
        for bad in bad_records:
            with self.subTest(bad=bad), self.assertRaises(ValueError) as ctx:
                slots.Catalog(ret_catalog([self.shell], bad if isinstance(bad, list) else [bad]))
            self.assertIn("retirement", str(ctx.exception))

    def test_valid_issue_forms_are_accepted(self):
        for issue in ("#34278", "nwverse/persona#34278",
                      "https://github.com/nwverse/persona/issues/34278"):
            record = ret_record(issue=issue)
            slots.Catalog(ret_catalog([self.shell], [record]))


class RetirementCommandTests(CommandCase):
    def ui(self):
        return self.run_main("--head", "change", "--ui-only")

    def seed_main(self, catalog_text, *paths):
        def install():
            self.write(slots.PATH, catalog_text)
            for path in paths:
                self.write(path, RET_SOURCE_TEXT)
        self.on_main(install)
        self.git("merge", "-q", "main")

    def test_cli_accepts_a_verified_deletion_with_the_ledger(self):
        base = ret_catalog([ret_row(RET_PATH, {"bindings": ["CalendarOptionsButton"]}),
                            ret_row(RET_OTHER, {"builders": ["TodosScreen"]})])
        self.seed_main(base, RET_PATH, RET_OTHER)
        candidate = ret_catalog([ret_row(RET_OTHER, {"builders": ["TodosScreen"]})], [ret_record()])
        self.write(slots.PATH, candidate)
        (self.repo / RET_PATH).unlink()
        self.commit("Delete the dead calendar host and record its slot retirement")
        code, _, error = self.ui()
        self.assertEqual(code, 0, error)

    def test_cli_rejects_a_ledger_entry_for_a_still_live_file(self):
        base = ret_catalog([ret_row(RET_PATH, {"bindings": ["CalendarOptionsButton"]}),
                           ret_row(RET_OTHER, {"builders": ["TodosScreen"]})])
        self.seed_main(base, RET_PATH, RET_OTHER)
        candidate = ret_catalog([ret_row(RET_OTHER, {"builders": ["TodosScreen"]})], [ret_record()])
        self.write(slots.PATH, candidate)
        # Intentionally keep RET_PATH alive: the ledger must not ungovern it.
        self.commit("Try to retire a live calendar host")
        code, _, error = self.ui()
        self.assertEqual(code, 1, error)
        self.assertIn("source still exists in the merge", error)

    def test_cli_rejects_reusing_an_inherited_ledger_record(self):
        base = ret_catalog(
            [ret_row(RET_PATH, {"bindings": ["CalendarOptionsButton"]}),
             ret_row(RET_OTHER, {"builders": ["TodosScreen"]})], [ret_record()])
        self.seed_main(base, RET_PATH, RET_OTHER)
        candidate = ret_catalog([ret_row(RET_OTHER, {"builders": ["TodosScreen"]})], [ret_record()])
        self.write(slots.PATH, candidate)
        (self.repo / RET_PATH).unlink()
        self.commit("Delete the host while carrying the parent's retirement record")
        code, _, error = self.ui()
        self.assertEqual(code, 1, error)
        self.assertIn("removed managed slot", error)
        self.assertIn("CalendarOptionsButton", error)

    def test_cli_rejects_a_malformed_ledger_record(self):
        base = ret_catalog([ret_row(RET_PATH, {"bindings": ["CalendarOptionsButton"]})])
        self.seed_main(base, RET_PATH)
        bad = ret_record(reason="")
        self.write(slots.PATH, ret_catalog(
            [ret_row(RET_OTHER, {"builders": ["TodosScreen"]})], [bad]))
        self.commit("Add a retirement without a reason")
        code, _, error = self.ui()
        self.assertNotEqual(code, 0)
        self.assertIn("retirement", error)
