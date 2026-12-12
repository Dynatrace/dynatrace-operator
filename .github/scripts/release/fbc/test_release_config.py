"""Tests for release_config.py. Run with: python -m unittest discover -s .github/scripts/release/fbc

A catalog repo as it looks after the FBC onboarding: v4.12.yaml is alpha only, v4.14.yaml and v4.16.yaml carry
alpha, stable, stable-v1.10, stable-v1.11 with 1.10.0 to 1.10.2 and 1.11.0 to 1.11.1. Everything runs for both
package names (dynatrace-operator and dynatrace-operator-rhmp, the marketplace).
"""
import itertools
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
import yaml

SCRIPT = Path(__file__).with_name("release_config.py")
PACKAGES = ["dynatrace-operator", "dynatrace-operator-rhmp"]
MAIN_LINE = ["alpha", "stable", "stable-v1.11"]
MAPPING = [  # template, catalogs
    ("v4.12.yaml", ["v4.12", "v4.13"]),
    ("v4.14.yaml", ["v4.14", "v4.15"]),
    ("v4.16.yaml", ["v4.16", "v4.17", "v4.18", "v5.0"]),
]


def bundles(package, versions):
    return [{"name": f"{package}.v{v}", "skipRange": f"<{v}", **({"replaces": f"{package}.v{r}"} if r else {})} for v, r in versions]


def template(package, full):
    def channel(name, versions):
        return {"schema": "olm.channel", "package": package, "name": name, "entries": bundles(package, versions)}

    m10 = [("1.10.0", None), ("1.10.1", "1.10.0"), ("1.10.2", "1.10.1")]
    m11 = [("1.11.0", "1.10.2"), ("1.11.1", "1.11.0")]
    if not full:
        entries = [{"schema": "olm.package", "name": package, "defaultChannel": "alpha"}, channel("alpha", [("1.9.0", None)])]
    else:
        entries = [{"schema": "olm.package", "name": package, "defaultChannel": "stable"},
                   channel("alpha", m10 + m11), channel("stable", m10 + m11),
                   channel("stable-v1.10", m10), channel("stable-v1.11", m11)]
    return {"schema": "olm.template.basic", "entries": entries}


def put(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(data if isinstance(data, str) else yaml.safe_dump(data, sort_keys=False))


class ReleaseConfigTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name)
        self.counter = itertools.count()

    def packages(self):
        for package in PACKAGES:
            with self.subTest(package=package):
                yield package

    def root(self, package, version="1.11.2", label="v4.14"):
        """A fresh operator root with the bundle folder of <version>, labelled <label> (None: no label)."""
        root = self.tmp / f"repo{next(self.counter)}" / "operators" / package
        for name, _ in MAPPING:
            put(root / "catalog-templates" / name, template(package, full=name != "v4.12.yaml"))
        put(root / "ci.yaml", {"fbc": {"enabled": True, "catalog_mapping": [
            {"template_name": n, "catalog_names": c, "type": "olm.template.basic"} for n, c in MAPPING]}})
        annotations = {"annotations": {"com.redhat.openshift.versions": label} if label else {}}
        put(root / version / "metadata" / "annotations.yaml", annotations)
        return root

    def cli(self, *args):
        return subprocess.run([sys.executable, str(SCRIPT), *map(str, args)], capture_output=True, text=True, check=False)

    def generate(self, root, version):
        result = self.cli("generate", root, version)
        self.assertEqual(result.returncode, 0, result.stderr)
        return root / version / "release-config.yaml"

    def assertBlocked(self, result, message):
        self.assertEqual(result.returncode, 1, "the checker accepted a wrong file")
        self.assertIn(message, result.stderr)

    # --- generate -------------------------------------------------------------------------------------------------

    def test_generate_writes_the_expected_entries(self):
        cases = [  # name, version, label, templates, channels, replaces
            ("main-line", "1.11.2", "v4.14", ["v4.14.yaml", "v4.16.yaml"], MAIN_LINE, "1.11.1"),
            ("back-port", "1.10.3", "v4.14", ["v4.14.yaml", "v4.16.yaml"], ["stable-v1.10"], "1.10.2"),
            ("new minor", "1.12.0", "v4.14", ["v4.14.yaml", "v4.16.yaml"], ["alpha", "stable", "stable-v1.12"], "1.11.1"),
            ("label v4.16: only the template of 4.16 and later", "1.12.0", "v4.16", ["v4.16.yaml"], ["alpha", "stable", "stable-v1.12"], "1.11.1"),
            ("label v4.15: v4.14.yaml still serves catalog 4.15", "1.11.2", "v4.15", ["v4.14.yaml", "v4.16.yaml"], MAIN_LINE, "1.11.1"),
        ]
        for package in self.packages():
            for name, version, label, templates, channels, replaces in cases:
                with self.subTest(case=name):
                    result = self.cli("generate", self.root(package, version, label), version, "--stdout")
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertTrue(result.stdout.startswith("---\n"))
                    self.assertEqual(yaml.safe_load(result.stdout), {"catalog_templates": [
                        {"template_name": t, "channels": channels, "replaces": f"{package}.v{replaces}", "skipRange": f"<{version}"}
                        for t in templates]})

    def test_generate_writes_the_file_next_to_the_bundle(self):
        for package in self.packages():
            path = self.generate(self.root(package), "1.11.2")
            self.assertTrue(path.read_text().startswith("---\n"))
            self.assertNotIn("defaultChannel", path.read_text())

    def test_generate_refuses(self):
        cases = [  # name, version, label, message
            ("a version that is already in the template", "1.11.1", "v4.14", "already in"),
            ("a back-port to a minor without a channel", "1.9.5", "v4.14", "cannot classify"),
            ("a version older than the newest of its own minor", "1.10.1", "v4.14", "already in"),
            ("an unsupported label", "1.11.2", "v4.x", "unsupported catalog name"),
            ("a range label", "1.11.2", "v4.14-v4.15", "unsupported catalog name"),
            ("a label no template serves", "1.11.2", "v6.1", "no template"),
            ("a bundle without the OCP label", "1.11.2", None, "has no com.redhat.openshift.versions"),
        ]
        for package in self.packages():
            for name, version, label, message in cases:
                with self.subTest(case=name):
                    result = self.cli("generate", self.root(package, version, label), version, "--stdout")
                    self.assertEqual(result.returncode, 1)
                    self.assertIn(message, result.stderr)

    def test_a_version_that_is_not_x_y_z_is_refused(self):
        result = self.cli("generate", self.root(PACKAGES[0]), "1.11", "--stdout")
        self.assertEqual(result.returncode, 2)  # argparse rejects it
        self.assertIn("is not x.y.z", result.stderr)

    # --- check ----------------------------------------------------------------------------------------------------

    def test_check_accepts_what_generate_wrote(self):
        for package in self.packages():
            for version, label in [("1.11.2", "v4.14"), ("1.10.3", "v4.14"), ("1.12.0", "v4.14"), ("1.12.0", "v4.16")]:
                with self.subTest(version=version, label=label):
                    root = self.root(package, version, label)
                    self.generate(root, version)
                    result = self.cli("check", root, version)
                    self.assertEqual(result.returncode, 0, result.stderr)

    def test_check_blocks_a_wrong_file(self):
        def entry(d, i=0):
            return d["catalog_templates"][i]

        cases = [  # name, version, mutation(d, package), message
            # the rules of the release kinds
            ("unknown channel name", "1.11.2", lambda d, p: entry(d).update(channels=["alpha", "stable", "stable-v1.13"]), "for a main-line"),
            ("stable without alpha", "1.11.2", lambda d, p: entry(d).update(channels=["stable", "stable-v1.11"]), "for a main-line"),
            ("a back-port in stable and alpha", "1.10.3", lambda d, p: entry(d).update(channels=["alpha", "stable", "stable-v1.10"]), "for a back-port"),
            ("a new minor marked as back-port", "1.12.0", lambda d, p: entry(d).update(channels=["stable-v1.12"]), "for a new-minor"),
            ("a wrong bridge into a new minor", "1.12.0", lambda d, p: entry(d).update(replaces=f"{p}.v1.10.2"), "(new-minor)"),
            ("a back-port that replaces a newer minor", "1.10.3", lambda d, p: entry(d).update(replaces=f"{p}.v1.11.1"), "(back-port)"),
            ("main-line that does not replace the newest", "1.11.2", lambda d, p: entry(d).update(replaces=f"{p}.v1.11.0"), "(main-line)"),
            ("replaces a version that is not in the template", "1.11.2", lambda d, p: entry(d).update(replaces=f"{p}.v1.11.7"), "replaces is"),
            ("missing replaces", "1.11.2", lambda d, p: entry(d).pop("replaces"), "replaces is missing"),
            ("wrong skipRange", "1.11.2", lambda d, p: entry(d).update(skipRange="<1.12.0"), "skipRange is <1.12.0"),
            ("missing skipRange", "1.11.2", lambda d, p: entry(d).pop("skipRange"), "skipRange is missing"),
            ("a template that is missing", "1.11.2", lambda d, p: d["catalog_templates"].pop(1), "missing in the file"),
            ("a template that the label does not need", "1.11.2", lambda d, p: d["catalog_templates"].append(
                {"template_name": "v4.12.yaml", "channels": ["alpha"], "replaces": f"{p}.v1.9.0", "skipRange": "<1.11.2"}), "not expected"),
            ("a template that is not in the ci.yaml mapping", "1.11.2", lambda d, p: entry(d, 1).update(template_name="v4.99.yaml"), "not expected"),
            # our own rules, which Red Hat's schema does not have
            ("merge", "1.11.2", lambda d, p: d.update(merge=True), "merge must not be set"),
            ("defaultChannel", "1.11.2", lambda d, p: entry(d).update(defaultChannel="stable"), "defaultChannel must not be set"),
            ("an unexpected key (skips)", "1.11.2", lambda d, p: entry(d).update(skips=["x"]), "unexpected key"),
            ("a template listed twice", "1.11.2", lambda d, p: d["catalog_templates"].append({**entry(d), "channels": ["stable-v1.11"]}), "listed more than once"),
            # Red Hat's schema (the messages are the ones of jsonschema)
            ("channels as a string", "1.11.2", lambda d, p: entry(d).update(channels="stable"), "is not of type 'array'"),
            ("empty channels", "1.11.2", lambda d, p: entry(d).update(channels=[]), "should be non-empty"),
            ("duplicate channels", "1.11.2", lambda d, p: entry(d).update(channels=["stable", "stable"]), "non-unique elements"),
            ("missing channels", "1.11.2", lambda d, p: entry(d).pop("channels"), "'channels' is a required property"),
            ("replaces is a number", "1.11.2", lambda d, p: entry(d).update(replaces=5), "5 is not of type 'string'"),
            ("skipRange is a list", "1.11.2", lambda d, p: entry(d).update(skipRange=["<1.11.2"]), "is not of type 'string'"),
            ("missing template_name", "1.11.2", lambda d, p: entry(d).pop("template_name"), "'template_name' is a required property"),
            ("unknown top-level key", "1.11.2", lambda d, p: d.update(foo=1), "Additional properties are not allowed"),
            ("empty catalog_templates", "1.11.2", lambda d, p: d.update(catalog_templates=[]), "should be non-empty"),
            ("catalog_templates is not a list", "1.11.2", lambda d, p: d.update(catalog_templates={"a": 1}), "is not of type 'array'"),
            ("two identical entries", "1.11.2", lambda d, p: d["catalog_templates"].append(dict(entry(d))), "non-unique elements"),
        ]
        for package in self.packages():
            for name, version, mutate, message in cases:
                with self.subTest(case=name):
                    root = self.root(package, version)
                    path = self.generate(root, version)
                    data = yaml.safe_load(path.read_text())
                    mutate(data, package)
                    put(path, data)
                    self.assertBlocked(self.cli("check", root, version), message)

    def test_check_blocks_a_version_that_is_already_in_the_template(self):
        for package in self.packages():
            root = self.root(package, "1.11.1")
            put(root / "1.11.1" / "release-config.yaml", {"catalog_templates": [
                {"template_name": t, "channels": MAIN_LINE, "replaces": f"{package}.v1.11.0", "skipRange": "<1.11.1"}
                for t in ("v4.14.yaml", "v4.16.yaml")]})
            self.assertBlocked(self.cli("check", root, "1.11.1"), "already in the template")

    def test_check_blocks_an_unsupported_label(self):
        for package in self.packages():
            root = self.root(package)
            self.generate(root, "1.11.2")
            put(root / "1.11.2" / "metadata" / "annotations.yaml", {"annotations": {"com.redhat.openshift.versions": "v4.14-v4.15"}})
            self.assertBlocked(self.cli("check", root, "1.11.2"), "unsupported catalog name")

    def test_check_blocks_files_that_cannot_be_read(self):
        for name, text, message in [("not valid YAML", "catalog_templates: [\n", "not valid YAML"),
                                    ("an empty file", "", "is not of type 'object'"),
                                    ("a list", "- a\n", "is not of type 'object'")]:
            for package in self.packages():
                with self.subTest(case=name):
                    root = self.root(package)
                    put(root / "1.11.2" / "release-config.yaml", text)
                    self.assertBlocked(self.cli("check", root, "1.11.2"), message)
        self.assertBlocked(self.cli("check", self.root(PACKAGES[0]), "1.11.2"), "not found")


if __name__ == "__main__":
    unittest.main()
