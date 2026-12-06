"""Regressions for the opt-in Blade corpus harness."""

import json
from pathlib import Path
import runpy
import sys
import tempfile
import unittest
from unittest.mock import patch

RUNNER = runpy.run_path(str(Path(__file__).resolve().parents[1] / "scripts/corpus"))
P = RUNNER["Process"]

PROJECT = """[[project]]
name = "test-app"
repository = "https://github.com/example/app"
commit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
default_branch = "main"
license = "MIT"
kind = "app"
view_count = 1
views = ["resources/views/**/*.blade.php"]
"""


class ManifestTest(unittest.TestCase):
    def test_pinned_corpus_size(self):
        projects = RUNNER["projects"]()
        self.assertEqual(len(projects), 63)
        self.assertEqual(sum(p["view_count"] for p in projects), 7003)

    def test_rejects_malformed_records(self):
        with tempfile.TemporaryDirectory() as tmp:
            manifest = Path(tmp) / "projects.toml"
            for bad in (
                "", "project = [42]", PROJECT * 2,
                PROJECT.replace("test-app", "../test-app"),
                PROJECT.replace("https://github.com/", "ssh://github.com/"),
                PROJECT.replace("example/app", "../app"),
                PROJECT.replace("a" * 40, "main"),
                PROJECT.replace("MIT", ""),
                PROJECT.replace('"app"', '"unknown"'),
                PROJECT.replace("view_count = 1", "view_count = true"),
                PROJECT.replace("view_count = 1", "view_count = 0"),
                PROJECT.replace('"resources/views/**/*.blade.php"', ""),
                PROJECT.replace("resources/views", "../views"),
                PROJECT.replace("*.blade.php", "*.php"),
            ):
                with self.subTest(manifest=bad):
                    manifest.write_text(bad)
                    with self.assertRaises(ValueError):
                        RUNNER["projects"](manifest)
            manifest.write_text(PROJECT)
            self.assertEqual(RUNNER["projects"](manifest)[0]["name"], "test-app")


class InventoryTest(unittest.TestCase):
    def test_checks_pin_count_and_regular_files(self):
        git = RUNNER["git"]
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            git(path, "init", "-q", "--template=")
            source = path / "views" / "good.blade.php"
            source.parent.mkdir()
            source.write_text("test")
            git(path, "add", ".")
            git(path, "-c", "user.name=Corpus Test", "-c", "user.email=corpus@example.test",
                "commit", "-qm", "test")
            commit = git(path, "rev-parse", "HEAD").decode().strip()
            project = dict(name="test-app", commit=commit, view_count=1, views=["views/**/*.blade.php"])
            git(path, "sparse-checkout", "set", "--no-cone", "--stdin",
                input=RUNNER["sparse_patterns"](project).encode())
            inventory = RUNNER["inventory"]
            self.assertEqual(inventory(project, path), [source.relative_to(path)])
            with self.assertRaisesRegex(ValueError, "unexpected checkout commit"):
                inventory(dict(project, commit="b" * 40), path)
            with self.assertRaisesRegex(ValueError, "found 1 views, expected 2"):
                inventory(dict(project, view_count=2), path)
            with self.assertRaisesRegex(ValueError, "sparse view globs changed"):
                inventory(dict(project, views=["other/**/*.blade.php"]), path)
            source.unlink()
            source.symlink_to("elsewhere.blade.php")
            git(path, "add", ".")
            git(path, "-c", "user.name=Corpus Test", "-c", "user.email=corpus@example.test",
                "commit", "-qm", "test symlink")
            project["commit"] = git(path, "rev-parse", "HEAD").decode().strip()
            with self.assertRaisesRegex(ValueError, "expected a regular Blade file"):
                inventory(project, path)


class ViewContextTest(unittest.TestCase):
    def test_uses_nearest_views_root_then_stubs_then_parent(self):
        ctx = RUNNER["view_context"]
        for file, root in (
            ("packages/views/nested/Views/message/show.blade.php", "packages/views/nested/Views"),
            ("stubs/package/mail/welcome.blade.php", "stubs"),
            ("packages/mail/welcome.blade.php", "packages/mail"),
        ):
            with self.subTest(file=file):
                self.assertEqual(ctx(Path(file), Path()), (Path(root), ""))

    def test_only_resolved_anonymous_view_is_invoked_as_a_component(self):
        ctx = RUNNER["view_context"]
        root = Path("packages/example/resources/views")
        component_dir = root / "components/ui/badge"
        fallback = component_dir / "index.blade.php"
        own = component_dir / "badge.blade.php"
        exact = component_dir.with_suffix(".blade.php")
        with tempfile.TemporaryDirectory() as tmp:
            stage = Path(tmp)
            (stage / component_dir).mkdir(parents=True)
            (stage / own).touch()
            self.assertEqual(ctx(own, stage), (root, "ui.badge"))
            (stage / fallback).touch()
            self.assertEqual(ctx(fallback, stage), (root, "ui.badge"))
            self.assertEqual(ctx(own, stage), (root, ""))
            (stage / exact).touch()
            self.assertEqual(ctx(exact, stage), (root, "ui.badge"))
            self.assertEqual(ctx(fallback, stage), (root, ""))
            self.assertEqual(ctx(root / "components/invalid name.blade.php", stage), (root, ""))


class RatchetTest(unittest.TestCase):
    def setUp(self):
        self.row = dict.fromkeys(RUNNER["COUNTS"], 0)
        self.row.update(commit="a" * 40, files=10, clean=9, compared=5, matched=5)

    def test_rejects_each_regression_independently(self):
        regressions = RUNNER["regressions"]
        for key in RUNNER["COUNTS"]:
            old = self.row[key]
            new = old - 1 if key in RUNNER["HIGHER_IS_BETTER"] else old + 1
            with self.subTest(key=key):
                self.assertEqual(regressions({"a": self.row}, {"a": dict(self.row, **{key: new})}),
                                 [f"a: {key} {old} -> {new}"])
        self.assertEqual(regressions({"a": self.row}, {"a": dict(self.row, files=9)}), ["a: files 10 -> 9"])
        self.assertEqual(regressions({"a": self.row}, {"a": dict(self.row, commit="b" * 40)}),
                         ["a: source pin changed"])
        self.assertEqual(regressions({"a": self.row}, {}), ["a: project set changed"])

    def test_allows_improvements_and_does_not_require_php_in_go_only(self):
        regressions = RUNNER["regressions"]
        before = {"a": dict(self.row, compile_failures=1)}
        after = {"a": dict(self.row, clean=10, matched=6, compared=6)}
        self.assertEqual(regressions(before, after), [])
        go_only = {"a": {k: after["a"][k] for k in ("commit", *RUNNER["GO_COUNTS"])}}
        self.assertEqual(regressions(before, go_only, RUNNER["GO_COUNTS"]), [])
        go_only["a"]["clean"] = 8
        self.assertEqual(regressions(before, go_only, RUNNER["GO_COUNTS"]), ["a: clean 9 -> 8"])

    def test_full_schema_is_required_for_baseline(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "baseline.json"
            load = RUNNER["load_baseline"]
            with self.assertRaisesRegex(ValueError, "missing"):
                load(path)
            base = {"schema": 1, "projects": {"a": self.row}}
            for invalid in (dict(base, schema=2), dict(base, mode="go-only"), dict(base, projects={"a": {}})):
                path.write_text(json.dumps(invalid))
                with self.assertRaises(ValueError):
                    load(path)
            path.write_text(json.dumps(base))
            self.assertEqual(load(path), base["projects"])


class ProcessAndCalibrationTest(unittest.TestCase):
    def test_staging_rejects_oversize_before_starting_migration(self):
        migrate = RUNNER["migrate"]
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            source, scratch = root / "input.blade.php", root / "stage"
            scratch.mkdir()
            limit = RUNNER["MAX_SOURCE_BYTES"]
            self.assertEqual(limit, 4 * 1024 * 1024)
            with source.open("wb") as stream:
                stream.truncate(limit + 1)
            with patch.dict(migrate.__globals__, {"bounded": self.fail}):
                result, record = migrate("cli", source, root / "out.blade.html", scratch)
            self.assertIsNone(record)
            self.assertIn(f"exceeds {limit} bytes", result.err)
            self.assertEqual(list(scratch.iterdir()), [])

            def inspect_stage(args, cwd):
                self.assertEqual(args[2].stat().st_size, limit)
                return P("error", 2, b"", "probe completed")

            with source.open("r+b") as stream:
                stream.truncate(limit)
            with patch.dict(migrate.__globals__, {"bounded": inspect_stage}):
                result, _ = migrate("cli", source, root / "out.blade.html", scratch)
            self.assertEqual(result.err, "probe completed")

    def test_parity_process_failures_regress_even_if_render_failure_count_is_unchanged(self):
        compare = RUNNER["compare"]
        project = dict(name="test", commit="a" * 40)

        def migrate(cli, source, target, scratch):
            target.write_bytes(b"test")
            return P("ok", 0, b"", ""), dict(pending=0, by_kind={})

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            checkout = root / project["name"]
            checkout.mkdir()
            (checkout / "view.blade.php").touch()
            with patch.dict(compare.__globals__, {
                "CHECKOUTS": root,
                "inventory": lambda *_: [Path("view.blade.php")],
                "migrate": migrate,
                "oracle_render": lambda *_: ("ok", b"test", ""),
            }):
                def compare_with(status):
                    def bounded(args, cwd, **kwargs):
                        if args[1] == "render":
                            return P(status, 3, b"", "probe")
                        return P("ok", 0, b'{"render_status":"ok"}', "")
                    with patch.dict(compare.__globals__, {"bounded": bounded}):
                        return compare(project, "cli", "worker", "oracle", root)[0]
                before = compare_with("error")
                for status, counter in RUNNER["PROCESS_FAILURES"].items():
                    with self.subTest(status=status):
                        after = compare_with(status)
                        self.assertEqual(before["render_failures"], after["render_failures"])
                        self.assertEqual(RUNNER["regressions"]({"test": before}, {"test": after}),
                                         [f"test: {counter} 0 -> 1"])

    def test_go_limits_and_exact_output(self):
        bounded = RUNNER["bounded"]
        with tempfile.TemporaryDirectory() as tmp:
            overflowing = [sys.executable, "-c", "import os; os.write(1, b'x' * 2048); os.write(1, b'x')"]
            waiting = [sys.executable, "-c", "import time; time.sleep(60)"]
            probe = [sys.executable, "-c", (
                "import os,resource; "
                "assert os.environ['GOMEMLIMIT'] == '512MiB'; "
                "assert resource.getrlimit(resource.RLIMIT_AS) == (-1,-1); "
                "assert resource.getrlimit(resource.RLIMIT_CORE) == (0,0); "
                "os.write(1, b' A\\n')"
            )]
            exact = [sys.executable, "-c", "import os; os.write(1, b'x' * 1024)"]
            with patch.dict(bounded.__globals__, OUTPUT_LIMIT=1024, WALL_SECONDS=5.0):
                self.assertEqual(bounded(overflowing, tmp).status, "output_limit")
                self.assertEqual(bounded(probe, tmp).out, b" A\n")
                self.assertEqual(bounded(exact, tmp).out, b"x" * 1024)
                self.assertEqual(bounded([sys.executable, "-c", "raise SystemExit(3)"], tmp, worker=True).status,
                                 "panic")
            with patch.dict(bounded.__globals__, OUTPUT_LIMIT=1024, WALL_SECONDS=0.25):
                self.assertEqual(bounded(waiting, tmp).status, "timeout")

    def test_oracle_render_runs_only_via_sandbox_with_php_limits(self):
        fn = RUNNER["oracle_render"]
        stage = Path("/host/stage")
        fake = (["/usr/bin/bwrap", "--unshare-all"], ["/usr/bin/php8.4", "/oracle/render.php", "--corpus"])

        def probe(args, cwd, *, php):
            self.assertTrue(php)
            self.assertEqual(args, [
                "/usr/bin/bwrap", "--unshare-all", "--ro-bind", stage, "/upstream",
                "--remount-ro", "/", "--", "/usr/bin/php8.4", "/oracle/render.php", "--corpus",
                Path("/upstream/views"), Path("/upstream/views/file.blade.php"), "",
            ])
            return P("ok", 0, RUNNER["ORACLE_MARKER"] + b"bytes", "")

        with patch.dict(fn.__globals__, {"bounded": probe}):
            self.assertEqual(fn(fake, stage, Path("views"), Path("views/file.blade.php"), "", stage),
                             ("ok", b"bytes", ""))

    def test_distribution_retains_views_without_successful_measurements(self):
        report = RUNNER["calibration"]({"a": [
            {"path": "one", "original_source_bytes": 100, "compile_ns": 10},
            {"path": "two", "original_source_bytes": 250},
        ]})
        self.assertEqual(report["views"], 2)
        self.assertEqual(report["distributions"]["original_source_bytes"],
                         dict(samples=2, p50=100, p95=250, p99=250, max=250))
        self.assertEqual(report["distributions"]["compile_ns"]["samples"], 1)
        self.assertEqual(report["distributions"]["render_work_units"],
                         dict(samples=0, p50=None, p95=None, p99=None, max=None))


if __name__ == "__main__":
    unittest.main()
