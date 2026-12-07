import importlib.util
import tempfile
import unittest
from pathlib import Path


SCRIPT = Path(__file__).resolve().parents[1] / "zhijing" / "verify-workbench-dependencies.py"
spec = importlib.util.spec_from_file_location("workbench_dependencies", SCRIPT)
checker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(checker)


class WorkbenchDependencyTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.dist = Path(self.directory.name)
        (self.dist / "index.html").write_text('<script src="/app-assets/index.js"></script>')
        self.assets = self.dist / "assets"
        self.assets.mkdir()

    def vendor(self, name, version):
        prefix = "v" if name == "vue-i18n" else ""
        (self.assets / f"{name}.js").write_text(f"/*! {name} {prefix}{version} */", encoding="utf-8")

    def test_fixed_bundles_pass(self):
        self.vendor("DOMPurify", "3.5.1")
        self.vendor("vue-i18n", "11.4.25")
        self.assertEqual(checker.verify(self.dist), {"DOMPurify": ["3.5.1"], "vue-i18n": ["11.4.25"]})

    def test_previous_public_workbench_is_rejected(self):
        for name, version in [("DOMPurify", "3.4.17"), ("vue-i18n", "11.4.16")]:
            with self.subTest(name=name):
                self.vendor("DOMPurify", "3.5.1")
                self.vendor("vue-i18n", "11.4.25")
                self.vendor(name, version)
                with self.assertRaisesRegex(ValueError, f"unsupported {name}"):
                    checker.verify(self.dist)

    def test_stale_chunk_cannot_hide_beside_fixed_chunks(self):
        self.vendor("DOMPurify", "3.5.1")
        self.vendor("vue-i18n", "11.4.25")
        (self.assets / "vendor-old.js").write_text("/*! DOMPurify 3.4.17 */")
        with self.assertRaisesRegex(ValueError, "unsupported DOMPurify"):
            checker.verify(self.dist)

    def test_unknown_or_prerelease_bundle_is_rejected(self):
        with self.assertRaisesRegex(ValueError, "missing vendor version evidence"):
            checker.verify(self.dist)
        self.vendor("DOMPurify", "3.5.1")
        self.vendor("vue-i18n", "11.4.25-rc.1")
        with self.assertRaisesRegex(ValueError, "unsupported vue-i18n"):
            checker.verify(self.dist)


if __name__ == "__main__":
    unittest.main()
