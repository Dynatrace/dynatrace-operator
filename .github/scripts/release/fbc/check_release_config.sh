#!/usr/bin/env bash
# Checks a release-config.yaml before it is pushed: a second opinion on what generate_release_config.sh wrote.
# A wrong file sends a wrong version to every customer of a catalog. All findings are reported.
#
# Rules
#   1. the structure follows Red Hat's release-config-schema.json, every template is listed once, and an entry has
#      only template_name, channels, replaces and skipRange (no defaultChannel); if not, nothing else is checked
#   2. the template exists and the version is not in it yet
#   3. skipRange is "<version"
#   4. channels are exactly [alpha, stable, stable-v<minor>] or, for a back-port, exactly [stable-v<minor>]
#   5. replaces is the version the rule expects:
#        alpha/stable/stable-v<minor>  the version is the newest, and replaces the newest version of the template
#                                      (for a new minor that is the last bundle of the previous minor: the bridge)
#        stable-v<minor> only          a newer version exists, and the version replaces the newest of its minor
set -uo pipefail

# shellcheck source=common.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/common.sh"

[[ $# -ge 2 ]] || { echo "usage: $0 <operator root> <version> [<release-config.yaml>]" >&2; exit 2; }

root="${1%/}"
version="$2"
file="${3:-${root}/${version}/release-config.yaml}"

fbc_need jq
fbc_need yq
fbc_is_semver "$version" || fbc_die "version '$version' is not x.y.z"
[[ -f "$file" ]] || fbc_die "${file} not found"

cfg="$(yq -o json '.' "$file" 2>/dev/null)" || fbc_die "${file} is not valid YAML"
jq -e 'type == "object"' >/dev/null 2>&1 <<<"$cfg" || fbc_die "${file} is empty or not a mapping"

minor="${version%.*}"
findings=()
bad() {
    findings+=("$*")
}
report_and_exit() {
    local f
    for f in "${findings[@]}"; do
        echo "FAIL ${f}" >&2
    done
    echo "${file}: ${#findings[@]} finding(s)" >&2
    exit 1
}

# 1. structure. Source of the schema rules:
#    https://github.com/redhat-openshift-ecosystem/operator-pipelines/blob/main/operatorcert/schemas/release-config-schema.json
schema_findings="$(jq -r '
    def str: type == "string";
    def strlist: type == "array" and length > 0 and all(.[]; str) and (unique | length) == length;
    ( (keys - ["catalog_templates", "merge"] | if length > 0 then "unexpected top-level key(s): \(join(","))" else empty end),
      (if has("merge") then "merge must not be set: a release PR has to be reviewed before it is merged" else empty end),
      (if (has("catalog_templates") | not) then "catalog_templates is required"
       elif (.catalog_templates | type) != "array" then "catalog_templates must be a list"
       elif (.catalog_templates | length) == 0 then "catalog_templates must not be empty"
       else
         (if ([.catalog_templates[] | objects | .template_name] | (unique | length) != length) then "a template is listed more than once" else empty end),
         (.catalog_templates | to_entries[] | .key as $i | .value as $e | "entry \($i + 1)" as $n
          | if ($e | type) != "object" then "\($n) must be a mapping"
            else
              (if ($e.template_name | str) | not then "\($n): template_name is required and must be a string" else empty end),
              (if ($e.channels | strlist) | not then "\($n): channels is required and must be a list of unique strings with at least one item" else empty end),
              (if ($e | has("replaces")) and (($e.replaces | str) | not) then "\($n): replaces must be a string" else empty end),
              (if ($e | has("skipRange")) and (($e.skipRange | str) | not) then "\($n): skipRange must be a string" else empty end),
              (if ($e | has("defaultChannel")) then "\($n): defaultChannel must not be set" else empty end),
              ($e | keys - ["template_name", "channels", "replaces", "skipRange", "defaultChannel"]
               | if length > 0 then "\($n): unexpected key(s): \(join(","))" else empty end)
            end)
       end) )' <<<"$cfg")" || fbc_die "internal error: the structure check could not run"
if [[ -n "$schema_findings" ]]; then
    while IFS= read -r line; do
        bad "$line"
    done <<<"$schema_findings"
    report_and_exit
fi

count="$(jq '.catalog_templates | length' <<<"$cfg")"
for ((i = 0; i < count; i++)); do
    entry="$(jq -c ".catalog_templates[$i]" <<<"$cfg")"
    name="$(jq -r '.template_name' <<<"$entry")"

    # 2. template and version
    template="${root}/catalog-templates/${name}"
    if [[ ! -f "$template" ]]; then
        bad "${name}: ${template} does not exist"
        continue
    fi
    existing="$(fbc_template_versions "$template")"
    newest="$(sort -V <<<"$existing" | tail -1)"
    if grep -q -x -F "$version" <<<"$existing"; then
        bad "${name}: version ${version} is already in the template"
        continue
    fi

    # 3. skipRange
    skip_range="$(jq -r '.skipRange // ""' <<<"$entry")"
    [[ "$skip_range" == "<${version}" ]] || bad "${name}: skipRange is '${skip_range}', expected '<${version}'"

    # 4. channels, and 5. which version replaces must name
    channels="$(jq -r '.channels | sort | join(",")' <<<"$entry")"
    case "$channels" in
        "alpha,stable,stable-v${minor}")
            if ! fbc_newer "$version" "$newest"; then
                bad "${name}: ${newest} is newer than ${version}, so ${version} is a back-port and must only go to stable-v${minor}, never to alpha or stable"
                continue
            fi
            expected="$newest"
            why="the newest version"
            [[ "${newest%.*}" == "$minor" ]] || why="the last bundle of the previous minor, the bridge into ${minor}"
            ;;
        "stable-v${minor}")
            if fbc_newer "$version" "$newest"; then
                bad "${name}: ${version} is the newest version, so it is not a back-port and must go to alpha, stable and stable-v${minor}"
                continue
            fi
            expected="$(fbc_template_versions "$template" "stable-v${minor}" | sort -V | tail -1)"
            if [[ -z "$expected" ]]; then
                bad "${name}: the template has no channel stable-v${minor} for the back-port"
                continue
            fi
            if ! fbc_newer "$version" "$expected"; then
                bad "${name}: ${version} is older than ${expected}, which is already in stable-v${minor}"
                continue
            fi
            why="the newest version of ${minor}"
            ;;
        *)
            bad "${name}: channels [${channels}] are not allowed: they must be exactly [alpha,stable,stable-v${minor}] or, for a back-port, exactly [stable-v${minor}]"
            continue
            ;;
    esac

    replaces="$(jq -r '.replaces // ""' <<<"$entry")"
    want="$(fbc_template_package "$template").v${expected}"
    if [[ -z "$replaces" ]]; then
        bad "${name}: replaces is missing, expected ${want}"
    elif [[ "$replaces" != "$want" ]]; then
        bad "${name}: replaces must be ${want} (${why}), found ${replaces}"
    fi
done

[[ "${#findings[@]}" -eq 0 ]] || report_and_exit
echo "${file}: OK" >&2
