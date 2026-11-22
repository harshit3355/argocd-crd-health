#!/usr/bin/env bash
# End-to-end test on a throwaway kind cluster with the real Argo CD v3.6.2.
# Each app has a Widget (a custom resource Argo CD has no check for) in sync
# wave 0 and a ConfigMap in wave 1.
#   1. Without a check, app "plain" is Healthy and runs wave 1 at once,
#      although the Widget has no status.
#   2. scan reports the Widget as unchecked; generate's entry goes into argocd-cm.
#   3. With the check, app "checked" is Progressing and holds wave 1 while its
#      Widget has no status, turns Degraded when Ready=False with a failure
#      reason, and turns Healthy and runs wave 1 when Ready=True.
# Needs docker, kind, kubectl and go. KEEP_CLUSTER=1 keeps the cluster.
set -euo pipefail
cd "$(dirname "$0")/.."

CLUSTER=${CLUSTER:-crd-health-e2e}
OUT=${OUT:-reports/e2e}
ARGOCD=v3.6.2
work=$(mktemp -d)
mkdir -p "$OUT"
log() { printf '[%s] %s\n' "$(date -u +%H:%M:%S)" "$*" | tee -a "$OUT/log.txt"; }
fail() { log "FAIL: $*"; exit 1; }
cleanup() {
    local rc=$?
    if ((rc != 0)) && kubectl cluster-info >/dev/null 2>&1; then
        log "diagnostics (exit $rc)"
        kubectl -n argocd get applications -o yaml | grep -A12 -E "^  status:|operationState:" | head -80 || true
        kubectl -n argocd logs statefulset/argocd-application-controller --tail 30 || true
        kubectl -n default get widgets,configmaps || true
        kubectl -n git get pods -o wide || true
        kubectl -n git logs deploy/git-server --tail 30 || true
        kubectl -n argocd get pods || true
        kubectl -n argocd get events --field-selector type=Warning | tail -15 || true
    fi
    [[ ${KEEP_CLUSTER:-0} == 1 ]] || kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
    rm -rf "$work"
}
trap cleanup EXIT

log "building the CLI and the git server image"
CGO_ENABLED=0 go build -trimpath -o "$work/argocd-crd-health" .
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$work/gitserver" ./e2e/gitserver
cp -r e2e/repo "$work/repo"
docker build -q -t gitserver:e2e -f - "$work" <<'DOCKERFILE'
FROM alpine:3.22
RUN apk add --no-cache git git-daemon  # git-daemon ships git-http-backend
COPY gitserver /gitserver
COPY repo /repo-src
USER 65532
ENTRYPOINT ["/gitserver"]
DOCKERFILE
curl -sSfL -o "$work/install.yaml" "https://raw.githubusercontent.com/argoproj/argo-cd/$ARGOCD/manifests/install.yaml"

log "creating kind cluster $CLUSTER"
kind create cluster --name "$CLUSTER" --wait 180s
kind load docker-image --name "$CLUSTER" gitserver:e2e
# Preload images from the host: registry access from inside kind fails on
# some WSL setups. If loading fails, the node pulls them itself.
# Multi-platform images don't load with plain kind load on Docker's containerd
# image store, so only the node's platform is saved and loaded as an archive.
# pull <image>: retries, then Docker Hub for ECR Public's mirror of official
# images (public.ecr.aws rate-limits anonymous pulls from CI runners).
pull() {
    local img=$1 alt i
    for i in 1 2 3; do
        docker pull -q --platform linux/amd64 "$img" >/dev/null 2>&1 && return 0
        sleep $((i * 10))
    done
    alt=${img#public.ecr.aws/docker/library/}
    [[ $alt != "$img" ]] && docker pull -q --platform linux/amd64 "docker.io/library/$alt" >/dev/null 2>&1 &&
        docker tag "docker.io/library/$alt" "$img"
}
for img in $(grep -oE 'image: [^ ]+' "$work/install.yaml" | awk '{print $2}' | sort -u); do
    if pull "$img" &&
        docker save --platform linux/amd64 -o "$work/image.tar" "$img" &&
        kind load image-archive --name "$CLUSTER" "$work/image.tar" >/dev/null 2>&1; then
        log "preloaded $img"
    else
        log "could not preload $img; the node will pull it"
    fi
done

log "installing Argo CD $ARGOCD, the Widget CRD and the git server"
kubectl create namespace argocd
kubectl apply --server-side -n argocd -f "$work/install.yaml" >/dev/null
kubectl apply -f e2e/manifests/crd.yaml -f e2e/manifests/gitserver.yaml
# kubectl wait errors instead of waiting while the new CRD has no conditions yet.
for _ in $(seq 30); do
    [[ $(kubectl get crd widgets.e2e.example.com -o jsonpath='{.status.conditions[?(@.type=="Established")].status}') == True ]] && break
    sleep 2
done
for d in argocd-repo-server argocd-redis argocd-server; do kubectl -n argocd rollout status "deploy/$d" --timeout 600s; done
kubectl -n argocd rollout status statefulset/argocd-application-controller --timeout 600s
kubectl -n git rollout status deploy/git-server --timeout 300s

app() { sed "s/APP/$1/g" e2e/manifests/app.yaml.tmpl | kubectl apply -f - >/dev/null; }
health() { kubectl -n argocd get application "$1" -o jsonpath='{.status.health.status}'; }
exists() { kubectl -n default get configmap "$1" >/dev/null 2>&1; }
is_health() { [[ $(health "$1") == "$2" ]]; }
# wait_until <seconds> <description> <command...>
wait_until() {
    local deadline=$((SECONDS + $1)) what=$2
    shift 2
    while ((SECONDS < deadline)); do
        if "$@"; then log "ok: $what"; return 0; fi
        sleep 5
    done
    fail "timed out: $what"
}

log "case 1: no health check for Widget"
t0=$SECONDS
app plain
wait_until 300 "wave 1 of plain ran" exists after-db-plain
plainWave=$((SECONDS - t0))
[[ -z $(kubectl -n default get widget db-plain -o jsonpath='{.status}') ]] || fail "the plain Widget has a status"
wait_until 120 "plain is Healthy while its Widget has no status" is_health plain Healthy

log "case 2: scan and generate"
"$work/argocd-crd-health" scan | tee "$OUT/scan-before.txt"
grep -qE '^e2e.example.com/Widget +none: generate adds' "$OUT/scan-before.txt" || fail "scan did not flag Widget"
"$work/argocd-crd-health" generate --format patch > "$work/patch.yaml"
kubectl -n argocd patch configmap argocd-cm --type merge --patch-file "$work/patch.yaml"
"$work/argocd-crd-health" scan > "$OUT/scan-after.txt"
grep -qE '^e2e.example.com/Widget +custom check in argocd-cm' "$OUT/scan-after.txt" || fail "scan does not see the new entry"
kubectl -n argocd rollout restart statefulset/argocd-application-controller
kubectl -n argocd rollout status statefulset/argocd-application-controller --timeout 300s

log "case 3: with the generic check"
wait_until 180 "plain is now Progressing (its Widget still has no status)" is_health plain Progressing
app checked
wait_until 180 "checked is Progressing" is_health checked Progressing
sleep 60
exists after-db-checked && fail "wave 1 of checked ran before its Widget was healthy"
log "ok: wave 1 of checked held for 60 s while the Widget had no status"
kubectl -n default patch widget db-checked --subresource=status --type merge \
    -p '{"status":{"conditions":[{"type":"Ready","status":"False","reason":"ProvisioningFailed","message":"bucket quota exceeded"}]}}'
wait_until 180 "checked is Degraded after Ready=False ProvisioningFailed" is_health checked Degraded
exists after-db-checked && fail "wave 1 of checked ran while its Widget was Degraded"
kubectl -n default patch widget db-checked --subresource=status --type merge \
    -p '{"status":{"conditions":[{"type":"Ready","status":"True","reason":"Provisioned","message":"ready"}]}}'
t1=$SECONDS
wait_until 300 "wave 1 of checked ran after Ready=True" exists after-db-checked
checkedWave=$((SECONDS - t1))
wait_until 180 "checked is Healthy" is_health checked Healthy

{
    echo "# End-to-end result"
    echo
    echo "kind cluster, Argo CD $ARGOCD, a Widget CRD with no built-in health check and no controller (the test writes its status). Each app: Widget in sync wave 0, ConfigMap in wave 1. Generated by \`e2e/run.sh\`."
    echo
    echo "| Case | Result |"
    echo "|---|---|"
    echo "| 1. no check | app \"plain\" ran wave 1 ${plainWave} s after creation and was Healthy while its Widget had no status at all |"
    echo "| 2. scan, generate | scan listed e2e.example.com/Widget as unchecked; after the generated entry was patched into argocd-cm it listed it as a custom check |"
    echo "| 3. generic check | \"plain\" turned Progressing; \"checked\" was Progressing and held wave 1 for 60 s, turned Degraded on Ready=False (ProvisioningFailed), and ran wave 1 ${checkedWave} s after Ready=True, ending Healthy |"
} > "$OUT/summary.md"
cat "$OUT/summary.md"
log "PASS"
