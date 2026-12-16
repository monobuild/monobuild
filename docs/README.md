# Guides

Step-by-step guides for the web UI of the monobuild build daemon.

| System | Only on this machine | On your tailnet (Tailscale) |
|---|---|---|
| macOS | [macos-local.md](macos-local.md) | [macos-tailscale.md](macos-tailscale.md) |
| Linux | [linux-local.md](linux-local.md) | [linux-tailscale.md](linux-tailscale.md) |

For a Linux server with a system-wide service, its own user, remote clients and the web UI with a login, see [linux-server.md](linux-server.md).

- **Only on this machine:** the web UI is on `http://127.0.0.1`, without a login. Only the users of this machine can open it.
- **On your tailnet:** the web UI is on `https://<name>.<tailnet>.ts.net`, with a Tailscale certificate. All devices in your tailnet can reach it; the login is either "only the owner of the node" or OpenID Connect. It is not on the public internet.

The guides use the default paths. All settings are in the [README](../README.md#daemon).
