#!/usr/bin/env bash
# Writes <operator root>/<version>/release-config.yaml, which tells Red Hat's release bot how to add the new
# bundle to the FBC catalog templates.
#
# Which templates: every template of the ci.yaml mapping that serves a catalog inside the bundle's OCP label
# (com.redhat.openshift.versions in metadata/annotations.yaml).
#
# Per template, the rules (from the versions that are already in the template):
#   newest version (main-line or new minor)  channels alpha, stable, stable-v<minor>  replaces the newest version
#                                            (for a new minor that is the last bundle of the previous minor)
#   older than the newest (back-port)        channel stable-v<minor> only             replaces the newest version
#                                                                                     of its minor
#   anything else is refused: a human has to decide.
# skipRange is always "<version"; defaultChannel is never set (the bot ignores it for existing templates).
set -euo pipefail

# shellcheck source=common.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/common.sh"

[[ $# -ge 2 ]] || { echo "usage: $0 <operator root> <version> [--stdout]" >&2; exit 2; }

root="${1%/}"
version="$2"
to_stdout=false
[[ "${3:-}" == "--stdout" ]] && to_stdout=true

fbc_need jq
fbc_need yq
fbc_is_semver "$version" || fbc_die "version '$version' is not x.y.z"
[[ -f "${root}/ci.yaml" ]] || fbc_die "${root}/ci.yaml not found"

bundle_dir="${root}/${version}"
annotations="${bundle_dir}/metadata/annotations.yaml"
[[ -f "$annotations" ]] || fbc_die "${annotations} not found"

# The OCP label "v4.14" means 4.14 and later. Ranges ("v4.14-v4.16") and "=v4.14" are refused, so a change of the
# label format is noticed instead of silently mis-read.
label="$(yq '.annotations["com.redhat.openshift.versions"] // ""' "$annotations")"
[[ -n "$label" ]] || fbc_die "${annotations} has no com.redhat.openshift.versions"
[[ "$label" =~ ^v([0-9]+)\.([0-9]+)$ ]] || fbc_die "unsupported OCP label '${label}' (only vX.Y is supported)"
min=$((10#${BASH_REMATCH[1]} * 1000 + 10#${BASH_REMATCH[2]}))

# Templates that serve at least one catalog from the label on (a template that maps several catalogs cannot be
# split per catalog). Prints "<template name> <type>" per template.
templates="$(yq -o json '.' "${root}/ci.yaml" | jq -r --argjson min "$min" '
    def key: ltrimstr("v") | split(".") | ((.[0] | tonumber) * 1000 + (.[1] | tonumber));
    (.fbc.catalog_mapping // [])[] | select(any((.catalog_names // [])[]; key >= $min)) | "\(.template_name) \(.type)"')"
[[ -n "$templates" ]] || fbc_die "no template in ${root}/ci.yaml serves the OCP label ${label}"

# Applies the rules to one template. Prints "<kind>|<channels, comma separated>|<version that is replaced>".
plan() { # <template>
    local tpl="$1" existing newest minor newest_of_minor
    existing="$(fbc_template_versions "$tpl")"
    [[ -n "$existing" ]] || fbc_die "template $(basename "$tpl") has no bundles"
    if grep -q -x -F "$version" <<<"$existing"; then
        fbc_die "version ${version} is already in $(basename "$tpl")"
    fi
    newest="$(sort -V <<<"$existing" | tail -1)"
    minor="${version%.*}"

    if fbc_newer "$version" "$newest"; then
        if [[ -n "$(fbc_template_versions "$tpl" "stable-v${minor}")" ]]; then
            echo "main-line|alpha,stable,stable-v${minor}|${newest}"
        else
            echo "new-minor|alpha,stable,stable-v${minor}|${newest}"
        fi
        return 0
    fi

    newest_of_minor="$(fbc_template_versions "$tpl" "stable-v${minor}" | sort -V | tail -1)"
    [[ -n "$newest_of_minor" ]] ||
        fbc_die "cannot classify ${version} for $(basename "$tpl"): it is older than ${newest} and there is no channel stable-v${minor}, decide by hand"
    fbc_newer "$version" "$newest_of_minor" ||
        fbc_die "${version} is older than ${newest_of_minor}, which is already in stable-v${minor} of $(basename "$tpl")"
    echo "back-port|stable-v${minor}|${newest_of_minor}"
}

echo "release ${version}, OCP label ${label}" >&2
entries='[]'
while read -r template_name type; do
    [[ "$type" == "olm.template.basic" ]] || fbc_die "${template_name}: only olm.template.basic templates are supported"
    template="${root}/catalog-templates/${template_name}"
    [[ -f "$template" ]] || fbc_die "${template} not found"

    result="$(plan "$template")" # a separate assignment, so that a refusal in plan stops the script
    IFS='|' read -r kind channels replaces_version <<<"$result"
    replaces="$(fbc_template_package "$template").v${replaces_version}"

    entries="$(jq -c --arg t "$template_name" --arg ch "$channels" --arg r "$replaces" --arg sr "<${version}" \
        '. + [{template_name: $t, channels: ($ch | split(",")), replaces: $r, skipRange: $sr}]' <<<"$entries")"
    echo "  ${template_name}: ${kind}, channels ${channels}, replaces ${replaces}" >&2
done <<<"$templates"

content="$(jq '{catalog_templates: .}' <<<"$entries" | yq -P '.')"
if [[ "$to_stdout" == "true" ]]; then
    printf -- '---\n%s\n' "$content"
else
    printf -- '---\n%s\n' "$content" >"${bundle_dir}/release-config.yaml"
    echo "wrote ${bundle_dir}/release-config.yaml" >&2
fi
