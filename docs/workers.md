# Builds on several machines: a coordinator and workers

This guide splits one build across several machines. For example, the Go parts of a repository build on a Linux server, and the iOS app builds on a Mac.

- The **coordinator** is a daemon with a `workers` section. Clients send their builds to it, as to any daemon. It runs no build commands itself.
- A **worker** is a normal daemon. The coordinator sends it one configuration at a time, with the files that the configuration needs.
- The coordinator keeps the history, the artifacts and the web UI of all builds.

The example in this guide has three machines:

| Machine | Role | Address |
|---|---|---|
| `build.example.com` | coordinator, Linux | `https://build.example.com:7780` |
| `linux-1.example.com` | worker, Linux | `https://linux-1.example.com:7780` |
| `mac-1.example.com` | worker, macOS with Xcode | `https://mac-1.example.com:7780` |

How the coordinator chooses a worker, and what it sends, is in the [README](../README.md#workers).

## What you need

- The same major version of `monobuild` and `mb-cli` on all machines.
- Network access from the coordinator to port `7780/tcp` of each worker. The workers do not connect to the coordinator.
- On each worker, the tools of the configurations that it runs (compilers, Xcode, mise, ...).

## 1. Mark what each configuration needs

Give each configuration the labels that it needs in `requires`, and put the files that its dependents use into `artifacts`. On another worker, a dependent gets only these files:

`lib/.MONOBUILD`:

```json
{"label": "lib", "requires": ["os:linux"], "artifacts": ["out/**"], "commands": ["make lib"]}
```

`ios/.MONOBUILD`:

```json
{"label": "ios", "dependencies": ["lib"], "requires": ["xcode"], "artifacts": ["build/*.ipa"], "commands": ["make ios"]}
```

`ios` runs on the Mac and finds `lib/out/...` there, because the coordinator sends the artifacts of `lib` with the job. If `lib` made a file that is not in `artifacts`, `ios` does not get it. Such an error shows only when the two configurations run on different workers.

## 2. Set up the Linux worker

Follow [linux-server.md](linux-server.md) on `linux-1.example.com`, steps 1 to 7, with these changes:

- Step 4: create the token for the coordinator, with the role `build`:

  ```sh
  monobuild token coordinator
  ```

  Keep the token (`mbt_...`) for step 5 of this guide, and put the entry into `remote.tokens`.
- Step 5: add the labels of the machine to `daemon.json`, for example `"labels": ["docker"]`. The labels `os:linux` and `arch:<GOARCH>` are always there.

A worker does not need a web UI. Its history shows the jobs of the coordinator, each one with one configuration.

## 3. Set up the Mac worker

On `mac-1.example.com`, install the binary as in [macos-local.md](macos-local.md), step 1. Then create a certificate and the token:

```sh
cd ~/Library/Application\ Support/monobuild
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 825 \
  -subj /CN=mac-1.example.com -addext "subjectAltName=DNS:mac-1.example.com" \
  -keyout key.pem -out cert.pem
chmod 600 key.pem
monobuild token coordinator
```

Write `~/Library/Application Support/monobuild/daemon.json`; use the `sha256` that `monobuild token` printed:

```json
{
  "labels": ["xcode"],
  "remote": {
    "listen": ":7780",
    "tlsCert": "~/Library/Application Support/monobuild/cert.pem",
    "tlsKey": "~/Library/Application Support/monobuild/key.pem",
    "tokens": [
      {"name": "coordinator", "role": "build", "sha256": "<sha256>"}
    ]
  }
}
```

Install the service in a shell with the `PATH` of your build tools, and check it:

```sh
monobuild install
monobuild status
```

`monobuild status` must show `remote clients https://...:7780` and `labels: os:darwin, arch:arm64, xcode`. If macOS asks if `monobuild` can accept incoming connections, allow it.

## 4. Copy the certificates to the coordinator

The coordinator needs the `cert.pem` of each worker with a self-signed certificate. Copy them to `build.example.com`:

```sh
scp linux-1.example.com:/etc/monobuild/cert.pem /tmp/linux-1.pem
scp mac-1.example.com:"Library/Application\ Support/monobuild/cert.pem" /tmp/mac-1.pem
sudo install -o monobuild -g monobuild -m 0640 /tmp/linux-1.pem /tmp/mac-1.pem /etc/monobuild/
```

Skip this step for a worker with a certificate from a CA that the coordinator trusts.

## 5. Set up the coordinator

Follow [linux-server.md](linux-server.md) on `build.example.com`, steps 1 to 7. Then write the tokens of the workers into files that only the service user can read:

```sh
printf '%s\n' 'mbt_...' | sudo tee /etc/monobuild/linux-1.token >/dev/null
printf '%s\n' 'mbt_...' | sudo tee /etc/monobuild/mac-1.token >/dev/null
sudo chown monobuild:monobuild /etc/monobuild/*.token
sudo chmod 0600 /etc/monobuild/*.token
```

Add `workers` to `/etc/monobuild/daemon.json`:

```json
{
  "workers": [
    {"address": "https://linux-1.example.com:7780", "ca": "/etc/monobuild/linux-1.pem", "tokenFile": "/etc/monobuild/linux-1.token"},
    {"address": "https://mac-1.example.com:7780", "ca": "/etc/monobuild/mac-1.pem", "tokenFile": "/etc/monobuild/mac-1.token"}
  ]
}
```

- `address`: the remote listener of the worker, or a socket for a worker on the same machine
- `ca`: leave it out for a certificate from a CA that the coordinator trusts
- `tokenFile`: the token that the worker made for the coordinator

Keep the history on (the default): the artifacts that go from one worker to the next are part of it. Put `secrets` only on the coordinator; it sends the values with each job, and the worker masks them.

Restart the service and check it:

```sh
sudo systemctl restart monobuild
sudo -u monobuild monobuild status --daemon-config /etc/monobuild/daemon.json
```

The output must show `coordinator: the workers run the builds (2 in the configuration)`. A worker that the coordinator cannot reach gives a `"msg":"worker"` record in `sudo journalctl -u monobuild`, with the error.

## 6. Send builds to the coordinator

A client sends its builds to the coordinator as to any daemon (see [linux-server.md](linux-server.md), step 8):

```sh
export MONOBUILD_CLI_DAEMON_TOKEN=mbt_...
mb-cli --daemon --daemon-address https://build.example.com:7780 --daemon-ca ~/build-cert.pem
```

Or list the coordinator in `client.json`, with the token in a file (see [Several daemons](../README.md#several-daemons)):

```json
{
  "daemons": [
    {"address": "https://build.example.com:7780", "ca": "~/build-cert.pem", "tokenFile": "~/.config/monobuild/build.token"}
  ]
}
```

Then `mb-cli --daemon` is enough. The output of each configuration starts with a line like `monobuild: worker https://mac-1.example.com:7780 runs it as build ...`.

## 7. Look at a build

Open the web UI of the coordinator (`https://build.example.com:7780`). In the graph of a build, point at a configuration: the tooltip names its worker. The artifacts of all configurations are on the build page, and `mb-cli artifact get <build id>` downloads them from the coordinator.

## 8. Build on the coordinator machine too

The coordinator itself runs no commands. To use its machine as well, run a second daemon there as a worker, with its own socket, history and uploads. On the Linux server:

1. Write `/etc/monobuild/worker.json`:

   ```json
   {
     "socket": "/run/monobuild-worker/monobuild.sock",
     "labels": ["docker"],
     "environment": {"PATH": "/usr/local/bin:/usr/bin:/bin"},
     "history": {"directory": "/var/lib/monobuild-worker/history"},
     "uploads": {"directory": "/var/cache/monobuild-worker/uploads"}
   }
   ```

2. Copy the unit of [linux-server.md](linux-server.md), step 6, to `/etc/systemd/system/monobuild-worker.service`. Change `ExecStart` to `--daemon-config /etc/monobuild/worker.json`, and the three folders to `RuntimeDirectory=monobuild-worker`, `StateDirectory=monobuild-worker` and `CacheDirectory=monobuild-worker`.
3. Start it with `sudo systemctl enable --now monobuild-worker`.
4. Add it to `workers` of the coordinator, without `ca` and `tokenFile`, then restart the coordinator:

   ```json
   {"address": "/run/monobuild-worker/monobuild.sock"}
   ```

Both daemons run as the user `monobuild`, so the coordinator can use the socket of the worker.

## Problems

| Symptom | Cause and fix |
|---|---|
| A build gets `WORKERS_UNAVAILABLE` | No worker answers. Look at the `"msg":"worker"` records in the log of the coordinator: often a wrong token, a missing `ca`, a firewall, or a worker with another major version. |
| A build gets `UNMET_REQUIREMENTS` with `no host has all of the labels ...` | No worker that answers has all these labels together. Add the labels to a worker, or check that the worker with them runs. |
| A configuration fails because a file of a dependency is missing | The file is not in the `artifacts` of the dependency. Add it (`**` matches folders). |
| The output shows `the worker dropped the job` | The worker stopped or the connection broke. The coordinator tried one other worker with the labels; if there was none, the configuration failed. |
| `worker refused` in the log of the coordinator | The worker has another major version, or it is a coordinator itself. A worker must not have workers. |
| The worker: `UNAUTHENTICATED` in the log of the coordinator | The token in `tokenFile` is wrong, or its entry is not in `remote.tokens` of the worker. |
| The coordinator does not start: `other users can read it` | A token file has a mode other than 0600. Run `sudo chmod 0600 /etc/monobuild/*.token`. |
