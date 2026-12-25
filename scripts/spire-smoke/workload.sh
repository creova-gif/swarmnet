#!/bin/sh
# Runs inside the workload container (shares the spire-agent PID namespace
# so the unix workload attestor can see these processes). Exercises the
# full negotiate->settle loop over SPIRE-issued SVIDs — no dev CA involved.
set -e
SOCK=/run/spire/sockets/agent.sock
DAEMON=127.0.0.1:9601

/app/swarmnetd -spire-socket "$SOCK" -addr "$DAEMON" -trust-domain smoke.test \
  -audit /tmp/audit.log >/tmp/daemon.log 2>&1 &
sleep 2

/app/agent-a0 -spire-socket "$SOCK" -addr "$DAEMON" -op register -agent agent-a0 -key /tmp/a0.key
/app/agent-b0 -spire-socket "$SOCK" -addr "$DAEMON" -op register -agent agent-b0 -key /tmp/b0.key

/app/agent-a0 -spire-socket "$SOCK" -addr "$DAEMON" -agent agent-a0 -key /tmp/a0.key \
  -op neg-open -neg deal-1 -counter agent-b0 -capability bid
/app/agent-a0 -spire-socket "$SOCK" -addr "$DAEMON" -agent agent-a0 -key /tmp/a0.key \
  -op neg-offer -neg deal-1 -round 0 -price 100
/app/agent-b0 -spire-socket "$SOCK" -addr "$DAEMON" -agent agent-b0 -key /tmp/b0.key \
  -op neg-offer -neg deal-1 -round 1 -price 85 -terms "net-30"
/app/agent-a0 -spire-socket "$SOCK" -addr "$DAEMON" -agent agent-a0 -key /tmp/a0.key \
  -op neg-accept -neg deal-1
/app/agent-a0 -spire-socket "$SOCK" -addr "$DAEMON" -agent agent-a0 -key /tmp/a0.key \
  -op neg-settle -neg deal-1
/app/agent-b0 -spire-socket "$SOCK" -addr "$DAEMON" -agent agent-b0 -key /tmp/b0.key \
  -op neg-settle -neg deal-1

echo "=== status ==="
/app/agent-a0 -spire-socket "$SOCK" -addr "$DAEMON" -agent agent-a0 -key /tmp/a0.key -op status
echo "=== daemon log ==="
cat /tmp/daemon.log
