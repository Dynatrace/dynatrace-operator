#!/usr/bin/env bash
# Helpers shared by generate_release_config.sh and check_release_config.sh.

fbc_die() {
    echo "ERROR: $*" >&2
    exit 1
}

fbc_need() {
    command -v "$1" >/dev/null 2>&1 || fbc_die "'$1' not found in PATH"
}

fbc_is_semver() {
    [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
}

# fbc_newer 1.11.2 1.11.1 is true: the first version is higher than the second.
fbc_newer() {
    [[ "$1" != "$2" && "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -1)" == "$1" ]]
}

# Bundle versions of a template (all channels, or only the given one), sorted, unique.
fbc_template_versions() { # <template> [<channel>]
    yq -o json '.' "$1" |
        jq -r --arg c "${2:-}" '.entries[] | select(.schema == "olm.channel" and ($c == "" or .name == $c)) | .entries[].name' |
        sed 's/.*\.v//' | { grep -E '^[0-9]+\.[0-9]+\.[0-9]+$' || true; } | sort -V -u
}

# The package of a template. Bundle names are <package>.v<version>, e.g. dynatrace-operator-rhmp.v1.11.2.
fbc_template_package() {
    yq '.entries[] | select(.schema == "olm.package") | .name' "$1"
}
