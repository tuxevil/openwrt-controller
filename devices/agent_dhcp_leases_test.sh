#!/bin/sh

set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
TEST_ROOT=$(mktemp -d "${TMPDIR:-/tmp}/agent-dhcp-leases.XXXXXX")
trap 'rm -rf "$TEST_ROOT"' EXIT HUP INT TERM

# 1. dnsmasq /tmp/dhcp.leases with normal hostname, wildcard *, and quote injection attempt
cat > "$TEST_ROOT/dhcp.leases" <<'EOF'
1796150000 58:96:1d:94:84:5a 10.128.128.144 xps13 01:58:96:1d:94:84:5a
1796150123 aa:bb:cc:dd:ee:ff 10.128.128.200 * *
badts 11:22:33:44:55:66 10.128.128.201 host"quoted\name *
EOF

out=$(DHCP_LEASES_FILE="$TEST_ROOT/dhcp.leases" \
    NERVE_CONFIG_FILE="$TEST_ROOT/agent.conf" DEVICE_ID_FILE="$TEST_ROOT/device-id" \
    sh "$SCRIPT_DIR/agent.sh" --self-test-dhcp-leases)

python3 - "$out" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
leases = data["leases"]
assert len(leases) == 3, leases
assert leases[0] == {"expires": 1796150000, "mac": "58:96:1d:94:84:5a", "ip": "10.128.128.144", "hostname": "xps13"}, leases[0]
assert leases[1] == {"expires": 1796150123, "mac": "aa:bb:cc:dd:ee:ff", "ip": "10.128.128.200", "hostname": ""}, leases[1]
assert leases[2] == {"expires": 0, "mac": "11:22:33:44:55:66", "ip": "10.128.128.201", "hostname": 'host"quoted\\name'}, leases[2]
PY

# 2. Missing leases file with empty/failing ubus returns valid empty JSON
empty_out=$(DHCP_LEASES_FILE="$TEST_ROOT/nonexistent.leases" \
    NERVE_CONFIG_FILE="$TEST_ROOT/agent.conf" DEVICE_ID_FILE="$TEST_ROOT/device-id" \
    sh "$SCRIPT_DIR/agent.sh" --self-test-dhcp-leases)

python3 - "$empty_out" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
assert data == {"leases": []}, data
PY

echo "agent dhcp leases collection test passed"
