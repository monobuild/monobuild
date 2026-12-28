# monobuild

... is a tool to build software within a mono repository. Though you might use monobuild to run the build it self it is best combined with another build tool like [task](https://github.com/go-task/task) or make.

## Getting Started

These instructions will get you a copy of the project up and running on your local machine for development and testing purposes. See deployment for notes on how to deploy the project on a live system.

### Prerequisites

monobuild is build with Go. So you need to have a Go environment up and running. Support for Go with modules is planned but not in place. See Go's [Getting Started](https://golang.org/doc/install) to setup your Go environment.

### Installing

Within `$GOPATH/src/github.com/monobuild/monobuild` you should be able to run a test:

    go run ./cmd/mb-cli

There are two binaries: `mb-cli` is the client (local builds, builds on a daemon, `init`, `migrate`, `artifact get`), and `monobuild` is the build daemon (`install`, `status`, `token` and the other daemon commands).

## Running the tests

You can run the tests by calling `go test ./...`

`make e2e` (`scripts/e2e-remote.sh`) builds the binaries and starts three daemons on this machine: one with the socket and the local web UI, one with the TLS remote listener, tokens with roles, secrets and artifacts, and a coordinator with these two as workers (one over the socket, one over TLS). It checks uploads, masking, roles, artifacts, both web UIs, the choice of a daemon from `client.json`, and a build that the coordinator splits across the two workers, and removes everything at the end. It needs `openssl`, `curl` and `jq`, and the ports 7791 and 7792 (change them with `MONOBUILD_E2E_WEB` and `MONOBUILD_E2E_REMOTE`).

`make run-daemon` (`scripts/tailnet-daemon.sh`) builds the binary and runs a test daemon in the foreground: the web UI on your tailnet with the OpenID Connect login (`web.tailscale` with `auth: oidc`), and builds over a socket in a temporary folder that it prints. It needs mise, Go, a tailnet with HTTPS certificates, and an app at your OpenID Connect provider with the redirect URI `https://<hostname>.<tailnet>.ts.net/auth/callback`. Put the settings into `.mise.local.toml` (ignored by git); `make run-daemon` reads them with `mise exec`:

    [env]
    MONOBUILD_TEST_OIDC_ISSUER = "https://auth.example.ts.net"
    MONOBUILD_TEST_OIDC_CLIENT_ID = ""       # the client ID that the provider generated for the app
    MONOBUILD_TEST_OIDC_CLIENT_SECRET = ""
    MONOBUILD_TEST_OIDC_GROUP = "monobuild"  # "" lets each user of the provider in
    MONOBUILD_TEST_TS_HOSTNAME = "monobuild-test"
    MONOBUILD_TEST_TS_AUTHKEY = ""           # tskey-auth-...; only for the first start

Run `mise trust` one time for the file, and give it mode 0600, because it holds secrets. The daemon keeps its Tailscale node, the history and the uploads in `.data/tailnet-test` (ignored), so later starts need no auth key. Ctrl+C stops the daemon and removes the socket folder. To start again from zero, delete `.data/tailnet-test` and remove the node in the Tailscale admin console; otherwise the new node gets another name and the redirect URI no longer matches.

## Deployment

You can download the binary from the releases page or use the deb package to install it on a Debian system.

## Usage

### How does monobuild work

monobuild scans the current directory and all subdirectories for a marker file (default name: .MONOBUILD). Each marker can have a dependency on another marker.

A `.monobuildignore` file (gitignore syntax, in any folder) leaves folders out of the search, for example samples or test data: `/samples/` in the root ignores the folder `samples` there, `fixtures/` ignores each folder `fixtures` below the ignore file. The same files leave files out of an upload to a remote daemon. Only `.monobuildignore` counts here, not `.gitignore`. With a `.monobuildignore`, monobuild needs git, also outside a git repository. Based on the dependencies so called stages are calculated and executed.

### What is in a marker file

A marker file is JSON and contains a build configuration with the following fields:

|Field|Required|Description|
|---|---|---|
|`commands`|false|Commands are shell commands to be executed|
|`environment`|false|Environment variables passed to the commands, as an object of strings|
|`loops`|false|An optional object with a non-empty `values` array of strings; run all commands once per value in order|
|`label`|true|Label is the name of the build configuration|
|`dependencies`|false|A list of dependencies to other build configurations|
|`parallel`|false|Build configuration may be run in parallel with other build configurations|
|`requires`|false|Labels that the host must all have, for example `["os:darwin", "xcode"]` (see [Requirements](#requirements))|
|`artifacts`|false|Glob patterns of files that the daemon keeps after the configuration succeeds, relative to the directory of the marker (see [Artifacts](#artifacts))|

A valid sample (`mb-cli init` writes one like it):

    {
      "commands": ["echo new marker"],
      "environment": {"MONOBUILD_VERSION": "develop"},
      "label": "main"
    }

To run one marker for several inputs, use `loops.values` and read the current item
from the `MONOBUILD_ITEM` environment variable:

```json
{
  "label": "regional-build",
  "loops": {"values": ["DE", "FR"]},
  "commands": ["make build LOCALE=\"$MONOBUILD_ITEM\""]
}
```

Each iteration gets its own value of `MONOBUILD_ITEM`, overriding any variable of
that name in the marker or inherited environment for those commands only. Quote
it as shown if a value can contain spaces. Dependencies run once, and iterations
run sequentially in the same directory even if the marker may run alongside
other markers. The first failed command stops the loop. Omitting `loops` runs the
marker once, as before.

Markers were YAML before. `mb-cli migrate` converts all YAML markers below the current directory to JSON, in place; it skips markers that are JSON already, keeps the file mode, and stops at a marker with an unknown field, without a change to that file. JSON has no comments, so the comments of a YAML marker are lost; check the result before you commit it. A string keeps its exact text (`PORT: 08080` becomes `"08080"`). A YAML marker that is not converted stops the build with an error that names `mb-cli migrate`. `mb-cli migrate` and `monobuild migrate` are temporary: a later release removes them, together with the YAML dependency. Convert your files before then.

### Customization

`mb-cli help` (or `-h`) lists the commands and flags. A flag can be written as `-flag` or `--flag`, before or after the command. These flags change the build:

|Parameter|Description|
|---|---|
|--daemon|Send the build to the daemon instead of running it here|
|--labels|Labels of this host for a local build, comma separated; `os:<GOOS>` and `arch:<GOARCH>` are always there|
|--skip-unmet|Skip the build configurations whose required labels the host lacks, and their dependents; default: an error before the build starts|
|--daemon-address|Socket of the daemon (default: the daemon's default socket), or the https URL of a remote daemon; wins over the client configuration|
|--client-config|File with the daemons that `--daemon` chooses from (default: `<user config dir>/monobuild/client.json` if it exists; see [Several daemons](#several-daemons))|
|--daemon-ca|PEM file of the certificate authority of a remote daemon (default: the system roots)|
|--limit|Build only this build configuration and its dependencies|
|--log-level|Log level: debug, info, warn or error; the log goes to stderr as JSON, and an unknown level is an error (default "warn")|
|--marker|name of marker file (default ".MONOBUILD")|
|--mise-path|path of the mise binary (default: mise from PATH if installed)|
|--no-mise|do not install mise tools or add the mise environment|
|--no-parallelism|disable parallel execution of steps|
|--quiet|Do not show header (version info and name)|
|--watch-interval|`watch scm`: time between two looks at HEAD when `mb-cli` watches itself (default 5s); the daemon uses `watch.interval`|

Each parameter can also be set with an environment variable: the name in upper case, with `_` for `-` and the prefix `MONOBUILD_CLI_`, for example `MONOBUILD_CLI_LIMIT=main` or `MONOBUILD_CLI_NO_MISE=true` (a boolean variable must be `true`). A flag wins over its variable. The flags of the daemon binary `monobuild`, `--daemon-config` and `--binary`, use the prefix `MONOBUILD_SERVER_`, for example `MONOBUILD_SERVER_DAEMON_CONFIG`. The only config file of the CLI is the optional list of daemons (see [Several daemons](#several-daemons)).

### Sample layout

`.MONOBUILD` in root directory

    {"commands": ["echo root dir"], "dependencies": ["other component"], "label": "main"}

`.MONOBUILD` in sub directory:

    {"commands": ["echo other component"], "label": "other component", "parallel": true}

Above sample creates a run with two stages to run first `other component` and than `main`.

Let's add another `.MONOBUILD` in another directory:

    {"commands": ["echo yet other component"], "label": "yet other component", "parallel": true}

This will be added to the first stage (no dependency) and executed in parallel as both configurations allow for parallel execution.

### Requirements

Some build configurations can run only on some hosts: Go builds almost everywhere, an iOS app only on a Mac with Xcode. A marker names what it needs in `requires`, a list of labels; the configuration runs only on a host that has all of them.

A host has the labels `os:<GOOS>` and `arch:<GOARCH>` (for example `os:darwin` and `arch:arm64`), plus its own labels: `--labels` (or `MONOBUILD_CLI_LABELS`) for a local build, `labels` in the daemon configuration for the daemon. `monobuild status` shows the labels of the daemon. A label is free text, for example `xcode`, `xcode-16`, `gpu` or `signing`. Tools that mise installs, such as Go or Node, are no requirement: mise installs them on each host.

Before the first command runs, monobuild checks each configuration. A configuration with a missing label cannot run, and neither can the configurations that depend on it. By default the build stops before it starts, with a list of these configurations and their missing labels. With `--skip-unmet` the other configurations run, and monobuild names each skipped one (`monobuild: app-ios skipped: missing labels xcode`); the web UI shows them with the status `unmet`. `--limit` works as before: limited to configurations that can run, there is no error. For a remote daemon the client checks the labels of the daemon before it uploads the workspace. It reads the local markers for that, without those that `.monobuildignore` leaves out.

### Watch

`mb-cli watch scm` builds each new commit of the git repository in the current directory. A new commit is a change of HEAD: a commit, a pull, a checkout; with jj, the repository must be colocated (`jj git init --colocate`), because jj then moves git HEAD. Each build runs in a clean checkout of the commit (`git clone --shared` into a temporary folder, removed after the build), so uncommitted changes and ignored files are not part of it. The build options (`--limit`, `--marker`, `--no-parallelism`, `--skip-unmet`) apply to each build. Submodules and git LFS files are not checked out.

- **With `--daemon` and the local daemon:** the daemon watches, and the command returns at once. The builds show in the history and the web UI, with the workspace type `commit` and the commit. `mb-cli watch scm stop` in the same directory ends the watch. A daemon keeps watches in memory only: after a restart it watches nothing. A second `watch scm` in the same directory replaces the watch.
- **Without `--daemon`:** `mb-cli` watches and builds here, one build after the other, until Ctrl+C. A failed build does not end the watch.
- **With a remote daemon:** `mb-cli` watches and uploads each new commit to the daemon, until Ctrl+C.

While a build runs, newer commits wait; of several waiting commits only the newest is built. The daemon looks at HEAD every `watch.interval` (default 5s), `mb-cli` every `--watch-interval`. The mise configurations of a checkout are trusted automatically, as if you had run `mise trust`, because the checkout is a new folder each time: a commit that you pull from others runs its mise configuration, the same as its build commands.

### mise

If [mise](https://mise.jdx.dev) is installed, monobuild runs it in the directory of each build configuration before the commands:

1. **Trust check:** `mise env` checks that the mise configuration is trusted. An untrusted configuration stops the build; run `mise trust` in that directory. This call runs without the variable `CI`, because mise trusts every configuration when `CI` is set.
2. **Tools:** `mise install` installs the tools, but only when `mise install --dry-run-code` reports a missing tool; otherwise nothing is shown. The daemon runs it without colors (`NO_COLOR=1`), because its output goes to the history and the web UI.
3. **Environment:** the commands get the environment from `mise env`. Variables in the marker replace mise variables with the same name.

The calls after the trust check (steps 2 and 3) get the full environment of the build, also `CI`. The daemon sets `CI=true` for its builds, so a mise configuration can act on it. Because the trust check runs without `CI`, a template must give a default: write `{{ get_env(name='CI', default='') }}`, not `{{ env.CI }}`, which fails when `CI` is not set.

A failed trust check does not trust the configuration: the build stops before `mise install`, which would trust it. A second build fails the same way.

mise also applies its global configuration. Use `--no-mise` to turn this off.

### Daemon

Step-by-step guides for the web UI on macOS and Linux, only on this machine or on your tailnet, for a Linux server, and for builds across several machines (coordinator and workers) are in [docs](docs/README.md).

`mb-cli --daemon` sends the build of the current directory to a daemon and shows its output. Ctrl+C cancels the build. If the daemon is not reachable, monobuild stops with an error; it does not run the build itself. The daemon uses its own environment, not the environment of the client. Client and daemon must have the same major version: `mb-cli` checks the version of the daemon before it sends a build, and the daemon accepts a build (`POST /v1/builds`) only with the header `Monobuild-Client-Version` and a compatible version, else `400` with the code `CLIENT_VERSION_INCOMPATIBLE`. A development build (version `develop`) matches every version.

`monobuild` (without a command) runs a build daemon in the foreground. It listens on a Unix socket (mode 0600) and runs builds that clients send to it. Builds in the same directory wait for each other. If a new build arrives for a directory while an older build with the same options (`--limit`, `--marker`, `--no-parallelism`) still waits, the daemon drops the older build (status `superseded`) and builds only the newer one; a build that already runs always completes. A `mb-cli --daemon` that waited for the dropped build tells you so, shows the output of the newer build and exits with its result. Set `queue.runAll: true` to run every queued build. The daemon sets `CI=true` for the commands. Builds and their output are kept on disk for 7 days (mode 0700, because output can contain secrets); builds that were running when the daemon stopped are marked as failed at the next start.

The configuration is JSON. It is read from `--daemon-config`, `MONOBUILD_SERVER_DAEMON_CONFIG` or `<user config dir>/monobuild/daemon.json` (`~/.config` on Linux, `~/Library/Application Support` on macOS). An unknown field is an error, and a duration is a string such as `"30m"`. All fields are optional; the example shows each field, and the table below explains them:

    {
      "socket": "~/.cache/monobuild/monobuild.sock",
      "maxBuilds": 1,
      "allowedRoots": [
        "~/src"
      ],
      "labels": [
        "xcode"
      ],
      "environment": {
        "PATH": "/usr/local/bin:/usr/bin:/bin"
      },
      "timeout": "30m",
      "logLevel": "info",
      "maxOutputBytes": 2097152,
      "mise": {
        "disabled": false,
        "path": ""
      },
      "history": {
        "disabled": false,
        "days": 7,
        "directory": ""
      },
      "web": {
        "listen": "127.0.0.1:7781",
        "oidc": {
          "issuer": "https://id.example.com",
          "clientID": "monobuild",
          "clientSecretFile": "~/.config/monobuild/oidc-secret",
          "redirectURL": "https://build.example.com:7780/auth/callback",
          "group": "monobuild",
          "scopes": [
            "openid",
            "email",
            "profile",
            "groups"
          ]
        },
        "tailscale": {
          "enabled": false,
          "hostname": "",
          "dir": "",
          "authKeyFile": "",
          "auth": "owner"
        }
      },
      "queue": {
        "runAll": false
      },
      "watch": {
        "interval": "5s"
      },
      "uploads": {
        "directory": "",
        "days": 30,
        "maxFileBytes": 104857600,
        "maxBytes": 10737418240
      },
      "secrets": [
        {
          "client": "laptop",
          "path": "/Users/me/dev/app",
          "file": "~/.config/monobuild/app.env"
        }
      ],
      "artifacts": {
        "bucket": "",
        "maxBytes": 104857600,
        "keepBuilds": 1
      },
      "remote": {
        "listen": ":7780",
        "tlsCert": "~/.config/monobuild/cert.pem",
        "tlsKey": "~/.config/monobuild/key.pem",
        "tokens": [
          {
            "name": "laptop",
            "role": "build",
            "sha256": "3f1c..."
          }
        ]
      },
      "workers": [
        {
          "address": "https://linux-1:7780",
          "ca": "~/.config/monobuild/linux-1.pem",
          "tokenFile": "~/.config/monobuild/linux-1.token"
        }
      ]
    }

|Field|Example|Description|
|---|---|---|
|`socket`|`~/.cache/monobuild/monobuild.sock`|default: $XDG_RUNTIME_DIR/monobuild.sock, else <user cache dir>/monobuild/monobuild.sock|
|`maxBuilds`|`1`|builds that run at the same time|
|`allowedRoots`|`["~/src"]`|directories that can contain workspaces; default: home directory|
|`labels`|`["xcode"]`|labels of this host in addition to `os:<GOOS>` and `arch:<GOARCH>`; a marker requires them with `requires` (see [Requirements](#requirements))|
|`environment`|`{"PATH": "/usr/local/bin:/usr/bin:/bin"}`|added to the environment of each build|
|`timeout`|`30m`|stops a build after this time; default: no limit|
|`logLevel`|`info`|debug, info, warn or error; default: info; the log is JSON on stderr|
|`maxOutputBytes`|`2097152`|output kept per build configuration; later output is dropped|
|`mise.disabled`|`false`|true: no mise, also when it is installed|
|`mise.path`|`""`|default: mise from PATH if installed|
|`history.disabled`|`false`|true: finished builds stay only 10 minutes in memory|
|`history.days`|`7`|builds older than this are deleted|
|`history.directory`|`""`|default: $XDG_STATE_HOME/monobuild/history, else ~/Library/Application Support/monobuild/history (macOS) or ~/.local/state/monobuild/history|
|`web.listen`|`127.0.0.1:7781`|localhost address of the web UI, without login; default: off|
|`web.oidc`||OpenID Connect login of the web UI on the remote and the Tailscale listener; default: token login|
|`web.oidc.issuer`|`https://id.example.com`|https (http only for localhost)|
|`web.oidc.clientID`|`monobuild`|the client ID that the provider generated for the app; often not the app name|
|`web.oidc.clientSecretFile`|`~/.config/monobuild/oidc-secret`|mode 0600; leave it out for a public client|
|`web.oidc.redirectURL`|`https://build.example.com:7780/auth/callback`|/auth/callback of the remote listener; needed with remote.listen|
|`web.oidc.group`|`monobuild`|the groups claim must contain it; default monobuild; "" lets each user of the issuer in|
|`web.oidc.scopes`|`["openid", "email", "profile", "groups"]`|default|
|`web.tailscale`||the web UI on the tailnet, HTTPS with a Tailscale certificate|
|`web.tailscale.enabled`|`false`|true: serve the web UI on the tailnet|
|`web.tailscale.hostname`|`""`|name of the node in the tailnet; must be set when enabled, there is no default|
|`web.tailscale.dir`|`""`|state of the node; default: tailscale next to the default history directory|
|`web.tailscale.authKeyFile`|`""`|auth key for the first start (mode 0600); default: the log shows a login URL|
|`web.tailscale.auth`|`owner`|owner: only the Tailscale user who owns the node; oidc: web.oidc|
|`queue.runAll`|`false`|true runs every queued build; default: a newer queued build replaces an older one|
|`watch.interval`|`5s`|time between two looks at HEAD of a watched repository (`mb-cli watch scm`)|
|`uploads.directory`|`""`|default: <user cache dir>/monobuild/uploads|
|`uploads.days`|`30`|remove an uploaded workspace that no build used for this many days|
|`uploads.maxFileBytes`|`104857600`|largest uploaded file; default 100 MiB|
|`uploads.maxBytes`|`10737418240`|uploaded content of all clients together; default 10 GiB|
|`secrets`||variables for the builds of one workspace; values are masked in the output|
|`secrets[].client`|`"laptop"`|token name; leave it out for builds over the socket|
|`secrets[].path`|`/Users/me/dev/app`|workspace: on the client for uploads, on this machine for the socket|
|`secrets[].file`|`~/.config/monobuild/app.env`|KEY=VALUE lines, # comments; mode 0600; read at each build start|
|`artifacts.bucket`|`""`|gocloud.dev blob URL: s3://bucket?region=eu-central-1, gs://bucket, file:///dir; default: <history directory>/artifacts|
|`artifacts.maxBytes`|`104857600`|artifacts kept per build; default 100 MiB|
|`artifacts.keepBuilds`|`1`|builds per project whose artifacts stay; default 1, only the last build|
|`remote.listen`|`":7780"`|TLS address for clients on other machines; default: off|
|`remote.tlsCert`|`~/.config/monobuild/cert.pem`|certificate chain (PEM)|
|`remote.tlsKey`|`~/.config/monobuild/key.pem`|private key (PEM)|
|`remote.tokens`||from monobuild token <name>|
|`remote.tokens[].name`|`"laptop"`|name of the client; the history shows it|
|`remote.tokens[].role`|`build`|read, build (default) or admin|
|`remote.tokens[].sha256`|`3f1c...`|the hash of the token; the daemon keeps only the hash|
|`workers`||daemons that run the configurations; with workers, this daemon is a coordinator and runs no commands (see [Workers](#workers)); default: none|
|`workers[].address`|`https://linux-1:7780`|socket path or https URL of the worker; must be set|
|`workers[].ca`|`~/.config/monobuild/linux-1.pem`|PEM file of the certificate authority of the worker; default: the system roots|
|`workers[].tokenFile`|`~/.config/monobuild/linux-1.token`|a token of the worker with the role build, mode 0600; must be set for an https address|

The configuration was YAML (`daemon.yaml`) before. `monobuild migrate` converts `<user config dir>/monobuild/daemon.yaml`, or the YAML file in `--daemon-config`, into a `.json` file next to it; it never overwrites a JSON file and keeps the YAML file. Comments are lost. If only `daemon.yaml` is there, the daemon stops with an error that names the command, so an old configuration is not ignored. A service that you installed with `--daemon-config .../daemon.yaml` still names the old file: run `monobuild install --daemon-config .../daemon.json` again. Like `mb-cli migrate`, this command is removed in a later release.

To run the daemon as a user service, use `monobuild install` (`--daemon-config` and `--binary` are optional). On macOS this installs a launchd user agent (`~/Library/LaunchAgents/com.github.monobuild.daemon.plist`, log in `~/Library/Logs/monobuild/daemon.log`); on Linux a systemd user service (`~/.config/systemd/user/monobuild.service`, log in the journal). The service gets the `PATH` of the shell that runs `install`; install again after you change it. `monobuild status` shows the state, `monobuild uninstall` removes the service. On Linux, a user service stops when you log out unless you run `loginctl enable-linger`.

The web UI shows running and queued builds, the history in pages of 50 builds (with the number and size of the artifacts of each build, or "none", and a filter by workspace and status), and for each build the graph of stages and configurations; click a configuration to see its output, live while it runs. `monobuild status` shows its addresses. There are these ways to reach it:

- `web.listen`: plain HTTP on a localhost address, without login, for the user of this machine. Other addresses are refused, and the daemon accepts only the host names `localhost`, `127.0.0.1` and `::1`.
- `remote.listen`: the remote listener also serves the web UI, over TLS. You log in with a token from `remote.tokens`; the session lasts 12 hours, or until you log out or the daemon restarts. The session cookie is `Secure`, `HttpOnly` and `SameSite=Lax` (Lax, because after an OpenID Connect login the browser comes from the identity provider; the web UI changes nothing with GET requests), and the daemon refuses cross-origin form posts.
- `web.oidc`: with this, the remote listener logs users in to the web UI with OpenID Connect (authorization code flow with PKCE) instead of the token; the API keeps its bearer tokens. A user must have `web.oidc.group` in the `groups` claim of the ID token or of the userinfo endpoint. Register `redirectURL` at the identity provider, and for the Tailscale listener also `https://<node name>.<tailnet>.ts.net/auth/callback`. The daemon reads the configuration of the identity provider at the first login, so it starts also while the provider cannot be reached; the login then shows an error. Every user that logs in can see all builds and their output; the web UI cannot start or cancel builds.
- `web.tailscale`: the daemon joins your tailnet as its own node (`hostname`, which you must set) and serves the web UI over HTTPS on port 443, with a certificate from Tailscale (turn on MagicDNS and HTTPS certificates in the tailnet). It does not serve the API. With `auth: owner`, only the Tailscale user who owns the node gets in, without a login page; a tagged node has no owner and is refused. With `auth: oidc`, users log in with `web.oidc`. At the first start without `authKeyFile` the daemon log shows a login URL; the builds over the socket do not wait for it. The state of the node in `dir` is its identity in the tailnet: keep it like a private key.

#### Secrets

`secrets` gives the builds of one workspace the variables of an env file, after `environment`, so a secret wins over a value with the same name. The file has `KEY=VALUE` lines; the value is everything after the first `=`, without quotes or expansion. The daemon refuses a file that other users can read, and reads it again at each build start, so a change needs no restart. Before output is stored or sent, the daemon replaces each value with `***`. It masks complete lines and holds back an unfinished line until its newline or the end of the build step, so a value is masked also when a program writes it in two parts. Limits: a line longer than 64 KiB is emitted without waiting, so a value across that point is not masked; values in another form (for example base64) are not masked; every value is masked everywhere, so a short value such as `1` hides that text in all output of the workspace.

#### Artifacts

A configuration with `artifacts` (for example `["dist/*.tar.gz", "bin/app"]`) gives files to the daemon. After the configuration succeeds and before the next stage starts, the daemon copies the regular files that match into the artifact bucket; a failed configuration keeps no artifacts. The patterns use the syntax of Go `path.Match` (`*`, `?`, `[...]`), and `**` as a full folder name matches any number of folders, also none (`dist/**/*.js`, `out/**`). They must stay in the workspace. Symbolic links and directories are skipped. A pattern that matches nothing, and a file over `artifacts.maxBytes` for the build, give a line on stderr; the build does not fail. This works for builds over the socket too, so the artifacts are also on the daemon when the build directory is on your machine.

By default the daemon keeps only the artifacts of the last build of a project. A project is a workspace path together with the client: the token name of a remote client, or the socket. When a build with artifacts finishes, the daemon removes the artifacts of the older builds of the same project; their build stays in the history, with an empty artifact list. A build without artifacts, for example a failed one, removes nothing. `artifacts.keepBuilds` sets how many builds keep their artifacts, the new build included. A build with `--limit` counts like any other build, so it can remove the artifacts of a full build. The builds of a watch (`mb-cli watch scm`) belong to the project of their directory.

Artifacts belong to the history: they are removed together with the build after `history.days`, and with `history.disabled` no artifacts are kept. The bucket can be a directory (default), S3 (`s3://`, credentials from the AWS SDK: environment, `~/.aws` or the instance role) or Google Cloud Storage (`gs://`, credentials from Application Default Credentials). The daemon writes keys `<build id>/<path>`; a bucket that other daemons also use needs its own prefix (`?prefix=monobuild/`).

`mb-cli artifact get <build id>` downloads all artifacts of a build into `--output` (default the current directory) and keeps their paths. It checks the SHA-256 of each file and does not overwrite a file without `--force`. In the web UI the build page lists the artifacts with a download link; the daemon always sends them as a download, never as a page.

#### Remote clients

With `remote.listen` the daemon also accepts clients from other machines, over TLS 1.3 with a bearer token. `monobuild token <name>` creates a token and prints the entry for `remote.tokens`; the token itself is shown only one time. On the client, set `--daemon-address https://host:7780` and give the token in `MONOBUILD_CLI_DAEMON_TOKEN`. For a self-signed certificate, give its PEM file with `--daemon-ca`. The token is never a command line flag, because other users can see command lines.

Over the remote listener the daemon does not build directories on its own machine (`localPath`): the client uploads its workspace. The client lists the files (in a git repository the files that git does not ignore, else all files except `.git` and `.jj`), and sends their SHA-256 hashes with the build; then it uploads only the files that the daemon does not have yet. The client keeps the hashes in `<user cache dir>/monobuild/hashes` and hashes a file again only when its size, modification time, mode or inode changed; a file changed less than 2 seconds before is always hashed again. A tool that changes a file but keeps its size and modification time (for example `touch -r`) makes the client send the old hash; delete the cache directory in that case. A symbolic link is uploaded as a link when its target is relative and stays inside the workspace: `..` only at the start of the target and not more often than the folder of the link is deep (`sub/up -> ../a.txt`), and no other uploaded file or link is below a link. These rules make sure that a link cannot point outside, also through other links (with `b -> .`, a target `b/../x` would be the parent folder). The client names the links that it does not upload, for example `/etc/hosts` or `../other-repo`, and other special files; the daemon checks the same rules again. A marker file must not be a link. To leave out more files, put a `.monobuildignore` file into the workspace or any folder below it (gitignore syntax; a rule applies to its folder and the folders below, as in git). It also leaves out files that git tracks, for example large test data. The client lets git read the rules, so a `.monobuildignore` needs git, also outside a git repository; files in folders above the workspace do not count. The daemon keeps one directory per token name and client directory, so the files that builds make (for example dependencies or caches) stay for the next build; files that you delete on the client are deleted there too. The daemon removes a directory that no build used for `uploads.days` days (default 30), and file contents that no directory uses.

Limits: a file larger than `uploads.maxFileBytes` gets `413` with the code `FILE_TOO_LARGE`; the client sends the size first, so the daemon refuses before the content goes over the network. When the stored content of all uploads would go over `uploads.maxBytes`, an upload gets `507` with the code `UPLOADS_FULL`; space comes back when the daemon removes unused content. The request that creates a build (with the file list) can have at most 32 MiB (`413`, `REQUEST_TOO_LARGE`). Files that the builds make in the workspace directories do not count against `uploads.maxBytes`; a build can still fill the disk.

Risks of the remote listener:

- A token is the same as a shell on the daemon machine as the daemon user: the build commands run there. Give tokens only to people that you trust with that access, and keep them like an SSH private key.
- For uploaded workspaces the daemon trusts their mise configuration files automatically, as if you had run `mise trust`. A mise configuration can run commands (for example hooks, tasks and `env._.source`), so this gives no extra protection; it is the same trust as above. On the local socket an untrusted mise configuration still stops the build.
- Each token can read the builds and the output of all other tokens; output can contain secrets that are not masked. The role of a token limits what it can change: `read` can only read (API and web UI), `build` can also create builds, upload content and cancel its own builds, and `admin` can also cancel the builds of other tokens. Over the socket everything is allowed. A refused request gets `403` with the code `FORBIDDEN`.
- All builds run as the same user, without isolation between them (see [Planned enhancements](#planned-enhancements)).

The API is HTTP/JSON on the socket and on the remote listener: `GET /v1/builds` (newest first; query `status`, `since`, `before`, `limit`), `POST /v1/builds`, `GET /v1/builds/{id}` (with the graph of stages and configurations), `GET /v1/builds/{id}/events` (NDJSON stream; query `configuration` for the events of one configuration), `DELETE /v1/builds/{id}` (cancel), `GET /v1/builds/{id}/artifacts` (path, configuration, size, SHA-256 and `executable` of each artifact), `GET /v1/builds/{id}/artifacts/{path}` (the file), `PUT /v1/blobs/{sha256}` (file content of an upload workspace), `GET /v1/daemon` (with `labels`, the labels of the daemon host, and `maxBuilds`, `running` and `queued`, the load of the daemon), and the watches: `POST /v1/watches` (a build request with a `localPath` workspace; `201`, or `200` when it replaces the watch of the same directory), `GET /v1/watches`, `GET /v1/watches/{id}` (with `commit`, the HEAD seen last, `lastBuild` and `error`, why the last new commit got no build) and `DELETE /v1/watches/{id}`. Only clients on the socket can use watches; a remote client gets `403` with the code `WATCH_NOT_ALLOWED`. A directory that is not a git repository with a commit gets `422` with the code `NOT_A_GIT_REPOSITORY`, an unknown watch `404` with `WATCH_NOT_FOUND`. A build of a watch has the workspace type `commit` with `commit`; it does not wait for the builds of the directory itself, because it shares no files with them. A build with a configuration that requires a label the daemon lacks gets `422` with the code `UNMET_REQUIREMENTS`, unless the request has `"skipUnmet": true`; then such a configuration has the status `unmet`, its `error` is the reason, and the event stream has a `configurationUnmet` event for it. A build request with `"skipDependencies": true` and `limit` runs only that configuration: its dependencies are skipped, as if they ran before (a coordinator sends configurations this way). `secrets`, an object of strings, adds variables after the `secrets` of the daemon configuration, and the daemon masks their values in the output; the build resource and the history never have them, and a watch cannot have them. A coordinator answers a build with `503` and the code `WORKERS_UNAVAILABLE` if no worker answers; in `GET /v1/daemon` it has `"coordinator": true` and no `labels`, and each configuration of its builds has `worker`, the address of its worker. A build with an upload workspace that refers to unknown content gets `409` with the code `BLOBS_MISSING` and the list `missing`. Errors use RFC 9457 problem details; a remote request without a valid token gets `401` with the code `UNAUTHENTICATED`. A build has the status `queued`, `running`, `succeeded`, `failed`, `cancelled` or `superseded`; a superseded build has `supersededBy`, the id of the newer build.

#### Several daemons

`mb-cli` can choose one of several daemons for each build. List them in `<user config dir>/monobuild/client.json` (`~/.config` on Linux, `~/Library/Application Support` on macOS), or in the file of `--client-config`:

    {
      "daemons": [
        {"address": ""},
        {"address": "https://linux-1:7780", "tokenFile": "~/.config/monobuild/linux-1.token"},
        {"address": "https://mac-1:7780", "ca": "~/.config/monobuild/mac-1.pem", "tokenFile": "~/.config/monobuild/mac-1.token"}
      ]
    }

|Field|Description|
|---|---|
|`address`|socket path or https URL, the same as `--daemon-address`; empty: the default socket|
|`ca`|PEM file of the certificate authority of a remote daemon, the same as `--daemon-ca`; empty: the system roots|
|`tokenFile`|the token of a remote daemon, mode 0600; must be set for an https address|

With `--daemon` and without `--daemon-address` (or `MONOBUILD_CLI_DAEMON_ADDRESS`), `mb-cli` asks all daemons of the list at the same time. It leaves out a daemon that does not answer in 10 seconds, has an incompatible version, or lacks a label that the build requires. Of the others, it takes the one with the fewest waiting builds (running and queued builds minus `maxBuilds`); on a tie, the first one in the list. With `--skip-unmet`, a daemon that can run more configurations wins first. If no daemon is left, the error names the reason for each one. A build runs on one daemon; it is not split across daemons. Without the file, or with an empty list, `--daemon` uses the default socket, as before.

The other commands use the list too: `watch scm` with `--daemon` chooses one daemon when it starts, `watch scm stop` uses the first daemon on this machine (a socket), and `artifact get` asks one daemon after the other for the build.

#### Workers

A daemon with `workers` is a coordinator. It runs no build commands itself: it sends each configuration of a build to a worker, a normal daemon whose labels match the `requires` of the configuration. For example, the Go parts go to a Linux worker and the iOS app to a Mac. The clients, the history, the web UI and `mb-cli artifact get` stay on the coordinator. The graph of a build shows the worker of each configuration, and the output of a configuration starts with the worker and its build id there.

For a step-by-step setup with a Linux coordinator, a Linux worker and a Mac worker, see [docs/workers.md](docs/workers.md).

The fields of a worker are the same as in `client.json` (see [Several daemons](#several-daemons)). The address must be set: a socket for a worker on the same machine, or the https URL of a remote listener. On each remote worker, create a token with `monobuild token coordinator` (role `build`) and put it into the `tokenFile` of the coordinator.

A build runs in these steps:

1. When the build arrives, the coordinator asks all workers for their labels, at the same time, for at most 10 seconds. It leaves out a worker that does not answer, has an incompatible version, or is a coordinator itself. If no worker is left, the build gets `503` with the code `WORKERS_UNAVAILABLE`. A configuration that no worker can run is unmet, as on one daemon (`UNMET_REQUIREMENTS`, or `--skip-unmet`).
2. The stages run as before. For each configuration, the coordinator chooses a worker with all labels of the configuration: first the worker that ran the most of its dependencies in this build, because their files are there; then the worker with the fewest waiting builds; then the first one in the list.
3. The coordinator uploads the workspace to the worker, as a remote client does: only the files that the worker does not have. It adds the artifacts of all dependencies, direct and indirect, that ran on other workers, at their paths. The worker runs only this configuration (`skipDependencies`).
4. When the configuration succeeds, the coordinator copies its artifacts from the worker into its own artifacts.

Files that a configuration makes get to a dependent configuration on another worker only as artifacts. Put all files that dependents need into `artifacts` (`**` helps for folders). On the same worker all files are there, as in a build on one daemon. So a missing artifact shows only when the scheduler puts the two configurations on different workers.

- **Environment:** the commands get the environment of the worker: its `environment`, its mise, and `CI=true`. The `environment` and `mise` settings of the coordinator are not used.
- **Secrets:** the coordinator reads its `secrets` as before and sends the values with each job, over the socket or TLS. The worker adds them after its own secrets and masks them; its history does not keep them. Configure secrets only on the coordinator.
- **Workspaces on a worker:** a worker keeps one upload directory per coordinator token and workspace. The path of a workspace from a remote client starts with the token name of the client (`laptop:/Users/me/app`), so two clients with the same path do not share a directory.
- **Failure:** if a worker cannot be reached, the connection breaks, or the worker cancels the job (for example at its shutdown), the coordinator cancels the job there and tries one other worker with the labels, one time. A failed command never runs again. A worker that restarts marks its running builds as failed; the coordinator does not try such a job again.
- **Limits:** workers need the history of the coordinator, because the artifacts are part of it. The coordinator runs no commands: to build on its machine too, run a second daemon there as a worker, with its own `--daemon-config` (socket, history and uploads). A worker must not have workers.
- **Risk:** the coordinator keeps a token for each worker. Whoever controls the coordinator can run commands on all workers.

### Parallelism

Unless `--no-parallelism` is passed first all configurations that are not allowed to run in parallel in a stage are executed and afterward the one that are allowed are executed. As such you _could_ introduce sub stages but this is highly discouraged. It is better to clearly communicate dependencies and adding additional stages. 

### Usage as an API

monobuild was designed to be usable as a library.

To use monobuild create an instance by calling `NewMonobuild` with the base path to work on.

    cfg := monobuild.NewMonoBuild(dir)

    // cfg.DisableParallelism = true to disable any parallel tasks
    // cfg.MarkerName = "somestring" to use somestring as markerfile
    // cfg.Stdin, cfg.Stdout, cfg.Stderr to redirect the commands (default: os.Stdin, os.Stdout, os.Stderr)
    // cfg.Prepare to change the environment of a build configuration before its commands run
    // cfg.OnEvent to receive progress events (stage started, configuration started, finished or skipped)
    // cfg.Output to give each build configuration its own stdout and stderr writers
    // cfg.Execute to run a build configuration in place of its commands, for example on another host
    // cfg.Hosts to check the requirements against the labels of several hosts instead of cfg.Labels
    // cfg.SkipDependencies to run only the configuration of the limit, without its dependencies
    // cfg.Stages() after Setup to read the stages and their configurations (Skipped() tells the limit result)

A four step process follows:

1. Load the build configurations from disk using `cfg.LoadConfigurations()`
2. Add configurations from code using `cfg.AddBuildConfiguration()`
3. Run `cfg.Setup()` to build the plan
4. Execute the build using `cfg.Run()`, or `cfg.RunContext(ctx)` to be able to cancel it

See the monobuild utility for an example how to consume this library.

#### AddBuildConfiguration

## Planned enhancements

Not developed yet:

- **Workers that connect out.** Now the coordinator connects to each worker, so a worker needs a listener that the coordinator can reach. Workers could instead connect to the coordinator and wait for jobs, for workers behind NAT without a tailnet. The scheduler stays; only the transport changes.
- **Build containers.** The daemon would run the commands of a build in a container, so that builds are isolated from the daemon machine and from each other, and the disk space and memory of a build can be limited. Open decisions: the container runtime (Docker or Podman, rootless), where the image comes from (daemon configuration or marker), which folders are mounted (the workspace, caches), and whether a build has network access.

## History

|Version|Description|
|---|---|
|2.0.0|**Breaking:** two binaries: `mb-cli` is the client (builds, `init`, `migrate`, `artifact get`, `watch scm`), `monobuild` is the build daemon (`install`, `uninstall`, `status`, `token`, `migrate`); `monobuild daemon ...` is now `monobuild ...`, so install the service again with `monobuild install`|
||**Breaking:** markers and the daemon configuration are JSON (`daemon.json`); `mb-cli migrate` and `monobuild migrate` convert YAML files (temporary commands)|
||**Breaking:** flags without short forms; environment variables with the prefix `MONOBUILD_CLI_` (client) and `MONOBUILD_SERVER_` (daemon); no config file for the client except the list of daemons (`client.json`)|
||**Breaking:** the daemon accepts builds only from a client with the same major version (header `Monobuild-Client-Version`)|
||**Breaking (Go library):** the client of the daemon API and its types are in the package `api`; the package `daemon` keeps aliases for the types|
||Build daemon on a Unix socket, as a user service (launchd, systemd); one build at a time per directory, a newer queued build replaces an older one; history of builds and output|
||Remote clients over TLS 1.3 with tokens and roles; the client uploads only changed files; `.monobuildignore` and safe symbolic links|
||Several daemons: `mb-cli` chooses one for each build from `client.json`, by labels and load|
||Workers: a daemon with `workers` sends each configuration to a worker with its labels; artifacts carry the files to the dependents|
||Web UI: local, on the remote listener with a login, and on a tailnet with OpenID Connect|
||Artifacts: marker field `artifacts` (with `**`), storage in a directory, S3 or GCS, download with `mb-cli artifact get` and in the web UI|
||Secrets per project for remote builds, masked in all output|
||mise installs the tools of each build configuration|
||Requirements: marker field `requires` with host labels (`os:`, `arch:`, `labels`, `--labels`); `--skip-unmet` skips what cannot run here|
||`mb-cli watch scm` builds each new git commit in a clean checkout; the local daemon can watch (in memory only)|
||`.monobuildignore` also leaves folders out of the marker search|
||Logs are JSON (`log/slog`) on stderr; `--log-level` debug, info, warn or error|
|1.0.0|Allow adding buildconfigurations from code|
||Use go modules|
||Allow limiting to one build configuration including dependencies|
|0.9.0|initial working copy|

## Built With

* [reuse/flag](https://pkg.go.dev/go.livingit.de/reuse/flag) - flags with environment variables and verbs, close to the flag package of the standard library

## Contributing

Please read [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) for details on our code of conduct, and the process for submitting pull requests to us.

## Versioning

We use [SemVer](http://semver.org/) for versioning. For the versions available, see the [tags on this repository](https://github.com/monobuild/monobuild/tags).

## Authors

* **Sascha Andres** - *Initial work* - [sascha-andres](https://github.com/sascha-andres)

See also the list of [contributors](https://github.com/monobuild/monobuild/contributors) who participated in this project.

## License

This project is licensed under the Apache 2.0 License - see the [LICENSE.md](LICENSE.md) file for details

## Acknowledgments

* [Contributor Covenant](https://www.contributor-covenant.org/) as the source for the code of conduct
* [PurpleBooth](https://github.com/PurpleBooth) for the [README blueprint](https://gist.githubusercontent.com/PurpleBooth/109311bb0361f32d87a2/raw/8254b53ab8dcb18afc64287aaddd9e5b6059f880/README-Template.md)
