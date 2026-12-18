# How To Test OLM

If you want to know what is actually happening in the background before testing, go to the [What is actually happening](#what-is-actually-happening) section.

Prerequisites:

- [operator-sdk v1.36.0](https://sdk.operatorframework.io/docs/installation/)
- docker or podman
- OLM enabled cluster. Either use Openshift or install manually: https://operatorhub.io/how-to-install-an-operator

The basic flow is as follows:

- Generate bundle: `make bundle`
- Build catalog image: `make bundle/build`
- Push catalog image: `make bundle/push`
- Install the bundle: `make bundle/install`
- Run tests
- Clean up bundle: `make bundle/cleanup`

Install depends on build and push so building and deploying can be abbreviated to: `make bundle bundle/install`

The bundle generate can be configured using the following environment variables:

- `PLATFORM`: Target platform. Must be either `openshift` (default) or `kubernetes`
- `VERSION`: Version of the bundle. Does not affect the deployed operator version
- `BUNDLE_IMG`: Override for the bundle image.
- `CHANNELS`: Set bundle channels
- `DEFAULT_CHANNEL`: Set bundle default channel

Example:

```sh
make images/build/push REGISTRY=quay.io
make bundle bundle/install REGISTRY=quay.io PLATFORM=kubernetes
make bundle bundle/upgrade REGISTRY=quay.io PLATFORM=kubernetes VERSION=0.0.2
make bundle/cleanup
```

## How to test an upgrade

> [!IMPORTANT]
> When installing on Openshift, check the `replaces` field in the `ClusterServiceVersion` so that the upgrade actually happens.

1. Deploy the version you are upgrading from. (follow the steps above)
2. Run `make bundle/upgrade`
3. Look at cluster, monitor if the upgrade is successful.

## What is actually happening

> [!NOTE]
> This is only a quick and simple explanation more detailed description check the [olm-docs](https://olm.operatorframework.io/docs/tasks/creating-a-catalog/).

First lets understand each part we are creating.

- What is a `bundle`:
  - We generate this from the manifests (CRD included)
  - Can be considered as an *"OLM Release"*
  - It creates the following file structure
    - `manifests` contains the manfests that will be deployed by OLM. Most of our *normal* manifests are moved into the `ClusterServiceVersion`.
    - `metadata` contains some metadata used by OLM, not very interesting
    - `bundle.Dockerfile` is used to build the catalog container image.

```sh
  config/olm/{PLATFORM}/${VERSION}
      |
      |---- manifests/
      |
      |---- metadata/
      |
      |---- bundle.Dockerfile
```

- What is a `catalog`:
  - A container image that contains the contents of a bundle, + is labeled with the metadata of the bundle.
  - We put it in an `index` to be accessed by OLM.

- What is an `index`:
  - A container image that contains a set of `catalogs`.
  - Created/managed by the `opm` CLI tool
  - Referenced in the `CatalogSource` resources, which is used by OLM to list what can be installed and do the upgrades when possible.

## How a release reaches the OperatorHub catalogs

We publish to four catalog repos. Each one has a fork under `Dynatrace/`:

| Repo | Catalog | Format |
| --- | --- | --- |
| `k8s-operatorhub/community-operators` | operatorhub.io | bundles only, channels `alpha` and `stable` (default) |
| `redhat-openshift-ecosystem/community-operators-prod` | OpenShift community | file-based catalog (FBC) |
| `redhat-openshift-ecosystem/certified-operators` | OpenShift certified | FBC |
| `redhat-openshift-ecosystem/redhat-marketplace-operators` | Red Hat Marketplace (`dynatrace-operator-rhmp`) | FBC |

On the OpenShift catalogs, every release goes into the channels `alpha` (deprecated), `stable` (default) and `stable-v<major>.<minor>`. A back-port only goes into `stable-v<major>.<minor>` of its own minor.

### The flow

1. **Release:** publishing the GitHub release runs `update-csv-bundles.yaml`. It generates the bundles and opens the PR `csv-<minor>` against `release-<minor>`.
2. **Fork branches:** merging `csv-<minor>` runs `create-marketplaces-forks.yaml`. For each repo it:
   - branches `dynatrace-operator-<version>` off the repo's upstream `main`;
   - copies the bundle to `operators/dynatrace-operator/<version>/`;
   - on an FBC repo, writes `<version>/release-config.yaml` with `.github/scripts/release/fbc/release_config.py generate`, then checks it with `release_config.py check`;
   - pushes the branch to the fork.
3. **Upstream PRs:** open one PR per repo by hand, from the fork branch to upstream `main`. It contains only the `<version>/` folder.
4. **Red Hat's bot (FBC repos only):** after the PR is merged, the bot opens a second PR. It adds the bundle to `catalog-templates/` as `release-config.yaml` says, then re-renders `catalogs/`. It merges by itself, usually after 30 to 50 minutes. See [Red Hat's docs](https://github.com/redhat-openshift-ecosystem/operator-pipelines/blob/main/docs/users/fbc_autorelease.md).
5. **Publication:** the catalog index is rebuilt and the version shows up in OperatorHub.

Nobody edits the templates or `catalogs/` by hand after a release, and `release-config.yaml` is never written by hand.

### release-config.yaml

The generator reads the OCP label (`com.redhat.openshift.versions`) of the bundle and the `fbc.catalog_mapping` in `ci.yaml`. It writes one entry per template that serves that label, and classifies the release from the versions already in each template:

| Release | Channels | `replaces` |
| --- | --- | --- |
| main-line, e.g. 1.11.2 | `alpha`, `stable`, `stable-v1.11` | the highest version, 1.11.1 |
| first release of a new minor, e.g. 1.12.0 | `alpha`, `stable`, `stable-v1.12` (the bot creates the channel) | the last bundle of the previous minor |
| back-port, e.g. 1.10.3 while 1.11.x exists | `stable-v1.10` only | the highest version of that minor, 1.10.2 |

`skipRange` is always `<version>`, and `defaultChannel` is never set. Anything the generator cannot classify stops the workflow, and a person has to decide.

The check blocks the push if the file breaks Red Hat's `release-config-schema.json` (a copy is next to the script, update it when Red Hat changes the schema), breaks our own rules (no `merge`, no `defaultChannel` or other keys, every template once), or differs from what `generate` would write now. Both commands need `pip install -r hack/requirements.txt`. The tests are in `test_release_config.py`. Run them with `make test/python`, which the `python-test` job of `ci.yaml` also runs on every change to the scripts.

### Rules and things to know

- **Merge the upstream PRs in order.** Wait for the bot PR of one release before the next release's fork branch is made. The generator only sees versions that are already in upstream `main`, so otherwise two releases replace the same version. The bot's `opm validate` then fails on the second head, and the fix is manual.
- **Back-ports and operatorhub.io:** operatorhub.io (and any repo whose `ci.yaml` has no `fbc.enabled`) has no per-minor channels. A back-port there would replace a newer minor, so the workflow skips the push and writes a notice.
- **A new OCP catalog from Red Hat** (e.g. `v5.1`) has to be added to `catalog_names` in the `ci.yaml` mapping of each FBC repo, usually to the template of the newest catalogs. Releases after that include it by themselves.
- **Pipeline failures:** a pipeline task sometimes fails on the first run (1.11.0 in certified and marketplace). Comment `/pipeline restart operator-hosted-pipeline` on the PR.
- **operatorhub.io approval gate:** a PR opened by a person hits a workflow approval gate there. Reopen it as `dt-team-kubernetes` (1.11.0: #9417, reopened as #9428).

## Access to the Dynatrace CRDs (OLM v0 role aggregation)

OLM v0 aggregates the permissions for the CRDs of an installed operator into the namespace `admin` and `edit` roles.
The `DynaKube`, `EdgeConnect` and `PrometheusMonitoring` resources control privileged workloads (for example, the OneAgent DaemonSet) and reference Secrets,
so they must only be managed by cluster administrators.
See [CVE-2026-133354](https://access.redhat.com/kb/7151301) and the [remediation guidance](https://access.redhat.com/kb/7151302).

- The chart ships purpose-built ClusterRoles (`dynatrace-<resource>-read` and `dynatrace-<resource>-manage`) in
  [clusterrole-crd-access.yaml](../config/helm/chart/default/templates/Common/crd/clusterrole-crd-access.yaml).
  They are deliberately not labeled for aggregation. Grant them explicitly with a (Cluster)RoleBinding.
- The operator only watches and reconciles resources in its own namespace (see `createOptions` in [manager.go](../cmd/operator/manager.go)).
  Resources created in other namespaces are ignored. Keep the operator namespace inaccessible to tenants.
- The validating webhook can additionally require a **cluster-wide** permission for creating or updating these resources
  (see [access.go](../pkg/api/validation/access/access.go)). It sends a `SubjectAccessReview` without a namespace for the requester,
  so permissions that only exist in a namespace, like those OLM aggregates into `admin` and `edit`, are not enough.
  - It is always enabled when installed with OLM and can be enabled otherwise with `webhook.validatingWebhook.requireClusterAccess=true`
    (sets `DT_WEBHOOK_REQUIRE_CLUSTER_ACCESS=true` on the webhook).
  - Grant access with a `ClusterRoleBinding` to `dynatrace-<resource>-manage`. A `RoleBinding` is not sufficient.
    This also applies to GitOps tooling that manages these resources.
  - The service accounts `dynatrace-operator` and `dynatrace-crd-storage-migration` of the operator namespace are exempt.
  - Deleting is not checked. Only the creation and update of resources is validated.
  - This is a temporary measure until OLM stops aggregating the permissions of operators by default.
- For non-OLM installs on Kubernetes 1.30+ (OpenShift 4.17+), the same restriction can be enforced by the API server instead of the webhook with a
  [ValidatingAdmissionPolicy](../config/helm/chart/default/templates/Common/webhook/validatingadmissionpolicy.yaml),
  enabled with `webhook.validatingAdmissionPolicy.enabled=true`. It uses the CEL `authorizer` without a namespace, so it has the same semantics and exemptions.
  It is rejected together with `olm=true`, because OLM bundles can not contain admission policies. The webhook check is used for OLM.
