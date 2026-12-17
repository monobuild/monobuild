#!/usr/bin/env bash
# End-to-end check of the daemon with the real binary: three daemons on this machine.
#   L: the Unix socket and the local web UI, without secrets.
#   R: the TLS remote listener with a build and a read token, a secrets file and a file:// artifact bucket.
#   C: a coordinator with the workers L (over the socket) and R (over TLS, with the build token in a file).
# Needs openssl, curl and jq. Ports: MONOBUILD_E2E_WEB (default 7791) and MONOBUILD_E2E_REMOTE (default 7792).
set -u
WEB_PORT=${MONOBUILD_E2E_WEB:-7791}
REMOTE_PORT=${MONOBUILD_E2E_REMOTE:-7792}
REPO=$(cd "$(dirname "$0")/.." && pwd)
S=$(mktemp -d)
SOCKDIR=$(mktemp -d /tmp/mbe2eXXXX) # short: macOS limits socket paths to 104 bytes
PIDS=()
cleanup() {
	[ ${#PIDS[@]} -gt 0 ] && kill "${PIDS[@]}" 2>/dev/null && wait "${PIDS[@]}" 2>/dev/null
	rm -rf "$S" "$SOCKDIR"
}
trap cleanup EXIT

failed=0
check() { if [ "$2" -eq 0 ]; then echo "ok   $1"; else echo "FAIL $1"; failed=1; fi; }

mkdir -p "$S/repo" "$S/L" "$S/R" "$S/C"
(cd "$REPO" && go build -o "$S/monobuild" ./cmd/monobuild && go build -o "$S/mb-cli" ./cmd/mb-cli) || exit 1
MB=$S/monobuild
CLI=$S/mb-cli
export HOME=$S/home # after go build, which needs the real module cache: the client keeps its hash cache in HOME
export XDG_CACHE_HOME=$HOME/.cache # Linux takes this before HOME
mkdir -p "$HOME"
SOCK=$SOCKDIR/l.sock
RSOCK=$SOCKDIR/r.sock
CSOCK=$SOCKDIR/c.sock
REMOTE=https://127.0.0.1:$REMOTE_PORT

openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj /CN=localhost \
	-addext "subjectAltName=DNS:localhost,IP:127.0.0.1" -keyout "$S/R/key.pem" -out "$S/R/cert.pem" 2>/dev/null || exit 1
"$MB" token builder >"$S/R/builder.txt"
"$MB" token reader >"$S/R/reader.txt"
BT=$(grep -o 'mbt_[A-Z0-9]*' "$S/R/builder.txt")
RT=$(grep -o 'mbt_[A-Z0-9]*' "$S/R/reader.txt")
BH=$(sed -n 's/.*"sha256":"\([0-9a-f]*\)".*/\1/p' "$S/R/builder.txt")
RH=$(sed -n 's/.*"sha256":"\([0-9a-f]*\)".*/\1/p' "$S/R/reader.txt")
printf 'DEPLOY_KEY=e2e-secret-value\n' >"$S/R/app.env"
chmod 600 "$S/R/app.env"

cat >"$S/L/daemon.json" <<Y
{
  "socket": "$SOCK",
  "allowedRoots": ["$S"],
  "labels": ["e2e-l"],
  "mise": {"disabled": true},
  "history": {"directory": "$S/L/history"},
  "uploads": {"directory": "$S/L/uploads"},
  "watch": {"interval": "200ms"},
  "web": {"listen": "127.0.0.1:$WEB_PORT"}
}
Y
cat >"$S/R/daemon.json" <<Y
{
  "socket": "$RSOCK",
  "allowedRoots": ["$S/R"],
  "labels": ["e2e-r"],
  "mise": {"disabled": true},
  "history": {"directory": "$S/R/history"},
  "uploads": {"directory": "$S/R/uploads"},
  "artifacts": {"bucket": "file://$S/R/bucket?create_dir=true"},
  "secrets": [{"client": "builder", "path": "$S/repo", "file": "$S/R/app.env"}],
  "remote": {
    "listen": "127.0.0.1:$REMOTE_PORT",
    "tlsCert": "$S/R/cert.pem",
    "tlsKey": "$S/R/key.pem",
    "tokens": [
      {"name": "builder", "sha256": "$BH"},
      {"name": "reader", "role": "read", "sha256": "$RH"}
    ]
  }
}
Y
printf '%s\n' "$BT" >"$S/C/r.token"
chmod 600 "$S/C/r.token"
printf 'C_KEY=e2e-coordinator-secret\n' >"$S/C/app.env"
chmod 600 "$S/C/app.env"
cat >"$S/C/daemon.json" <<Y
{
  "socket": "$CSOCK",
  "allowedRoots": ["$S"],
  "mise": {"disabled": true},
  "history": {"directory": "$S/C/history"},
  "uploads": {"directory": "$S/C/uploads"},
  "secrets": [{"path": "$S/cw", "file": "$S/C/app.env"}],
  "workers": [
    {"address": "$SOCK"},
    {"address": "$REMOTE", "ca": "$S/R/cert.pem", "tokenFile": "$S/C/r.token"}
  ]
}
Y
"$MB" --daemon-config "$S/L/daemon.json" 2>"$S/L/log" &
PIDS+=($!)
"$MB" --daemon-config "$S/R/daemon.json" 2>"$S/R/log" &
PIDS+=($!)
for _ in $(seq 50); do
	[ -S "$SOCK" ] && [ -S "$RSOCK" ] && break
	sleep 0.1
done

cat >"$S/repo/.MONOBUILD" <<'Y'
{"label": "app", "artifacts": ["dist/*"], "commands": ["mkdir -p dist", "echo built > dist/app.txt", "echo key=$DEPLOY_KEY", "echo ci=$CI", "cat ignore-link"]}
Y
echo "dist/" >"$S/repo/.gitignore"
ln -s .gitignore "$S/repo/ignore-link" # inside the workspace: uploaded as a link
ln -s /etc/hosts "$S/repo/hosts"       # outside: skipped
cd "$S/repo" || exit 1
R=(--daemon-address "$REMOTE" --daemon-ca "$S/R/cert.pem")
api() { curl -s --cacert "$S/R/cert.pem" -H "Authorization: Bearer $1" "${@:2}"; }
web() { curl -s --cacert "$S/R/cert.pem" -b "$S/jar" -c "$S/jar" "$@"; }
sockget() { curl -s --unix-socket "$1" "http://d$2"; }

MONOBUILD_CLI_DAEMON_TOKEN=$BT "$CLI" --quiet --daemon "${R[@]}" >"$S/r1.out" 2>&1
check "R: remote build succeeds" $?
grep -q 'uploading 2 files' "$S/r1.out"
check "R: both files uploaded the first time" $?
grep -qx 'key=\*\*\*' "$S/r1.out" && ! grep -rq e2e-secret-value "$S/r1.out" "$S/R/history" "$S/R/log"
check "R: secret masked in CLI, history and log" $?
grep -qx 'ci=true' "$S/r1.out"
check "R: CI=true" $?
grep -qx 'dist/' "$S/r1.out" && grep -q 'not uploaded: hosts (a link to /etc/hosts' "$S/r1.out"
check "R: link inside uploaded, link outside skipped" $?
[ ! -e "$S/repo/dist" ]
check "R: build ran in the daemon copy, the client dir has no dist" $?
MONOBUILD_CLI_DAEMON_TOKEN=$BT "$CLI" --quiet --daemon "${R[@]}" >"$S/r2.out" 2>&1 && ! grep -q uploading "$S/r2.out"
check "R: second run uploads nothing" $?
RID=$(sockget "$RSOCK" '/v1/builds?limit=1' | jq -r '.items[0].id')
[ "$(sockget "$RSOCK" "/v1/builds/$RID" | jq -r .client)" = builder ]
check "R: client name recorded" $?

"$CLI" --quiet --daemon --daemon-address "$SOCK" >"$S/l1.out" 2>&1
check "L: socket build succeeds" $?
grep -qx 'key=' "$S/l1.out"
check "L: no secret configured, DEPLOY_KEY is empty" $?
LID=$(sockget "$SOCK" '/v1/builds?limit=1' | jq -r '.items[0].id')
[ "$(curl -s -o /dev/null -w '%{http_code}' --unix-socket "$RSOCK" "http://d/v1/builds/$LID")" = 404 ]
check "histories are separate (L build unknown on R)" $?

mkdir -p "$S/w" && (cd "$S/w" && git init -q && printf '{"label": "w", "commands": ["cat v.txt"]}' >.MONOBUILD &&
	echo one >v.txt && git add . && git -c user.name=e -c user.email=e@example.com commit -qm one)
(cd "$S/w" && "$CLI" --quiet --daemon --daemon-address "$SOCK" watch scm) >"$S/w1.out" 2>&1 && grep -q 'builds each new commit' "$S/w1.out"
check "L watch: the daemon watches" $?
(cd "$S/w" && echo two >v.txt && git -c user.name=e -c user.email=e@example.com commit -qam two && echo dirty >v.txt)
WID=""
for _ in $(seq 50); do
	WID=$(sockget "$SOCK" /v1/watches | jq -r '.items[0].lastBuild // empty')
	[ -n "$WID" ] && break
	sleep 0.2
done
for _ in $(seq 50); do
	[ "$(sockget "$SOCK" "/v1/builds/$WID" | jq -r .status)" = succeeded ] && break
	sleep 0.2
done
[ "$(sockget "$SOCK" "/v1/builds/$WID" | jq -r '.workspace.type + " " + .status')" = "commit succeeded" ] &&
	sockget "$SOCK" "/v1/builds/$WID/events" | jq -r 'select(.type=="output") | .data' | grep -qx two
check "L watch: a new commit builds the committed content" $?
(cd "$S/w" && "$CLI" --daemon-address "$SOCK" watch scm stop) >/dev/null 2>&1 &&
	[ "$(sockget "$SOCK" /v1/watches | jq '.items | length')" = 0 ]
check "L watch: stop ends the watch" $?

before=$(sockget "$RSOCK" '/v1/builds?limit=1' | jq -r '.items[0].id')
(cd "$S/w" && MONOBUILD_CLI_DAEMON_TOKEN=$BT exec "$CLI" --quiet --daemon "${R[@]}" --watch-interval 200ms watch scm) >"$S/w2.out" 2>&1 &
WPID=$!
sleep 1
(cd "$S/w" && echo three >v.txt && git -c user.name=e -c user.email=e@example.com commit -qam three && echo dirty >v.txt)
for _ in $(seq 50); do grep -q 'succeeded\|failed' "$S/w2.out" && break; sleep 0.2; done
kill -INT "$WPID"; wait "$WPID"
RW=$(sockget "$RSOCK" '/v1/builds?limit=1' | jq -r '.items[0].id')
grep -q 'commit [0-9a-f]* succeeded' "$S/w2.out" && grep -qx three "$S/w2.out" && [ "$RW" != "$before" ] &&
	[ "$(sockget "$RSOCK" "/v1/builds/$RW" | jq -r '.workspace.type + " " + .workspace.path')" = "upload $S/w" ]
check "R watch: the client watches and uploads each new commit" $?

MONOBUILD_CLI_DAEMON_TOKEN=$RT "$CLI" --quiet --daemon "${R[@]}" >"$S/r3.out" 2>&1
[ $? -ne 0 ] && grep -q 'role build' "$S/r3.out"
check "R: reader cannot build (403 FORBIDDEN)" $?
MONOBUILD_CLI_DAEMON_TOKEN=$RT "$CLI" artifact get "$RID" "${R[@]}" --output "$S/got" >/dev/null 2>&1
grep -qx built "$S/got/dist/app.txt"
check "R: reader downloads the artifact" $?
[ -f "$S/R/bucket/$RID/dist/app.txt" ]
check "R: artifact is in the configured file:// bucket" $?
MONOBUILD_CLI_DAEMON_TOKEN=wrong "$CLI" artifact get "$RID" "${R[@]}" --output "$S/got2" >"$S/r4.out" 2>&1
[ $? -ne 0 ] && grep -qi token "$S/r4.out"
check "R: wrong token refused" $?
code=$(api "$BT" -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -H 'Monobuild-Client-Version: develop' \
	-d "{\"workspace\":{\"type\":\"localPath\",\"path\":\"$S/repo\"}}" "$REMOTE/v1/builds")
[ "$code" = 422 ]
check "R: localPath build over TLS refused ($code)" $?

web -o /dev/null -d "token=$RT" "$REMOTE/login"
web "$REMOTE/builds/$RID" | grep -q 'artifacts/dist/app.txt" download'
check "R web: reader logs in and sees the artifact link" $?
web -D - -o /dev/null "$REMOTE/builds/$RID/artifacts/dist/app.txt" | grep -qi 'content-disposition: attachment'
check "R web: download is an attachment" $?
web "$REMOTE/builds/$RID/output?configuration=app" | grep -q 'key=\*\*\*'
check "R web: output masked" $?
page=$(curl -s "http://127.0.0.1:$WEB_PORT/")
grep -q "$LID" <<<"$page" && ! grep -q "$RID" <<<"$page"
check "L web: local UI shows only the L build" $?
[ "$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: evil.example' "http://127.0.0.1:$WEB_PORT/")" != 200 ]
check "L web: refuses a foreign Host header" $?

# C: the coordinator. lib needs L, app needs R and gets the files of lib as artifacts, same runs where lib ran.
"$MB" --daemon-config "$S/C/daemon.json" 2>"$S/C/log" &
PIDS+=($!)
for _ in $(seq 50); do
	[ -S "$CSOCK" ] && break
	sleep 0.1
done
mkdir -p "$S/cw/lib" "$S/cw/app" "$S/cw/same" "$S/cw/none"
cat >"$S/cw/lib/.MONOBUILD" <<'Y'
{"label": "lib", "requires": ["e2e-l"], "artifacts": ["out/**"], "commands": ["mkdir -p out/x", "echo from-lib > out/x/lib.txt", "printf '#!/bin/sh\\necho tool-ran\\n' > out/x/tool.sh", "chmod +x out/x/tool.sh"]}
Y
cat >"$S/cw/app/.MONOBUILD" <<'Y'
{"label": "app", "dependencies": ["lib"], "requires": ["e2e-r"], "artifacts": ["app.txt"], "commands": ["cat ../lib/out/x/lib.txt > app.txt", "../lib/out/x/tool.sh", "echo ckey=$C_KEY"]}
Y
cat >"$S/cw/same/.MONOBUILD" <<'Y'
{"label": "same", "dependencies": ["lib"], "commands": ["test -f ../lib/out/x/lib.txt"]}
Y
printf '{"daemons": [{"address": "%s"}, {"address": "%s"}]}\n' "$SOCKDIR/none.sock" "$CSOCK" >"$S/client.json"
[ "$(sockget "$CSOCK" /v1/daemon | jq -r '(.coordinator|tostring) + " " + (.labels|tostring)')" = "true null" ]
check "C: reports coordinator and no labels" $?
"$MB" status --daemon-config "$S/C/daemon.json" 2>/dev/null | grep -q 'coordinator: the workers run the builds (2'
check "C: status names the coordinator" $?
cd "$S/cw" || exit 1
"$CLI" --quiet --daemon --client-config "$S/client.json" >"$S/c1.out" 2>&1
check "C: build over client.json succeeds (an unreachable daemon is left out)" $?
grep -q "worker $SOCK runs it" "$S/c1.out" && grep -q "worker $REMOTE runs it" "$S/c1.out"
check "C: the jobs ran on both workers" $?
grep -qx tool-ran "$S/c1.out"
check "C: an executable artifact of lib runs on the other worker" $?
grep -qx 'ckey=\*\*\*' "$S/c1.out" && ! grep -rq e2e-coordinator-secret "$S/c1.out" "$S/C/history" "$S/L/history" "$S/R/history" "$S/C/log" "$S/L/log" "$S/R/log"
check "C: secret sent to the worker, masked, in no history and no log" $?
CID=$(sockget "$CSOCK" '/v1/builds?limit=1' | jq -r '.items[0].id')
[ "$(sockget "$CSOCK" "/v1/builds/$CID" | jq -r '[.stages[].configurations[] | .label + "@" + .worker] | sort | join(" ")')" = "app@$REMOTE lib@$SOCK same@$SOCK" ]
check "C: the graph names the worker of each configuration; same follows lib" $?
[ "$(sockget "$RSOCK" '/v1/builds?limit=1' | jq -r '.items[0] | .client + " " + .limit + " " + (.skipDependencies|tostring)')" = "builder app true" ]
check "R: the job came from the coordinator token, one configuration" $?
"$CLI" artifact get "$CID" --client-config "$S/client.json" --output "$S/cgot" >/dev/null 2>&1 &&
	grep -qx from-lib "$S/cgot/app/app.txt" && grep -qx from-lib "$S/cgot/lib/out/x/lib.txt"
check "C: artifact get finds the build and its artifacts of both workers" $?
echo '{"label": "none", "requires": ["nobody"]}' >"$S/cw/none/.MONOBUILD"
"$CLI" --quiet --daemon --daemon-address "$CSOCK" >"$S/c2.out" 2>&1
[ $? -ne 0 ] && grep -q 'no host has all of the labels nobody' "$S/c2.out"
check "C: a label that no worker has is refused" $?
kill "${PIDS[0]}" && wait "${PIDS[0]}" 2>/dev/null
PIDS=("${PIDS[@]:1}") # cleanup kills the others
rm "$S/cw/none/.MONOBUILD"
"$CLI" --quiet --daemon --daemon-address "$CSOCK" >"$S/c3.out" 2>&1
[ $? -ne 0 ] && grep -q 'no host has all of the labels e2e-l' "$S/c3.out"
check "C: without worker L, lib cannot run" $?

exit $failed
