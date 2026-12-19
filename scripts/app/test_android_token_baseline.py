import tempfile
import unittest
from pathlib import Path

from android_token_baseline import CATEGORIES, RULE_HINTS, baseline_of, count, lowerable, regressions, scan, wildcard_material3


class TokenBaselineTest(unittest.TestCase):
    def test_ignores_comments_strings_and_resolves_aliases(self):
        counts = count('''
            import persona.core.designsystem.Tokens.Space as Spacing
            import androidx.compose.ui.graphics.Color as Tint
            // Color.White 19.sp 99.dp
            /* 88.dp /* Color.Red */ 55.sp */
            val text = "Color.Black 12.sp 21.dp"
            val raw = """99.dp 22.sp"""
            val a = Tint(0xFF123456)
            val b = 14.sp
            val c = 8.dp
            val d = Spacing.m
            val e = PersonaTypography.body
            val f = MaterialTheme.colorScheme.primary
        ''')
        self.assertEqual({k: {'hardcoded': 1, 'token': 1} for k in ('color', 'font', 'dp')}, {k: counts[k] for k in ('color', 'font', 'dp')})

    def test_expands_aliased_dp_sp_extensions_and_handles_trailing_quotes_in_raw_strings(self):
        aliased = '''
            import androidx.compose.ui.unit.dp as myDp
            import androidx.compose.ui.unit.sp as mySp
            val pad = 16.myDp
            val size = 14.5f.mySp
            val spaced = 8 . myDp
            val myDp = 1
        '''
        counts = count(aliased)
        self.assertEqual(2, counts['dp']['hardcoded'])
        self.assertEqual(1, counts['font']['hardcoded'])

        raw_with_trailing_quote = '''
            val quoted = """say "hi""""
            val pad = 16.dp
            val c = Color(0xFF112233)
        '''
        raw_counts = count(raw_with_trailing_quote)
        self.assertEqual(1, raw_counts['dp']['hardcoded'])
        self.assertEqual(1, raw_counts['color']['hardcoded'])

    def test_only_canonical_persona_names_count_as_design_tokens(self):
        canonical = '''
            import persona.core.designsystem.PersonaTheme as Theme
            import persona.core.designsystem.Tokens.Space as Spacing
            val color = Theme.palette.ink
            val font = PersonaTypography.body
            val reading = Tokens.TypeGlass.Body.size
            val size = PersonaTheme.shapes.card
            val gap = Spacing.m
        '''
        counts = count(canonical)
        self.assertEqual(1, counts['color']['token'])
        self.assertEqual(2, counts['font']['token'])
        self.assertEqual(2, counts['dp']['token'])
        former = ('jar' + 'vis').capitalize()
        retired_symbols = f'{former}Theme.palette.ink {former}Typography.body {former}Theme.shapes.card'
        self.assertEqual({key: {'hardcoded': 0, 'token': 0} for key in CATEGORIES}, count(retired_symbols))

    def test_new_file_or_category_cannot_spend_another_files_reduction(self):
        baseline = baseline_of({'version': 2, 'files': {'a.kt': count('1.dp 2.dp'), 'b.kt': count('Text("ok")')}})
        self.assertEqual({'version': 2, 'files': {'a.kt': {'dp': 2}}}, baseline)  # zero counts and files are left out
        current = {'files': {'a.kt': count('1.dp'), 'b.kt': count('2.dp')}}
        self.assertEqual(1, len(regressions(current, baseline)))
        current = {'files': {'a.kt': count('Color.Red')}}
        self.assertEqual(1, len(regressions(current, baseline)))
        self.assertEqual([], regressions({'files': {'a.kt': count('Tokens.Space.m')}}, baseline))

    def test_a_count_under_the_baseline_passes_and_is_listed_for_lowering(self):
        baseline = baseline_of({'version': 2, 'files': {'a.kt': count('1.dp 2.dp'), 'gone.kt': count('3.dp')}})
        current = {'files': {'a.kt': count('1.dp')}}
        self.assertEqual([], regressions(current, baseline))
        self.assertEqual(['a.kt: 1 hard-coded dp, baseline 2', 'gone.kt: 0 hard-coded dp, baseline 1'],
                         lowerable(current, baseline))
        self.assertEqual([], lowerable({'files': {'a.kt': count('1.dp 2.dp'), 'gone.kt': count('3.dp')}}, baseline))

    def test_material3_components_count_in_pages_only(self):
        page = '''
            import androidx.compose.material3.Text
            import androidx.compose.material3.DropdownMenu
            import androidx.compose.material3.Checkbox as Box3
            // Card(  Button {
            val note = "AlertDialog("
            fun page() {
                Text("ok")
                DropdownMenu(expanded = true, onDismissRequest = {}) {}
                Box3(checked = true, onCheckedChange = null)
                androidx.compose.material3.Card { }
                JCard { }
                Checkbox(checked = true)
            }
        '''
        self.assertEqual(3, count(page)['material3']['hardcoded'])  # DropdownMenu, Box3 and the full name; Checkbox isn't imported
        self.assertEqual(0, count(page, pages=False)['material3']['hardcoded'])
        wildcard = '''
            import androidx.compose.material3.*
            fun page() { Scaffold { } ; TextButton(onClick = {}) { } ; Text("ok") ; val s = SnackbarHostState() }
        '''
        self.assertEqual(2, count(wildcard)['material3']['hardcoded'])
        self.assertEqual(1, wildcard_material3(wildcard))
        self.assertEqual(1, wildcard_material3('import androidx.compose.material3.adaptive.layout.*'))
        self.assertEqual(0, wildcard_material3('import androidx.compose.material3.Text\n// import androidx.compose.material3.*'))

    def test_icons_by_glyph_count_in_pages_and_by_meaning_as_tokens(self):
        page = '''
            import persona.core.designsystem.icons.PhIcons
            // PhIcons.Trash in a comment
            val a = PhIcons.Copy
            val b = persona.core.designsystem.icons.PhIcons.Sparkle.regular
            val c = PersonaIcons.copy
        '''
        self.assertEqual({'hardcoded': 2, 'token': 1}, count(page)['icon'])
        self.assertEqual({'hardcoded': 0, 'token': 1}, count(page, pages=False)['icon'])  # the design system draws glyphs

    def test_design_system_bypasses_count_in_pages(self):
        page = '''
            import androidx.compose.ui.window.Dialog
            import androidx.compose.ui.window.DialogProperties
            import androidx.compose.foundation.isSystemInDarkTheme
            // Modifier.alpha(0.5f) if (PersonaTheme.style == AppStyle.Glass) Dialog(onDismissRequest = {}) {}
            val note = "Modifier.alpha(0.5f) isSystemInDarkTheme()"
            fun page(dim: Boolean) {
                Box(Modifier.alpha(if (dim) 0.4f else 1f))
                Box(Modifier
                    .padding(4.dp)
                    .alpha(0.5f))
                Box(Modifier.stableAlpha(0.5f))
                val tint = palette.ink.copy(alpha = 0.5f)
                if (PersonaTheme.style == AppStyle.Glass) Spacer()
                val brief = AppStyle.Brief != PersonaTheme.style
                when (PersonaTheme.style) { AppStyle.Board -> Unit else -> Unit }
                val label = PersonaTheme.style.label
                remember(PersonaTheme.style) { 1 }
                Dialog(onDismissRequest = {}, properties = DialogProperties()) { }
                androidx.compose.ui.window.Dialog(onDismissRequest = {}) { }
                JDialog(onDismiss = {}) { }
                val dark = isSystemInDarkTheme()
                val app = appDarkTheme()
            }
        '''
        counts = count(page)
        self.assertEqual({'alpha': 2, 'style': 3, 'dialog': 2, 'material_icons': 0, 'dark_theme': 1, 'focus_owner': 0},
                         {key: counts[key]['hardcoded'] for key in RULE_HINTS})
        inside = count(page, pages=False)  # the design system wraps these
        self.assertEqual(0, sum(inside[key]['hardcoded'] for key in RULE_HINTS))
        aliased = count('import androidx.compose.ui.window.Dialog as Window\nfun f() { Window(onDismissRequest = {}) {} }')
        self.assertEqual(1, aliased['dialog']['hardcoded'])
        wildcard = count('import androidx.compose.ui.window.*\nfun f() { Dialog(onDismissRequest = {}) {} ; Popup {} }')
        self.assertEqual(1, wildcard['dialog']['hardcoded'])
        self.assertEqual(0, count('fun f() { Dialog(onDismissRequest = {}) {} }')['dialog']['hardcoded'])  # someone else's Dialog

    def test_material_icons_and_focus_owner_count_everywhere(self):
        source = '''
            import androidx.compose.material.icons.Icons
            import androidx.compose.material.icons.filled.Add
            import androidx.compose.ui.focus.FocusOwner
            // androidx.compose.material.icons.Icons in a comment
            val icon = Icons.Filled.Add
            val owner = LocalFocusManager.current as FocusOwner
        '''
        for pages in (True, False):
            counts = count(source, pages)
            self.assertEqual(2, counts['material_icons']['hardcoded'])
            self.assertEqual(2, counts['focus_owner']['hardcoded'])

    def test_a_rule_regression_names_the_fix(self):
        baseline = baseline_of({'version': 2, 'files': {'a.kt': count('val a = Modifier.alpha(0.5f)')}})
        self.assertEqual({'version': 2, 'files': {'a.kt': {'alpha': 1}}}, baseline)
        self.assertEqual([], regressions({'files': {'a.kt': count('Modifier.alpha(1f)')}}, baseline))
        failures = regressions({'files': {'a.kt': count('Modifier.alpha(1f).alpha(0.5f)')}}, baseline)
        self.assertEqual(1, len(failures))
        self.assertIn('stableAlpha', failures[0])

    def test_scan_covers_every_module_but_tests_and_generated_tokens(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            files = {
                'android/app/src/main/java/a/App.kt': 'val a = 1.dp',
                'android/core/designsystem/src/main/kotlin/d/Parts.kt': 'import androidx.compose.material3.*\nval c = Color.Red',
                'android/core/designsystem/src/main/kotlin/persona/core/designsystem/Tokens.kt': 'val c = Color(0xFF000000)',
                'android/core/hub/src/main/kotlin/h/Hub.kt': 'import androidx.compose.material3.*\nval s = 2.sp',
                'android/feature/inbox/src/main/kotlin/i/Inbox.kt': 'val b = 3.dp',
                'android/feature/inbox/src/test/kotlin/i/InboxTest.kt': 'val t = 4.dp',
                'android/platform/notify/src/main/kotlin/n/Notify.kt': 'val c = Color.Blue',
                'android/module/voice/src/main/kotlin/v/Voice.kt': 'val v = 6.dp',
                'android/build-logic/src/main/kotlin/Plugin.kt': 'val p = 5.dp',
            }
            for name, text in files.items():
                (root / name).parent.mkdir(parents=True, exist_ok=True)
                (root / name).write_text(text)
            current, wildcards = scan(root)
        self.assertEqual({'android/app/src/main/java/a/App.kt', 'android/core/designsystem/src/main/kotlin/d/Parts.kt',
                          'android/core/hub/src/main/kotlin/h/Hub.kt', 'android/feature/inbox/src/main/kotlin/i/Inbox.kt',
                          'android/platform/notify/src/main/kotlin/n/Notify.kt', 'android/module/voice/src/main/kotlin/v/Voice.kt'},
                         set(current['files']))
        self.assertEqual({'app', 'core/designsystem', 'core/hub', 'feature/inbox', 'module/voice', 'platform/notify'}, set(current['modules']))
        self.assertEqual(1, current['modules']['core/designsystem']['color']['hardcoded'])  # the design system counts too
        self.assertEqual(['android/core/hub/src/main/kotlin/h/Hub.kt'], wildcards)  # the design system may use wildcards


if __name__ == '__main__':
    unittest.main()
