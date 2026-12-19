"""Core registry contracts and negative drift cases for #28869."""
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from ui_governance import registry


ROOT = registry.ROOT


class RegistryTests(unittest.TestCase):
    def test_live_registry(self):
        registry.check()

    def test_navigation_owns_the_sidebar_and_overview(self):
        source = (ROOT / registry.parity.WEB).read_text(encoding="utf-8")
        for field in ("pages", "overview"):
            old = f'owner: "navigation", field: "{field}", entries: ['
            for new in (old.replace("navigation", "placements"), old.replace(field, "tabs")):
                with self.subTest(field=field), self.assertRaisesRegex(ValueError, "ownership"):
                    registry.navigation(source.replace(old, new))

    def test_scoped_catalog_detects_a_stale_projection_without_losing_module_shortcuts(self):
        source = '''
                func publicRecommendation() assistantwire.UIPlacementRecommendation {
                    return recommendation([]assistantwire.UIPlacementBucket{
                        {Scope: "web:regular", RegionID: "core/composer.actions", Entries: []assistantwire.UIPlacementEntry{
                            hostedPlacement("core/composer.example", hidden, "web"),
                            hostedPlacement("module/voice/dictation", pinned, "web"),
                        }},
                    })
                }'''
        row = "web:regular core/composer.actions core/composer.example=hidden module/voice/dictation=pinned"
        files = {registry.parity.CATALOG + "recommendation.go": source, registry.PROJECTIONS: row}
        policies = registry.placements(files)
        self.assertEqual(policies["core/composer.actions", "module/voice/dictation"], {"web:regular": "pinned"})
        for stale in (row.replace("=hidden", "=more"), row.replace("=pinned", "=more")):
            with self.subTest(row=stale), self.assertRaisesRegex(ValueError, "scoped Core defaults"):
                registry.placements({**files, registry.PROJECTIONS: stale})

    def test_web_guard_covers_lazy_imports_reexports_and_asset_loads(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            path = root / "web/src/nested/entry.ts"
            path.parent.mkdir(parents=True)
            path.write_text('// import "../../../spec/ui-governance/slots.json"', encoding="utf-8")
            registry.check_web(root)
            for code in ('import data from "../../../spec/ui-governance/slots.json"',
                         'export * from "@/spec/ui-governance/slots.json"',
                         "import(`../../../spec/ui-governance/${file}`)",
                         "fetch('/spec/ui-governance/slots.json')"):
                path.write_text(code, encoding="utf-8")
                with self.subTest(code=code), self.assertRaisesRegex(ValueError, "entry.ts"):
                    registry.check_web(root)


if __name__ == "__main__":
    unittest.main()
