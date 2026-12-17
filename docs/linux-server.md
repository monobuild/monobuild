# monobuild on a Linux server, as a system service

This guide runs the build daemon on a server as a system-wide systemd service, with its own user `monobuild`. It does not use `monobuild install`, which only writes user services.

- Clients on other machines send builds over the **remote TLS listener**, with a token each. They upload their workspace; the server builds it.
- The **web UI** is on the remote listener (login with OpenID Connect or a token) and, optional, on your tailnet.
- To split builds across several servers, set up each one with this guide, then follow [workers.md](workers.md).

All builds run as the user `monobuild`, without isolation between them. A token is the same as a shell on the server as this user: give tokens only to people that you trust with that.

## What you need

- A Linux server with systemd and root access.
- Go 1.27.4 or newer on the machine where you build the binary.
- The tools that your builds need (compilers, mise, ...) on the server.

## 1. Install the binary

Build it (on the server or for its platform), then install it:

```sh
git clone https://github.com/monobuild/monobuild.git
cd monobuild
GOOS=linux GOARCH=amd64 go build -o monobuild ./cmd/monobuild
sudo install -m 0755 monobuild /usr/local/bin/monobuild
```

## 2. Create the user

```sh
sudo useradd --system --home-dir /var/lib/monobuild --shell /usr/sbin/nologin monobuild
```

The builds run as this user, and its home folder `/var/lib/monobuild` keeps the caches of the build tools (for example `~/.cache/go-build`).

## 3. Create a TLS certificate

The remote listener needs a certificate. Use one from your CA, or create a self-signed one; replace `build.example.com` and the IP address with the names of your server:

```sh
sudo mkdir -p /etc/monobuild
sudo openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 825 \
  -subj /CN=build.example.com \
  -addext "subjectAltName=DNS:build.example.com,IP:192.0.2.10" \
  -keyout /etc/monobuild/key.pem -out /etc/monobuild/cert.pem
```

With a self-signed certificate, each client needs a copy of `cert.pem` (not of `key.pem`).

## 4. Create the tokens

Create one token for each client. The command needs no daemon:

```sh
monobuild token laptop
```

It prints the token one time, and the entry for `remote.tokens`. Give the token to the person of the client, and keep the entry for the next step. The role of an entry is `read`, `build` (default) or `admin`.

## 5. Write the configuration

Write `/etc/monobuild/daemon.json`. All folders are under the folders that systemd creates for the service (step 6):

```json
{
  "socket": "/run/monobuild/monobuild.sock",
  "allowedRoots": [
    "/var/lib/monobuild"
  ],
  "environment": {
    "PATH": "/usr/local/bin:/usr/bin:/bin"
  },
  "history": {
    "directory": "/var/lib/monobuild/history"
  },
  "uploads": {
    "directory": "/var/cache/monobuild/uploads"
  },
  "remote": {
    "listen": ":7780",
    "tlsCert": "/etc/monobuild/cert.pem",
    "tlsKey": "/etc/monobuild/key.pem",
    "tokens": [
      {
        "name": "laptop",
        "role": "build",
        "sha256": "0000000000000000000000000000000000000000000000000000000000000000"
      }
    ]
  }
}
```

- `environment.PATH`: the tools of the builds

Then give the files to the service user:

```sh
sudo chown -R root:monobuild /etc/monobuild
sudo chmod 0750 /etc/monobuild
sudo chmod 0640 /etc/monobuild/daemon.json /etc/monobuild/cert.pem
sudo chown monobuild:monobuild /etc/monobuild/key.pem
sudo chmod 0600 /etc/monobuild/key.pem
```

If a build tool is not in `/usr/local/bin`, `/usr/bin` or `/bin`, add its folder to `environment.PATH`. If mise is not installed, the daemon runs without it; with mise, the daemon installs the tools of each workspace as the user `monobuild`.

## 6. Write the systemd unit

Write `/etc/systemd/system/monobuild.service`:

```ini
[Unit]
Description=monobuild build daemon
After=network-online.target
Wants=network-online.target

[Service]
User=monobuild
Group=monobuild
ExecStart=/usr/local/bin/monobuild --daemon-config /etc/monobuild/daemon.json
Restart=on-failure
# folders that systemd creates and gives to the user monobuild
RuntimeDirectory=monobuild
StateDirectory=monobuild
CacheDirectory=monobuild
# the builds can write only to these folders and to a private /tmp
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
```

`ProtectSystem=strict` makes the system read-only for the daemon and its builds, except `/var/lib/monobuild`, `/var/cache/monobuild` and `/run/monobuild`. If a build must write somewhere else, add `ReadWritePaths=` for that folder.

## 7. Start the service

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now monobuild
sudo journalctl -u monobuild -n 30
```

The log (JSON, one record per line) must have the records `"msg":"listening"` with the socket and `"msg":"remote clients and web UI"` with the URL. Open the port `7780/tcp` in the firewall of the server for your clients.

## 8. Connect a client

On the client, install `mb-cli` (`go install ./cmd/mb-cli` in the repository, with the same major version as the server). Keep the token out of the command line, which other users can see:

```sh
export MONOBUILD_CLI_DAEMON_TOKEN=mbt_...
cd ~/src/my-repo
mb-cli --daemon --daemon-address https://build.example.com:7780 --daemon-ca ~/server-cert.pem
```

Leave out `--daemon-ca` if the certificate is from a CA that the client trusts.

To leave out the flags, or to let `mb-cli` choose between several servers, list the server in `client.json` with the token in a file of mode 0600 (see [Several daemons](../README.md#several-daemons)):

```json
{
  "daemons": [
    {"address": "https://build.example.com:7780", "ca": "~/server-cert.pem", "tokenFile": "~/.config/monobuild/build.token"}
  ]
}
```

Then `mb-cli --daemon` is enough.

The client uploads only the files that the server does not have yet. Leave files out with a `.monobuildignore` file (gitignore syntax).

## 9. Open the web UI

Open `https://build.example.com:7780` in a browser and log in with a token. For a login with OpenID Connect instead of tokens, add `web.oidc` to `daemon.json`:

```json
{
  "web": {
    "oidc": {
      "issuer": "https://auth.example.com",
      "clientID": "<client ID>",
      "clientSecretFile": "/etc/monobuild/oidc-secret",
      "redirectURL": "https://build.example.com:7780/auth/callback",
      "group": "monobuild"
    }
  }
}
```

- `web.oidc.clientID`: the client ID that the provider generated for the app

Register the same redirect URI at the provider. Save the client secret in `/etc/monobuild/oidc-secret` with owner `monobuild` and mode 0600, then run `sudo systemctl restart monobuild`.

To serve the web UI on your tailnet too, follow the steps 1 to 4 of [the Tailscale guide](linux-tailscale.md), with these server paths:

- `dir: /var/lib/monobuild/tailscale` (in `web.tailscale`)
- the auth key and the client secret in `/etc/monobuild/`, owner `monobuild`, mode 0600
- the login URL: `sudo journalctl -u monobuild | grep -i login.tailscale.com`

## 10. Run a build on the server itself

The socket has mode 0600 and belongs to `monobuild`, so only that user (and root) can use it. A workspace must be below `allowedRoots` and readable by `monobuild`:

```sh
sudo -u monobuild mb-cli --daemon --daemon-address /run/monobuild/monobuild.sock
```

Run this in the workspace folder.

## 11. Update and remove

- **Update:** install the new binary (step 1), then `sudo systemctl restart monobuild`. Running builds are cancelled.
- **Change the configuration:** edit `daemon.json`, then `sudo systemctl restart monobuild`.
- **Remove:** `sudo systemctl disable --now monobuild`, delete `/etc/systemd/system/monobuild.service` and `/etc/monobuild`, run `sudo systemctl daemon-reload`, and delete `/var/lib/monobuild`, `/var/cache/monobuild` and the user (`sudo userdel monobuild`).

## Problems

| Symptom | Cause and fix |
|---|---|
| The service does not start | Look at `sudo journalctl -u monobuild -n 50`. Often a file in `/etc/monobuild` that `monobuild` cannot read, or an error in `daemon.json`. |
| A build fails with `Read-only file system` | The build writes outside the allowed folders. Add `ReadWritePaths=` to the unit, or change the build. |
| The build cannot find a tool | Add its folder to `environment.PATH` in `daemon.json` and restart. |
| The client: `x509: certificate signed by unknown authority` | Give the client `--daemon-ca` with the `cert.pem` of the server. |
| The client: `UNAUTHENTICATED` | The token is wrong, or its entry is not in `remote.tokens`. |
| The client: `FORBIDDEN` | The role of the token does not allow it (`read` cannot build). |
