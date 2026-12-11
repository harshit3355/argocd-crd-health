# argocd-crd-health

**Argo CD has health checks for about 290 custom resource kinds. Every other kind gets none: the app shows Healthy while the resource says `Ready=False`, and sync waves don't wait for it. This tool finds those kinds in your cluster and gives each of them one generic, conventions-based check.**

Argo CD judges a custom resource only if someone wrote a Lua health check for that exact kind, and new ones arrive one pull request at a time (pull requests for SigNoz and Kyverno were opened in November 2026 alone). Your in-house CRDs, and most operators', have none. A `Database` resource in sync wave 0 that is still provisioning, or has failed, does not stop wave 1, and the app reports Healthy.

```bash
argocd-crd-health scan        # every CRD in the cluster: built-in check, custom check, or none
argocd-crd-health generate | kubectl -n argocd patch configmap argocd-cm --type merge --patch-file /dev/stdin
```

`generate` writes an argocd-cm entry (`resource.customizations.health.<group>_<kind>`) only for kinds that have no built-in or custom check and whose CRD declares a status. It can also print a full ConfigMap or argo-helm values (`--format configmap|helm`), or read CRD manifests from a directory instead of a cluster (`--crds`), for GitOps repositories.

Why a tool and not one snippet: a wildcard entry (`*/*`) in argocd-cm is matched before Argo CD's built-in checks, so a blanket generic check would replace all of them, including the Deployment and Pod logic, and a `nil` return does not hand control back. The entries have to be per kind.

Tested in a real cluster ([CI summary](reports/e2e-ci.md)): kind with Argo CD v3.6.2 and a custom `Widget` kind in sync wave 0, a ConfigMap in wave 1.

- **Without a check**, the app ran wave 1 six seconds after it was created and reported Healthy while the Widget had no status at all.
- `scan` flagged `e2e.example.com/Widget` as unchecked; after `generate`'s entry was patched into argocd-cm it listed it as a custom check.
- **With the check**, a new app was Progressing and held wave 1 for 60 seconds while its Widget had no status, turned Degraded when the Widget reported `Ready=False` with reason `ProvisioningFailed`, and ran wave 1 ten seconds after `Ready=True`, ending Healthy.

Write-up on Medium: [57.9% vs 0%: Health Checks for the CRDs Argo CD Doesn't Know](https://medium.com/@harshitnagila555/57-9-vs-0-health-checks-for-the-crds-argo-cd-doesnt-know-2e2ccd165ca2)

## Results

Ground truth is Argo CD's own test suite: 1,397 objects in `resource_customizations/*/*/testdata` of Argo CD v3.6.2, each labeled with the status its hand-written check returns. Kinds are split by a SHA-256 hash of `group/kind` into a design set (663 objects, 141 kinds), used to write the generic check, and a held-out set (734 objects, 152 kinds) that was run once, after the check was frozen in commit `2e69614`.

The question is: for a kind with no check of its own, how often does the generic check say what an expert-written check would say?

| held-out set (734 objects, 152 kinds) | agrees with the hand-written check | failures hidden (expected Degraded, judged Healthy or no health) | waits hidden (expected Progressing, judged Healthy or no health) | false alarms (expected Healthy, judged Progressing or Degraded) |
|---|---:|---:|---:|---:|
| no check (Argo CD today) | 0% | 218 of 218 | 240 of 240 | 0 of 217 |
| [kstatus](https://github.com/kubernetes-sigs/cli-utils/tree/master/pkg/kstatus) (Flux's generic logic) | 16.9% | 192 | 219 | 3 |
| **this check** | **57.9%** | **87** | **57** | **27** |

So on kinds it has never seen, it surfaces 131 of 218 failures (60%, 113 of them as Degraded) and 183 of 240 waits (76%) that Argo CD shows as Healthy today. Full confusion matrices: [`reports/benchmark.md`](reports/benchmark.md).

Every one of those 734 verdicts is also checked against the real Argo CD: CI feeds each object and the generated argocd-cm entry to `argocd admin settings resource-overrides health` from the v3.6.2 release, and all 734 match.

Negative results:

- **27 false alarms out of 217 healthy objects (12.4%).** A false Progressing holds a sync wave until someone looks. That is the price of the check, and the reason it is opt-in per kind.
- **87 failures still look fine.** Some kinds report failure in bespoke fields (numeric states, nested status blocks, per-domain status lists) that no convention covers.
- **It agrees less on unseen kinds**: 65.3% on the design set, 57.9% held out.
- **Suspended and Unknown are mostly missed** (6 of 36 Suspended objects right). The check knows `spec.suspend`, `spec.paused`, `Paused` and `Suspended` conditions and phases, not each operator's own pause flag.

## How the check judges a resource

In order, first match wins:

1. `spec.suspend` or `spec.paused` true: **Suspended**.
2. No status, an empty status or an empty `conditions` list: **Progressing** (the controller has not reported yet).
3. `status.observedGeneration` behind `metadata.generation`: **Progressing**.
4. Conditions, per the [Kubernetes API conventions](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties):
   - a True condition whose type names trouble (`Stalled`, `NotReady`, `SubmissionError`, `InvalidSpec`...): **Degraded**;
   - `Ready`, `Available`, `Healthy`, `Succeeded` or `Synced`, read first: True is **Healthy** (or **Progressing** while `Reconciling` is True or the condition's `observedGeneration` is old); False is **Degraded** when its reason or message says failure (fail, error, invalid, denied, backoff...) or `severity: Error`, else **Progressing**;
   - otherwise every other condition is read as "True is good": all True is **Healthy**, any False is **Progressing** or **Degraded** as above;
   - the same rules apply to `status.parents[].conditions` and `status.ancestors[].conditions` (Gateway API routes and policies), and the worst verdict wins.
5. A `status.healthy` boolean or `status.health` string (green, yellow, red...).
6. A `status.phase` or `status.state` string (Running, Pending, Failed, Paused...).
7. `status.readyReplicas` against `status.replicas`.
8. Nothing recognisable: no health, exactly as without the check.

The design history is in the commits: v1 (46.0% on the design set) learned that `Progressing=True` usually means a finished rollout, that Argo Rollouts' `observedGeneration` is a string, and that many kinds use condition types other than `Ready`; v3, frozen, reached 65.3% on the design set.

## Install

The code is public for reading; for permission to use it, open an issue.

Download a binary from the [releases](https://github.com/harshit3355/argocd-crd-health/releases) (Linux, macOS, Windows; SHA-256 sums and SLSA build provenance), or `go install github.com/harshit3355/argocd-crd-health@latest`. It needs read access to CRDs and to the `argocd-cm` ConfigMap.

## Limits

- **Opt-in per kind, and it is a heuristic.** Read the [benchmark](#results) before turning it on for a kind whose controller matters to your sync waves; a hand-written check is better when someone can write one.
- **It sets `useOpenLibs` for each generated kind.** Argo CD runs a custom check without Lua's string library unless `resource.customizations.useOpenLibs.<group>_<kind>` is true; its own built-in checks run with it. The script itself uses only string, table and base functions.
- **Tested against Argo CD v3.6.2.** The list of built-in checks comes from that release; a newer Argo CD may cover more kinds, which `scan` will then miss.
- **A CRD without a status in its schema is skipped**, because "no status yet" would otherwise mean Progressing forever.
- **Objects being deleted** show Progressing in Argo CD whatever the check says; that is Argo CD's own behaviour.
- **The benchmark measures agreement with Argo CD's hand-written checks on the kinds that have one.** Kinds without a check may follow the conventions more or less closely than those.

## Prior art

- **Argo CD's per-kind checks** ([resource_customizations](https://github.com/argoproj/argo-cd/tree/master/resource_customizations)) and its wildcard checks for whole API groups (Crossplane, Config Connector, AWS Controllers for Kubernetes), which follow the same condition conventions within one vendor.
- **kstatus** ([kubernetes-sigs/cli-utils](https://github.com/kubernetes-sigs/cli-utils/tree/master/pkg/kstatus)), the generic status logic Flux and kpt use; it is the baseline above. It reads `Ready`, `Reconciling` and `Stalled` and the observed generation. On the held-out set it never returned Failed: of the 218 failed objects it called 96 Current, 26 InProgress, and gave no verdict for 96.
- **Flux's CEL health checks** (`healthCheckExprs`, Flux 2.5): per-kind expressions written by hand.
- **[flanksource/is-healthy](https://github.com/flanksource/is-healthy)**: a Go library with a heuristic mode for condition-based resources, used by Flanksource's own tools, not wired into Argo CD.

## License

All rights reserved; see [LICENSE](LICENSE). The benchmark reads Argo CD's test fixtures (Apache 2.0) from the Argo CD repository at the pinned commit; they are not copied into this repository.
