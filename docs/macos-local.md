# The monobuild web UI on macOS, only on this machine

This guide installs the build daemon as a launchd user agent and opens its web UI on `http://127.0.0.1:7781`. The web UI has no login, so it accepts only localhost addresses.

## What you need

- macOS with a user account.
- Go 1.27.4 or newer (`go version`).
- git, to get the source.

## 1. Install monobuild

```sh
git clone https://github.com/monobuild/monobuild.git
cd monobuild
go install ./cmd/monobuild ./cmd/mb-cli
```

`go install` puts the binaries `monobuild` (the daemon) and `mb-cli` (the client) into `$(go env GOPATH)/bin`, normally `~/go/bin`. Make sure that this folder is in your `PATH`:

```sh
command -v monobuild mb-cli
```

## 2. Write the daemon configuration

The daemon reads `~/Library/Application Support/monobuild/daemon.json`. Create the folder and the file:

```sh
mkdir -p ~/Library/Application\ Support/monobuild
cat > ~/Library/Application\ Support/monobuild/daemon.json <<'JSON'
{
  "allowedRoots": [
    "~/src"
  ],
  "web": {
    "listen": "127.0.0.1:7781"
  }
}
JSON
```

- `allowedRoots`: folders that can contain workspaces; default: your home folder
- `web.listen`: the web UI, only on this machine

Change `allowedRoots` to the folders where your repositories are. The daemon refuses builds in other folders.

## 3. Install and start the service

Run this in a shell that has the `PATH` that your builds need (for example with your tools and mise):

```sh
monobuild install
```

The service gets the `PATH` of this shell. If you change your `PATH` later, run `monobuild install` again.

The command writes `~/Library/LaunchAgents/com.github.monobuild.daemon.plist` and starts the agent. launchd starts it again at each login and after a crash.

## 4. Check the daemon

```sh
monobuild status
```

The output must show that the service runs, and `web UI http://127.0.0.1:7781`. If not, read the log:

```sh
tail -n 50 ~/Library/Logs/monobuild/daemon.log
```

## 5. Open the web UI

Open <http://127.0.0.1:7781> in your browser. The overview shows the running builds and the history of the last 7 days.

## 6. Run a build

In a repository in one of the `allowedRoots`:

```sh
cd ~/src/my-repo
mb-cli --daemon
```

The CLI shows the output, and the web UI shows the build with its graph and the live output of each configuration. Ctrl+C in the CLI cancels the build.

If the repository has a mise configuration, run `mise trust` in it first. The daemon refuses an untrusted mise configuration.

## 7. Change the configuration

Edit `daemon.json`, then restart the service:

```sh
monobuild install
```

`install` replaces the installed agent, so this is also the restart.

## 8. Remove the service

```sh
monobuild uninstall
```

This stops the agent and removes the plist. The history stays in `~/Library/Application Support/monobuild/history`; delete that folder if you do not need it.

## Problems

| Symptom | Cause and fix |
|---|---|
| `daemon not reachable` | The service does not run. Look at `monobuild status` and the log. |
| The build cannot find a tool | The service has an old `PATH`. Run `monobuild install` in a shell with the correct `PATH`. |
| `... is not inside an allowed root` | The repository is not below `allowedRoots`. Add its folder and restart. |
| `web.listen ... only localhost addresses` | `web.listen` is not a localhost address. For other devices, use [the Tailscale guide](macos-tailscale.md). |
