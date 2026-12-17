from itertools import zip_longest
import json
from ruamel.yaml import YAML

ONDEMAND_FILE = "./.github/workflows/e2e-tests-ondemand.yaml"


yaml = YAML()
yaml.width = 4096

# read ondemand_file file to dict and update
with open(ONDEMAND_FILE, "r") as f:
    data = yaml.load(f)

# extract matrix include to dynamically generate slack message table rows
matrix = data["jobs"]["run-matrix"]["strategy"]["matrix"]["include"]


supported_k8s = sorted(
    [
        f"{item['platform']}_{item['version']}"
        for item in matrix
        if item["platform"] == "k8s"
    ]
)
supported_ocps = sorted(
    [
        f"{item['platform']}_{item['version']}"
        for item in matrix
        if item["platform"] == "ocp"
    ]
)


table_header = [
    {
        "type": "rich_text",
        "elements": [
            {
                "type": "rich_text_section",
                "elements": [{"type": "text", "text": "environment"}],
            }
        ],
    },
    {
        "type": "rich_text",
        "elements": [
            {
                "type": "rich_text_section",
                "elements": [
                    {"type": "text", "text": "result", "style": {"bold": True}}
                ],
            }
        ],
    },
    {
        "type": "rich_text",
        "elements": [
            {
                "type": "rich_text_section",
                "elements": [
                    {"type": "emoji", "name": "istio"},
                    {"type": "text", "text": " istio", "style": {"bold": True}},
                ],
            }
        ],
    },
    {
        "type": "rich_text",
        "elements": [
            {
                "type": "rich_text_section",
                "elements": [{"type": "text", "text": "environment"}],
            }
        ],
    },
    {
        "type": "rich_text",
        "elements": [
            {
                "type": "rich_text_section",
                "elements": [
                    {"type": "text", "text": "result", "style": {"bold": True}}
                ],
            }
        ],
    },
    {
        "type": "rich_text",
        "elements": [
            {
                "type": "rich_text_section",
                "elements": [
                    {"type": "emoji", "name": "istio"},
                    {"type": "text", "text": " istio", "style": {"bold": True}},
                ],
            }
        ],
    },
]

title_section = {
    "type": "section",
    "text": {
        "type": "mrkdwn",
        "text": "E2E ondemand test results for `${{ env.TARGET_BRANCH }}` `${{ github.sha }}` "
    },
}

report_grid_section = {
    "type": "rich_text",
    "elements": [
        {
            "type": "rich_text_section",
            "elements": [
                {
                    "type": "link",
                    "text": "test report grid",
                    "url": "${{ env.TEST_REPORT_GRID_URL }}",
                }
            ],
        }
    ],
}

footer_section = {
    "type": "rich_text",
    "elements": [
        {
            "type": "rich_text_section",
            "elements": [
                {
                    "type": "link",
                    "text": "detailed logs of run #${{ github.runNumber }}",
                    "url": "https://github.com/${{ github.payload.repository.full_name }}/actions/runs/${{ github.runId }}",
                }
            ],
        }
    ],
}

base = {"blocks": []}

table_section = {"type": "table", "rows": []}

rows = [table_header]


def format_platform_version(platform_version):
    for item in matrix:
        token = item.get("token")
        tenant_phase = item.get("tenantPhase")
        pv = f"{item['platform']}_{item['version']}"
        if pv == platform_version:
            result = platform_version
            if token:
                result = f"{result} ({token} token)"
            if tenant_phase:
                result = f"{result} (phase {tenant_phase})"
            return result
    return platform_version


def env_elements(env, env_clean):
    """Environment name."""
    if env == "n/a":
        return [{"type": "text", "text": env}]
    return [{"type": "text", "text": format_platform_version(env)}]


def istio_cell(env, env_clean):
    """Istio column: "<version>", "no istio" or "n/a", as written by .github/scripts/detect-istio.sh."""
    text = "n/a" if env == "n/a" else "${{{{ env.{}_ISTIO }}}}".format(env_clean)
    return {
        "type": "rich_text",
        "elements": [{"type": "rich_text_section", "elements": [{"type": "text", "text": text}]}],
    }


# In case we have different number of supported k8s and ocp environments
for k8s_env, ocp_env in zip_longest(supported_k8s, supported_ocps):
    k8s_env = k8s_env or "n/a"
    ocp_env = ocp_env or "n/a"
    k8s_env_clean = k8s_env.replace("-", "_").replace(".", "_").upper()
    ocp_env_clean = ocp_env.replace("-", "_").replace(".", "_").upper()

    if k8s_env != "n/a":
        k8s_link_elements = [
            {
                "type": "link",
                "url": "${{{{ env.{}_RUN_ID_URL }}}}".format(k8s_env_clean),
                "text": "tests ",
            },
            {
                "type": "emoji",
                "name": "${{{{ env.{}_EMOJI }}}}".format(k8s_env_clean),
            },
        ]
    else:
        k8s_link_elements = [{"type": "text", "text": "n/a"}]

    if ocp_env != "n/a":
        ocp_link_elements = [
            {
                "type": "link",
                "url": "${{{{ env.{}_RUN_ID_URL }}}}".format(ocp_env_clean),
                "text": "tests ",
            },
            {
                "type": "emoji",
                "name": "${{{{ env.{}_EMOJI }}}}".format(ocp_env_clean),
            },
        ]
    else:
        ocp_link_elements = [{"type": "text", "text": "n/a"}]

    row = [
        {
            "type": "rich_text",
            "elements": [
                {
                    "type": "rich_text_section",
                    "elements": env_elements(k8s_env, k8s_env_clean),
                }
            ],
        },
        {
            "type": "rich_text",
            "elements": [
                {
                    "type": "rich_text_section",
                    "elements": k8s_link_elements,
                }
            ],
        },
        istio_cell(k8s_env, k8s_env_clean),
        {
            "type": "rich_text",
            "elements": [
                {
                    "type": "rich_text_section",
                    "elements": env_elements(ocp_env, ocp_env_clean),
                }
            ],
        },
        {
            "type": "rich_text",
            "elements": [
                {
                    "type": "rich_text_section",
                    "elements": ocp_link_elements,
                }
            ],
        },
        istio_cell(ocp_env, ocp_env_clean),
    ]

    rows.append(row)

table_section["rows"] = rows

base["blocks"].extend([title_section, report_grid_section, table_section, footer_section])

print(json.dumps(base, indent=2))
