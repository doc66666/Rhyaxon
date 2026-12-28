"""Negative controls on a private copy of one recorded trial."""
from pathlib import Path
import runpy
from tempfile import TemporaryDirectory
import unittest
import zipfile

HERE = Path(__file__).resolve().parent
ARCHIVE = HERE.parent / "docs/experiments/1227/archive/06-comparison.zip"
reconcile = runpy.run_path(str(HERE/"net-route-report.py"))["reconcile"]


class TestRouteReceipts(unittest.TestCase):
    def test_short3(self):
        with TemporaryDirectory() as workspace, zipfile.ZipFile(ARCHIVE) as package:
            folder = Path(workspace)/"short3"
            folder.mkdir()
            for stem in ("events", *range(1, 10)):
                file = folder/f"{stem}.log"
                file.write_bytes(package.read("short3/" + file.name))
            self.assertEqual(len(list(reconcile(folder))), 180)
            for name, before, after, message in (
                ("4.log", "duplicate=false", "duplicate=true", "commit"),
                ("7.log", " hop id=", " missing id=", "missing hop"),
                ("1.log", "sha=", "sha=0", "attempt mismatch"),
                ("1.log", "ok=true sha", "ok=false sha", "unconfirmed"),
            ):
                with self.subTest(corruption=message):
                    log = folder/name
                    text = log.read_text()
                    self.assertIn(before, text)
                    log.write_text(text.replace(before, after, 1))
                    try:
                        with self.assertRaisesRegex(ValueError, message):
                            list(reconcile(folder))
                    finally:
                        log.write_text(text)


if __name__ == "__main__":
    unittest.main()
