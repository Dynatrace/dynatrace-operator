#!/usr/bin/env bash
# Tests for generate_release_config.sh and check_release_config.sh.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
gen="${here}/generate_release_config.sh"
chk="${here}/check_release_config.sh"

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

passed=0
failed=0
ok() {
    passed=$((passed + 1))
    printf '  ok    %s\n' "$1"
}
nok() {
    failed=$((failed + 1))
    printf '  FAIL  %s\n' "$1"
    [[ -n "${2:-}" ]] && printf '        %s\n' "$2"
}

# --- fixtures ---------------------------------------------------------------
# A catalog repo as it looks after the FBC onboarding: v4.12.yaml is alpha only, v4.14.yaml and v4.16.yaml carry
# alpha, stable, stable-v1.10, stable-v1.11 with 1.10.0 to 1.10.2 and 1.11.0 to 1.11.1.
mk_template() { # file prefix kind
    local file="$1" prefix="$2" kind="$3"
    jq -n --arg p "$prefix" --arg kind "$kind" '
        def e($v; $r): {name: ($p + ".v" + $v)}
            + (if $r then {replaces: ($p + ".v" + $r)} else {} end)
            + {skipRange: ("<" + $v)};
        def ch($n; $es): {schema: "olm.channel", package: $p, name: $n, entries: $es};
        [e("1.10.0"; null), e("1.10.1"; "1.10.0"), e("1.10.2"; "1.10.1")] as $m10
        | [e("1.11.0"; "1.10.2"), e("1.11.1"; "1.11.0")] as $m11
        | {schema: "olm.template.basic", entries:
            (if $kind == "old" then
                [{schema: "olm.package", name: $p, defaultChannel: "alpha"}, ch("alpha"; [e("1.9.0"; null)])]
             else
                [{schema: "olm.package", name: $p, defaultChannel: "stable"},
                 ch("alpha"; $m10 + $m11), ch("stable"; $m10 + $m11),
                 ch("stable-v1.10"; $m10), ch("stable-v1.11"; $m11)]
             end)}' >"$file"
}

mk_root() { # prefix -> prints the operator root
    local prefix="$1" root
    root="$(mktemp -d "${work}/repo.XXXXXX")/operators/${prefix}"
    mkdir -p "${root}/catalog-templates"
    mk_template "${root}/catalog-templates/v4.12.yaml" "$prefix" old
    mk_template "${root}/catalog-templates/v4.14.yaml" "$prefix" full
    mk_template "${root}/catalog-templates/v4.16.yaml" "$prefix" full
    cat >"${root}/ci.yaml" <<'EOF'
---
fbc:
  enabled: true
  catalog_mapping:
    - template_name: v4.12.yaml
      catalog_names: [v4.12, v4.13]
      type: olm.template.basic
    - template_name: v4.14.yaml
      catalog_names: [v4.14, v4.15]
      type: olm.template.basic
    - template_name: v4.16.yaml
      catalog_names: [v4.16, v4.17, v4.18, v5.0]
      type: olm.template.basic
EOF
    echo "$root"
}

mk_bundle() { # root version label
    mkdir -p "$1/$2/metadata"
    printf 'annotations:\n  com.redhat.openshift.versions: %s\n' "$3" >"$1/$2/metadata/annotations.yaml"
}

norm() { # normalise YAML or JSON for comparison
    yq -o json -I0 '.' | jq -S -c .
}

# --- generator ----------------------------------------------------------------
expect_generated() { # name root version label expected-json
    local name="$1" root="$2" version="$3" label="$4" want="$5" got
    mk_bundle "$root" "$version" "$label"
    if ! got="$("$gen" "$root" "$version" --stdout 2>"${work}/err")"; then
        nok "$name" "generator failed: $(tail -1 "${work}/err")"
        return
    fi
    got="$(norm <<<"$got")"
    want="$(jq -S -c . <<<"$want")"
    if [[ "$got" == "$want" ]]; then
        ok "$name"
    else
        nok "$name" "got  $got"
        printf '        want %s\n' "$want"
    fi
}

expect_refused() { # name root version label message
    local name="$1" root="$2" version="$3" label="$4" msg="$5"
    mk_bundle "$root" "$version" "$label"
    if "$gen" "$root" "$version" --stdout >/dev/null 2>"${work}/err"; then
        nok "$name" "the generator accepted it"
    elif grep -q -F -- "$msg" "${work}/err"; then
        ok "$name"
    else
        nok "$name" "refused, but not with '${msg}': $(tail -1 "${work}/err")"
    fi
}

entry() { # prefix template channels-json replaces-version version
    jq -c -n --arg t "$2" --argjson c "$3" --arg r "${1}.v${4}" --arg sr "<${5}" \
        '{template_name: $t, channels: $c, replaces: $r, skipRange: $sr}'
}

run_generator_tests() {
    local prefix="$1" root main='["alpha","stable","stable-v1.11"]'
    echo "generator (package ${prefix})"

    root="$(mk_root "$prefix")"
    expect_generated "main-line 1.11.2, label v4.14: both templates from 4.14 on, not v4.12" "$root" 1.11.2 v4.14 \
        "{\"catalog_templates\": [$(entry "$prefix" v4.14.yaml "$main" 1.11.1 1.11.2), $(entry "$prefix" v4.16.yaml "$main" 1.11.1 1.11.2)]}"

    root="$(mk_root "$prefix")"
    expect_generated "back-port 1.10.3: stable-v1.10 only, replaces the highest 1.10.x" "$root" 1.10.3 v4.14 \
        "{\"catalog_templates\": [$(entry "$prefix" v4.14.yaml '["stable-v1.10"]' 1.10.2 1.10.3), $(entry "$prefix" v4.16.yaml '["stable-v1.10"]' 1.10.2 1.10.3)]}"

    root="$(mk_root "$prefix")"
    expect_generated "first release of a new minor 1.12.0: three channels, bridge to 1.11.1" "$root" 1.12.0 v4.14 \
        "{\"catalog_templates\": [$(entry "$prefix" v4.14.yaml '["alpha","stable","stable-v1.12"]' 1.11.1 1.12.0), $(entry "$prefix" v4.16.yaml '["alpha","stable","stable-v1.12"]' 1.11.1 1.12.0)]}"

    root="$(mk_root "$prefix")"
    expect_generated "label v4.16 (what main builds from now on): only the template of 4.16 and later" "$root" 1.12.0 v4.16 \
        "{\"catalog_templates\": [$(entry "$prefix" v4.16.yaml '["alpha","stable","stable-v1.12"]' 1.11.1 1.12.0)]}"

    root="$(mk_root "$prefix")"
    expect_generated "label v4.15: v4.14.yaml still serves catalog 4.15, so it is included" "$root" 1.11.2 v4.15 \
        "{\"catalog_templates\": [$(entry "$prefix" v4.14.yaml "$main" 1.11.1 1.11.2), $(entry "$prefix" v4.16.yaml "$main" 1.11.1 1.11.2)]}"

    root="$(mk_root "$prefix")"
    expect_refused "refuses a version that is already in the template" "$root" 1.11.1 v4.14 "already in"
    root="$(mk_root "$prefix")"
    expect_refused "refuses a back-port to a minor without a channel (1.9.5)" "$root" 1.9.5 v4.14 "cannot classify"
    root="$(mk_root "$prefix")"
    expect_refused "refuses a version older than the newest in its own minor" "$root" 1.10.1 v4.14 "already in"
    root="$(mk_root "$prefix")"
    expect_refused "refuses an unsupported label" "$root" 1.11.2 v4.x "unsupported OCP label"
    root="$(mk_root "$prefix")"
    expect_refused "refuses a label no template serves" "$root" 1.11.2 v6.1 "no template"

    root="$(mk_root "$prefix")"
    mkdir -p "${root}/1.11.2/metadata"
    echo 'annotations: {}' >"${root}/1.11.2/metadata/annotations.yaml"
    if "$gen" "$root" 1.11.2 --stdout >/dev/null 2>"${work}/err" || ! grep -q "no com.redhat.openshift.versions" "${work}/err"; then
        nok "refuses a bundle without the OCP label"
    else
        ok "refuses a bundle without the OCP label"
    fi

    root="$(mk_root "$prefix")"
    mk_bundle "$root" 1.11.2 v4.14
    "$gen" "$root" 1.11.2 >/dev/null 2>&1
    if [[ -f "${root}/1.11.2/release-config.yaml" ]] && head -1 "${root}/1.11.2/release-config.yaml" | grep -q '^---$'; then
        ok "writes release-config.yaml next to the bundle"
    else
        nok "writes release-config.yaml next to the bundle"
    fi

    root="$(mk_root "$prefix")"
    mk_bundle "$root" 1.11.2 v4.14
    if "$gen" "$root" 1.11.2 --stdout 2>/dev/null | yq -o json '.' | jq -e 'tostring | test("defaultChannel") | not' >/dev/null; then
        ok "never writes defaultChannel"
    else
        nok "never writes defaultChannel"
    fi
}

# --- checker ------------------------------------------------------------------
expect_check_ok() { # name root version
    if "$chk" "$2" "$3" >/dev/null 2>"${work}/err"; then ok "$1"; else nok "$1" "$(head -3 "${work}/err" | tr '\n' ' ')"; fi
}

# Generates the file for version/label, applies a yq mutation, and expects the checker to block it.
expect_blocked() { # name prefix version label yq-mutation message
    local name="$1" prefix="$2" version="$3" label="$4" mutation="$5" msg="$6" root
    root="$(mk_root "$prefix")"
    mk_bundle "$root" "$version" "$label"
    "$gen" "$root" "$version" >/dev/null 2>&1 || {
        nok "$name" "could not generate the base file"
        return
    }
    PREFIX="$prefix" yq -i "$mutation" "${root}/${version}/release-config.yaml"
    if "$chk" "$root" "$version" >/dev/null 2>"${work}/err"; then
        nok "$name" "the checker accepted a wrong file"
    elif grep -q -F -- "$msg" "${work}/err"; then
        ok "$name"
    else
        nok "$name" "blocked, but not with '${msg}': $(head -3 "${work}/err" | tr '\n' ' ')"
    fi
}

run_checker_tests() {
    local prefix="$1" root v
    echo "checker (package ${prefix})"

    for spec in "1.11.2:v4.14:main-line" "1.10.3:v4.14:back-port" "1.12.0:v4.14:new minor" "1.12.0:v4.16:new minor, label v4.16"; do
        IFS=: read -r v label kind <<<"$spec"
        root="$(mk_root "$prefix")"
        mk_bundle "$root" "$v" "$label"
        "$gen" "$root" "$v" >/dev/null 2>&1
        expect_check_ok "accepts what the generator wrote: ${kind} ${v}" "$root" "$v"
    done

    expect_blocked "blocks an unknown channel name" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].channels = ["alpha","stable","stable-v1.13"]' "are not allowed"
    expect_blocked "blocks a missing replaces" "$prefix" 1.11.2 v4.14 \
        'del(.catalog_templates[].replaces)' "replaces is missing"
    expect_blocked "blocks defaultChannel" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].defaultChannel = "stable"' "defaultChannel must not be set"
    expect_blocked "blocks a wrong bridge (new minor replaces an old 1.10, not the last bundle)" "$prefix" 1.12.0 v4.14 \
        '.catalog_templates[0].replaces = strenv(PREFIX) + ".v1.10.2"' "the bridge into 1.12"
    expect_blocked "blocks a back-port in stable and alpha" "$prefix" 1.10.3 v4.14 \
        '.catalog_templates[0].channels = ["alpha","stable","stable-v1.10"]' "is a back-port and must only go to stable-v1.10"
    expect_blocked "blocks a back-port that replaces a newer minor" "$prefix" 1.10.3 v4.14 \
        '.catalog_templates[0].replaces = strenv(PREFIX) + ".v1.11.1"' "(the newest version of 1.10)"
    expect_blocked "blocks main-line that does not replace the highest version" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].replaces = strenv(PREFIX) + ".v1.11.0"' "(the newest version)"
    expect_blocked "blocks a wrong skipRange" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].skipRange = "<1.12.0"' "skipRange is '<1.12.0'"
    expect_blocked "blocks a missing skipRange" "$prefix" 1.11.2 v4.14 \
        'del(.catalog_templates[0].skipRange)' "skipRange is ''"
    expect_blocked "blocks a replaces that is not a bundle of the template" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].replaces = strenv(PREFIX) + ".v1.11.7"' "replaces must be"
    expect_blocked "blocks a template that does not exist" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[1].template_name = "v4.99.yaml"' "does not exist"
    expect_blocked "blocks a template that is listed twice" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[1].template_name = "v4.14.yaml"' "listed more than once"
    expect_blocked "blocks an unexpected key (skips)" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].skips = ["x"]' "unexpected key"
    # structure and types (Red Hat's release-config-schema.json)
    expect_blocked "schema: channels as a string" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].channels = "stable"' "channels is required and must be a list"
    expect_blocked "schema: empty channels" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].channels = []' "channels is required and must be a list"
    expect_blocked "schema: duplicate channels" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].channels = ["stable","stable"]' "unique strings"
    expect_blocked "schema: missing channels" "$prefix" 1.11.2 v4.14 \
        'del(.catalog_templates[0].channels)' "channels is required"
    expect_blocked "schema: replaces is a number" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].replaces = 5' "replaces must be a string"
    expect_blocked "schema: skipRange is a list" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].skipRange = ["<1.11.2"]' "skipRange must be a string"
    expect_blocked "schema: template_name missing" "$prefix" 1.11.2 v4.14 \
        'del(.catalog_templates[0].template_name)' "template_name is required"
    expect_blocked "blocks merge (a release PR must be reviewed)" "$prefix" 1.11.2 v4.14 \
        '.merge = true' "merge must not be set"
    expect_blocked "schema: unknown top-level key" "$prefix" 1.11.2 v4.14 \
        '.foo = 1' "unexpected top-level key"
    expect_blocked "schema: catalog_templates is empty" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates = []' "must not be empty"
    expect_blocked "schema: catalog_templates is not a list" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates = {"a":1}' "must be a list"
    expect_blocked "blocks stable without alpha" "$prefix" 1.11.2 v4.14 \
        '.catalog_templates[0].channels = ["stable","stable-v1.11"]' "are not allowed"
    expect_blocked "blocks a back-port that is marked as the newest" "$prefix" 1.12.0 v4.14 \
        '.catalog_templates[0].channels = ["stable-v1.12"]' "is the newest version, so it is not a back-port"

    root="$(mk_root "$prefix")"
    mk_bundle "$root" 1.11.1 v4.14
    jq -n --arg r "${prefix}.v1.11.0" '{catalog_templates: [
        {template_name: "v4.14.yaml", channels: ["alpha","stable","stable-v1.11"], replaces: $r, skipRange: "<1.11.1"},
        {template_name: "v4.16.yaml", channels: ["alpha","stable","stable-v1.11"], replaces: $r, skipRange: "<1.11.1"}]}' >"${root}/1.11.1/release-config.yaml"
    if "$chk" "$root" 1.11.1 >/dev/null 2>"${work}/err"; then
        nok "blocks a version that is already in the template" "accepted"
    elif grep -q "already in the template" "${work}/err"; then
        ok "blocks a version that is already in the template"
    else
        nok "blocks a version that is already in the template" "$(head -2 "${work}/err" | tr '\n' ' ')"
    fi

    root="$(mk_root "$prefix")"
    mk_bundle "$root" 1.11.2 v4.14
    echo "catalog_templates: [" >"${root}/1.11.2/release-config.yaml"
    if "$chk" "$root" 1.11.2 >/dev/null 2>"${work}/err"; then
        nok "blocks a file that is not valid YAML" "accepted"
    else
        ok "blocks a file that is not valid YAML"
    fi
}

command -v jq >/dev/null || {
    echo "jq not found" >&2
    exit 2
}
command -v yq >/dev/null || {
    echo "yq not found" >&2
    exit 2
}

for prefix in dynatrace-operator dynatrace-operator-rhmp; do
    run_generator_tests "$prefix"
    run_checker_tests "$prefix"
done

echo
echo "${passed} passed, ${failed} failed"
[[ "$failed" -eq 0 ]]
