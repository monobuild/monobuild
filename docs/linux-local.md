# The monobuild web UI on Linux, only on this machine

This guide installs the build daemon as a systemd user service and opens its web UI on `http://127.0.0.1:7781`. The web UI has no login, so it accepts only localhost addresses.

## What you need

- Linux with systemd and a user account.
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

The daemon reads `~/.config/monobuild/daemon.json` (or `$XDG_CONFIG_HOME/monobuild/daemon.json`). Create the folder and the file:

```sh
mkdir -p ~/.config/monobuild
cat > ~/.config/monobuild/daemon.json <<'JSON'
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

The command writes `~/.config/systemd/user/monobuild.service`, enables it and starts it. systemd starts it again after a crash.

## 4. Keep the daemon running without a login (optional)

A user service stops when you log out, and starts only when you log in. To run it from boot to shutdown, for example on a build server:

```sh
loginctl enable-linger "$USER"
```

## 5. Check the daemon

```sh
monobuild status
```

The output must show that the service runs, and `web UI http://127.0.0.1:7781`. If not, read the log:

```sh
journalctl --user -u monobuild -n 50
```

## 6. Open the web UI

On this machine, open <http://127.0.0.1:7781> in your browser. The overview shows the running builds and the history of the last 7 days.

On a server without a desktop, open an SSH tunnel from your computer, and then open <http://127.0.0.1:7781> on your computer:

```sh
ssh -N -L 7781:127.0.0.1:7781 user@server
```

For access without a tunnel, use [the Tailscale guide](linux-tailscale.md).

## 7. Run a build

In a repository in one of the `allowedRoots`:

```sh
cd ~/src/my-repo
mb-cli --daemon
```

The CLI shows the output, and the web UI shows the build with its graph and the live output of each configuration. Ctrl+C in the CLI cancels the build.

If the repository has a mise configuration, run `mise trust` in it first. The daemon refuses an untrusted mise configuration.

## 8. Change the configuration

Edit `daemon.json`, then restart the service:

```sh
monobuild install
```

`install` replaces the installed service, so this is also the restart. `systemctl --user restart monobuild` also works.

## 9. Remove the service

```sh
monobuild uninstall
```

This stops and disables the service and removes the unit file. The history stays in `~/.local/state/monobuild/history`; delete that folder if you do not need it. If you turned on linger only for monobuild, turn it off with `loginctl disable-linger "$USER"`.

## Problems

| Symptom | Cause and fix |
|---|---|
| `daemon not reachable` | The service does not run. Look at `monobuild status` and the log. Over SSH without linger, the service stops when your last session ends. |
| `Failed to connect to bus` | The shell has no user session bus, for example after `su`. Log in directly or over SSH as the user. |
| The build cannot find a tool | The service has an old `PATH`. Run `monobuild install` in a shell with the correct `PATH`. |
| `... is not inside an allowed root` | The repository is not below `allowedRoots`. Add its folder and restart. |
| `web.listen ... only localhost addresses` | `web.listen` is not a localhost address. For other devices, use an SSH tunnel or [the Tailscale guide](linux-tailscale.md). |
