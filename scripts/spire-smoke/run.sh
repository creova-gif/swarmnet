#!/usr/bin/env bash
# Live SPIRE smoke: spire-server + spire-agent (Docker) + swarmnetd/agent
# over the real workload API — closes the ADR 0012 manual-verification
# remainder. Requires docker; touches nothing outside sw-spire-* resources.
set -euo pipefail

SPIRE_TAG="${SPIRE_TAG:-1.16.1}"
NET=sw-spire-net
VOL=sw-spire-sock
DIR="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$DIR/../.." && pwd)"
WORK=/tmp/sw-spire-smoke

cleanup() {
  docker rm -f sw-spire-server sw-spire-agent >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  docker volume rm "$VOL" >/dev/null 2>&1 || true
}
trap cleanup EXIT
cleanup
mkdir -p "$WORK/bin"

echo ">> building linux binaries"
ARCH=$(go env GOARCH)
(cd "$ROOT" && \
  GOOS=linux GOARCH=$ARCH go build -o "$WORK/bin/swarmnetd" ./cmd/swarmnetd && \
  GOOS=linux GOARCH=$ARCH go build -o "$WORK/bin/agent" ./cmd/agent)
# unix:path attestation needs a distinct executable path per SVID
cp "$WORK/bin/agent" "$WORK/bin/agent-a0"
cp "$WORK/bin/agent" "$WORK/bin/agent-b0"

echo ">> pulling spire $SPIRE_TAG"
docker pull -q "ghcr.io/spiffe/spire-server:$SPIRE_TAG" >/dev/null
docker pull -q "ghcr.io/spiffe/spire-agent:$SPIRE_TAG" >/dev/null
docker pull -q debian:bookworm-slim >/dev/null

docker network create "$NET" >/dev/null
docker volume create "$VOL" >/dev/null

echo ">> starting spire-server"
docker run -d --name sw-spire-server --network "$NET" \
  -v "$DIR/server.conf:/opt/spire/conf/server/server.conf:ro" \
  "ghcr.io/spiffe/spire-server:$SPIRE_TAG" >/dev/null

for i in $(seq 1 30); do
  docker exec sw-spire-server /opt/spire/bin/spire-server healthcheck >/dev/null 2>&1 && break
  [ "$i" = 30 ] && { echo "spire-server never became healthy"; docker logs sw-spire-server; exit 1; }
  sleep 1
done

docker exec sw-spire-server /opt/spire/bin/spire-server bundle show -format pem > "$WORK/bootstrap.crt"
TOKEN_JSON=$(docker exec sw-spire-server /opt/spire/bin/spire-server token generate -spiffeID spiffe://smoke.test/agent -output json)
TOKEN=$(echo "$TOKEN_JSON" | sed -n 's/.*"value"[":]*"\([^"]*\)".*/\1/p')
[ -n "$TOKEN" ] || { echo "no join token: $TOKEN_JSON"; exit 1; }
sed "s|JOIN_TOKEN|$TOKEN|" "$DIR/agent.conf" > "$WORK/agent.conf"

echo ">> starting spire-agent"
docker run -d --name sw-spire-agent --network "$NET" --user 0:0 \
  -v "$VOL:/run/spire/sockets" \
  -v "$WORK/agent.conf:/opt/spire/conf/agent/agent.conf:ro" \
  -v "$WORK/bootstrap.crt:/opt/spire/conf/agent/bootstrap.crt:ro" \
  "ghcr.io/spiffe/spire-agent:$SPIRE_TAG" >/dev/null

for i in $(seq 1 30); do
  docker exec sw-spire-agent /opt/spire/bin/spire-agent healthcheck -socketPath /run/spire/sockets/agent.sock >/dev/null 2>&1 && break
  [ "$i" = 30 ] && { echo "spire-agent never became healthy"; docker logs sw-spire-agent; exit 1; }
  sleep 1
done

echo ">> registering workload entries"
docker exec sw-spire-server /opt/spire/bin/spire-server entry create \
  -parentID spiffe://smoke.test/agent -spiffeID spiffe://smoke.test/coord \
  -selector unix:path:/app/swarmnetd >/dev/null
docker exec sw-spire-server /opt/spire/bin/spire-server entry create \
  -parentID spiffe://smoke.test/agent -spiffeID spiffe://smoke.test/agent-a0 \
  -selector unix:path:/app/agent-a0 >/dev/null
docker exec sw-spire-server /opt/spire/bin/spire-server entry create \
  -parentID spiffe://smoke.test/agent -spiffeID spiffe://smoke.test/agent-b0 \
  -selector unix:path:/app/agent-b0 >/dev/null

echo ">> running workload smoke"
# The workload container shares the agent's PID namespace so the unix
# attestor can resolve /proc/<pid>/exe to the binary path selectors.
OUT=$(docker run --rm --network "$NET" --pid=container:sw-spire-agent \
  -v "$VOL:/run/spire/sockets" \
  -v "$WORK/bin:/app:ro" \
  -v "$DIR/workload.sh:/workload.sh:ro" \
  debian:bookworm-slim sh /workload.sh 2>&1) || {
    echo "$OUT"
    echo "=== spire-agent log ==="; docker logs sw-spire-agent 2>&1 | tail -20
    echo "=== spire-server log ==="; docker logs sw-spire-server 2>&1 | tail -20
    exit 1
  }
echo "$OUT"

echo "$OUT" | grep -q '"state":"settled"' || { echo "SMOKE FAIL: negotiation never reached settled"; exit 1; }
echo "SMOKE PASS: negotiate->agree->settle over live SPIRE-issued SVIDs"
