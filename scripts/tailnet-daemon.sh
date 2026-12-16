#!/usr/bin/env bash
# Local test daemon: the web UI on the tailnet with the OpenID Connect login (web.tailscale with auth oidc).
# The settings come from the environment, normally from .mise.local.toml through `make run-daemon`:
#   MONOBUILD_TEST_OIDC_ISSUER         issuer URL of the OpenID Connect provider
#   MONOBUILD_TEST_OIDC_CLIENT_ID      client ID that the provider generated for the app
#   MONOBUILD_TEST_OIDC_CLIENT_SECRET  client secret of the app
#   MONOBUILD_TEST_OIDC_GROUP          group in the groups claim; empty lets each user of the provider in (default monobuild)
#   MONOBUILD_TEST_TS_HOSTNAME         name of the node in the tailnet
#   MONOBUILD_TEST_TS_AUTHKEY          Tailscale auth key; only for the first start, then the state in .data is used
# The provider needs the redirect URI https://<hostname>.<tailnet>.ts.net/auth/callback.
# State, history and uploads stay in .data/tailnet-test (ignored). Ctrl+C stops the daemon.
set -euo pipefail
umask 077 # the secret files and the tailscale state are only for this user
: "${MONOBUILD_TEST_OIDC_ISSUER:?set it, for example in .mise.local.toml}"
: "${MONOBUILD_TEST_OIDC_CLIENT_ID:?set it, for example in .mise.local.toml}"
: "${MONOBUILD_TEST_OIDC_CLIENT_SECRET:?set it, for example in .mise.local.toml}"
: "${MONOBUILD_TEST_TS_HOSTNAME:?set it, for example in .mise.local.toml; there is no default}"
group=${MONOBUILD_TEST_OIDC_GROUP-monobuild}

repo=$(cd "$(dirname "$0")/.." && pwd)
dir=$repo/.data/tailnet-test
mkdir -p "$dir/tailscale"
printf '%s\n' "$MONOBUILD_TEST_OIDC_CLIENT_SECRET" >"$dir/oidc-secret"
authkey=""
if [ -n "${MONOBUILD_TEST_TS_AUTHKEY:-}" ]; then
	printf '%s\n' "$MONOBUILD_TEST_TS_AUTHKEY" >"$dir/ts-authkey"
	authkey=", \"authKeyFile\": \"$dir/ts-authkey\""
fi
sockdir=$(mktemp -d /tmp/mbtsXXXX) # short: macOS limits socket paths to 104 bytes
pid=""
cleanup() {
	if [ -n "$pid" ]; then
		kill "$pid" 2>/dev/null || true
		wait "$pid" 2>/dev/null || true
	fi
	rm -rf "$sockdir"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# the values must not contain double quotes or backslashes: they go into JSON strings as they are
cat >"$dir/daemon.json" <<Y
{
  "socket": "$sockdir/d.sock",
  "allowedRoots": ["$HOME"],
  "history": {"directory": "$dir/history"},
  "uploads": {"directory": "$dir/uploads"},
  "web": {
    "oidc": {
      "issuer": "$MONOBUILD_TEST_OIDC_ISSUER",
      "clientID": "$MONOBUILD_TEST_OIDC_CLIENT_ID",
      "clientSecretFile": "$dir/oidc-secret",
      "group": "$group"
    },
    "tailscale": {"enabled": true, "hostname": "$MONOBUILD_TEST_TS_HOSTNAME", "dir": "$dir/tailscale", "auth": "oidc"$authkey}
  }
}
Y
(cd "$repo" && go build -o "$dir/monobuild" ./cmd/monobuild && go build -o "$dir/mb-cli" ./cmd/mb-cli)
echo "socket: $sockdir/d.sock (for example: $dir/mb-cli --daemon --daemon-address $sockdir/d.sock)"
echo "web UI: https://$MONOBUILD_TEST_TS_HOSTNAME.<tailnet>.ts.net once tailscale is up; Ctrl+C stops"
# in the background, so that the traps run at once; the daemon stops cleanly on SIGTERM
"$dir/monobuild" --daemon-config "$dir/daemon.json" &
pid=$!
wait "$pid"
