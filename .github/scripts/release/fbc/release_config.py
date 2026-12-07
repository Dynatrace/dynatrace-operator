"""Writes and checks the release-config.yaml that tells Red Hat's release bot how to add a new bundle to the FBC
catalog templates of an operator repo (community-operators-prod, certified-operators, redhat-marketplace-operators).

    release_config.py generate <operator root> <version> [--stdout]
    release_config.py check <operator root> <version>

<operator root> is operators/dynatrace-operator (or dynatrace-operator-rhmp): it holds ci.yaml, catalog-templates/ and
one folder per version. The bundle of <version> must already be in <operator root>/<version>/.

Which templates: every template of the ci.yaml mapping that serves a catalog inside the OCP label of the bundle
(com.redhat.openshift.versions in metadata/annotations.yaml; "v4.14" means 4.14 and later).

What a template gets, from the versions that are already in it:

newest version, its minor exists (main-line)   alpha, stable, stable-v<minor>   replaces the newest version
newest version, a new minor (new-minor)        alpha, stable, stable-v<minor>   replaces the newest version, which is
                                                                                  the last bundle of the previous minor
older than the newest version (back-port)      stable-v<minor> only             replaces the newest of its minor
anything else is refused: a person has to decide.

skipRange is always "<version", and defaultChannel is never set (the bot ignores it for existing templates).

check validates a file in three layers, and stops at the first layer that has findings:
  1. Red Hat's release-config-schema.json (the copy next to this script)
  2. our own rules, which the schema does not have: no merge, no defaultChannel or other keys, every template once
  3. the file is what `generate` would write now: the same templates, channels, replaces and skipRange
"""
import argparse
import json
import re
import sys
from pathlib import Path
import yaml
from jsonschema import Draft202012Validator

# A copy of https://github.com/redhat-openshift-ecosystem/operator-pipelines/blob/main/operatorcert/schemas/release-config-schema.json
# Update it when Red Hat changes the schema.
SCHEMA = Path(__file__).with_name("release-config-schema.json")
OCP_LABEL = "com.redhat.openshift.versions"
ENTRY_KEYS = {"template_name", "channels", "replaces", "skipRange"}


class ReleaseConfigError(Exception):
    """The input is wrong or the release cannot be classified: Manually look at it."""


def version_key(version):
    return tuple(int(part) for part in version.split("."))


def minor_of(version):
    return version.rsplit(".", 1)[0]


def catalog_key(name):  # "v4.14" -> (4, 14)
    match = re.fullmatch(r"v(\d+)\.(\d+)", name)
    if not match:
        raise ReleaseConfigError(f"unsupported catalog name '{name}', only vX.Y is supported")
    return int(match[1]), int(match[2])


def load(path):
    if not path.is_file():
        raise ReleaseConfigError(f"{path} not found")
    try:
        return yaml.safe_load(path.read_text())
    except yaml.YAMLError:
        raise ReleaseConfigError(f"{path} is not valid YAML") from None


def version_arg(text):
    if not re.fullmatch(r"\d+\.\d+\.\d+", text):
        raise argparse.ArgumentTypeError(f"version '{text}' is not x.y.z")
    return text


def config_path(root, version):
    return root / version / "release-config.yaml"


def channel_versions(template):
    """{channel name: [bundle versions]} of an FBC basic template."""
    channels = {}
    for item in template["entries"]:
        if item.get("schema") == "olm.channel":
            names = [bundle["name"] for bundle in item["entries"]]
            channels[item["name"]] = [m[1] for m in (re.search(r"\.v(\d+\.\d+\.\d+)$", n) for n in names) if m]
    return channels


def package_of(template):
    return next(item["name"] for item in template["entries"] if item.get("schema") == "olm.package")


def plan(template, version):
    """(kind, channels, version that is replaced) of a version in one template, see the rules at the top."""
    channels = channel_versions(template)
    existing = sorted({v for versions in channels.values() for v in versions}, key=version_key)
    if not existing:
        raise ReleaseConfigError("the template has no bundles")
    if version in existing:
        raise ReleaseConfigError(f"version {version} is already in the template")
    newest = existing[-1]
    minor_channel = f"stable-v{minor_of(version)}"

    if version_key(version) > version_key(newest):
        kind = "main-line" if channels.get(minor_channel) else "new-minor"
        return kind, ["alpha", "stable", minor_channel], newest

    in_minor = sorted(channels.get(minor_channel, []), key=version_key)
    if not in_minor:
        raise ReleaseConfigError(f"cannot classify {version}: it is older than {newest} and there is no channel {minor_channel}, decide by hand")
    if version_key(version) < version_key(in_minor[-1]):
        raise ReleaseConfigError(f"{version} is older than {in_minor[-1]}, which is already in {minor_channel}")
    return "back-port", [minor_channel], in_minor[-1]


def expected_entries(root, version):
    """(OCP label, [(kind, entry)]): what the release-config of a version has to contain, one entry per template."""
    annotations_file = root / version / "metadata" / "annotations.yaml"
    label = ((load(annotations_file) or {}).get("annotations") or {}).get(OCP_LABEL)
    if not label:
        raise ReleaseConfigError(f"{annotations_file} has no {OCP_LABEL}")
    # Only "v4.14" ("4.14 and later"). Ranges ("v4.14-v4.16") and "=v4.14" are refused by catalog_key, so a change of
    # the label format is noticed instead of silently mis-read.
    lowest = catalog_key(label)

    mapping = ((load(root / "ci.yaml") or {}).get("fbc") or {}).get("catalog_mapping") or []
    # A template that maps several catalogs counts as soon as one of them is served (it cannot be split).
    serving = [m for m in mapping if any(catalog_key(c) >= lowest for c in m.get("catalog_names") or [])]
    if not serving:
        raise ReleaseConfigError(f"no template in ci.yaml serves the OCP label {label}")

    entries = []
    for item in serving:
        name = item["template_name"]
        if item.get("type") != "olm.template.basic":
            raise ReleaseConfigError(f"{name}: only olm.template.basic templates are supported")
        template = load(root / "catalog-templates" / name)
        try:
            kind, channels, replaces = plan(template, version)
        except ReleaseConfigError as error:
            raise ReleaseConfigError(f"{name}: {error}") from None
        entries.append((kind, {
            "template_name": name,
            "channels": channels,
            "replaces": f"{package_of(template)}.v{replaces}",
            "skipRange": f"<{version}",
        }))
    return label, entries


class IndentedDumper(yaml.SafeDumper):
    def increase_indent(self, flow=False, indentless=False):
        return super().increase_indent(flow, False)  # lists are indented under their key, like in the templates


def generate(root, version, to_stdout):
    label, entries = expected_entries(root, version)
    print(f"release {version}, OCP label {label}", file=sys.stderr)
    for kind, entry in entries:
        print(f"  {entry['template_name']}: {kind}, channels {','.join(entry['channels'])}, replaces {entry['replaces']}", file=sys.stderr)
    text = "---\n" + yaml.dump({"catalog_templates": [entry for _, entry in entries]}, Dumper=IndentedDumper, sort_keys=False)
    if to_stdout:
        sys.stdout.write(text)
    else:
        path = config_path(root, version)
        path.write_text(text)
        print(f"wrote {path}", file=sys.stderr)


def schema_findings(data):
    validator = Draft202012Validator(json.loads(SCHEMA.read_text()))
    return [f"{error.json_path}: {error.message}" for error in sorted(validator.iter_errors(data), key=lambda e: e.json_path)]


def own_findings(data):  # the schema allows merge, defaultChannel, skips and other keys, we do not
    findings = []
    if "merge" in data:
        findings.append("merge must not be set: the bot PR auto-merges by default and this flow relies on that")
    names = [entry["template_name"] for entry in data["catalog_templates"]]
    if len(names) != len(set(names)):
        findings.append("a template is listed more than once")
    for number, entry in enumerate(data["catalog_templates"], 1):
        if "defaultChannel" in entry:
            findings.append(f"entry {number}: defaultChannel must not be set")
        unexpected = set(entry) - ENTRY_KEYS - {"defaultChannel"}
        if unexpected:
            findings.append(f"entry {number}: unexpected key(s): {', '.join(sorted(unexpected))}")
    return findings


def compare_findings(root, version, data):
    try:
        _, expected = expected_entries(root, version)
    except ReleaseConfigError as error:
        return [str(error)]
    actual = {entry["template_name"]: entry for entry in data["catalog_templates"]}
    findings = []
    for kind, want in expected:
        name = want["template_name"]
        got = actual.pop(name, None)
        if got is None:
            findings.append(f"{name}: missing in the file, the OCP label of the bundle needs it")
            continue
        if sorted(got["channels"]) != sorted(want["channels"]):
            findings.append(f"{name}: channels {got['channels']} are wrong for a {kind}, expected {want['channels']}")
        if got.get("replaces") != want["replaces"]:
            findings.append(f"{name}: replaces is {got.get('replaces', 'missing')}, expected {want['replaces']} ({kind})")
        if got.get("skipRange") != want["skipRange"]:
            findings.append(f"{name}: skipRange is {got.get('skipRange', 'missing')}, expected {want['skipRange']}")
    findings += [f"{name}: not expected, the OCP label of the bundle does not need this template" for name in actual]
    return findings


def check(root, version, path):
    data = load(path)
    return schema_findings(data) or own_findings(data) or compare_findings(root, version, data)


def main():
    parser = argparse.ArgumentParser(description="Writes and checks the release-config.yaml for the FBC catalogs.")
    commands = parser.add_subparsers(dest="command", required=True)
    gen = commands.add_parser("generate", help="write <operator root>/<version>/release-config.yaml")
    chk = commands.add_parser("check", help="check a release-config.yaml, exit 1 on any finding")
    for sub in (gen, chk):
        sub.add_argument("root", type=Path, help="operators/dynatrace-operator (or dynatrace-operator-rhmp)")
        sub.add_argument("version", type=version_arg, help="x.y.z")
    gen.add_argument("--stdout", action="store_true", help="print the file instead of writing it")
    args = parser.parse_args()

    try:
        if args.command == "generate":
            generate(args.root, args.version, args.stdout)
            return 0
        path = config_path(args.root, args.version)
        findings = check(args.root, args.version, path)
    except ReleaseConfigError as error:
        print(f"ERROR: {error}", file=sys.stderr)
        return 1
    for finding in findings:
        print(f"FAIL {finding}", file=sys.stderr)
    print(f"{path}: {len(findings)} finding(s)" if findings else f"{path}: OK", file=sys.stderr)
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main())
