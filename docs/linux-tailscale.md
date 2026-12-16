# The monobuild web UI on Linux, on your tailnet

This guide serves the web UI of the build daemon on your tailnet, at `https://<name>.<tailnet>.ts.net`, with a certificate from Tailscale. The daemon joins the tailnet as its own node: it does not need `tailscaled` on this machine, and it does not need root, also not for port 443.

The web UI is reachable from all devices in your tailnet, not from the public internet. It only shows builds; it cannot start or cancel them. Builds still come over the local socket (or the remote TLS listener).

You choose one of two logins:

- **owner:** only the Tailscale user who owns the node gets in, without a login page. Good for a tailnet that only you use.
- **oidc:** users log in with your OpenID Connect provider, and must be in a group. Good when other people use the tailnet.

## What you need

- The steps 1 to 3 of [the local guide](linux-local.md): monobuild installed, `daemon.json`, the service. The local `web.listen` is optional.
- A Tailscale account with a tailnet.
- For **oidc**: an OpenID Connect provider where you can add an app.

## 1. Prepare the tailnet

In the [Tailscale admin console](https://login.tailscale.com/admin/dns):

1. Turn on **MagicDNS**.
2. Turn on **HTTPS Certificates**.

Note the name of your tailnet, for example `example-tailnet.ts.net`.

## 2. Choose a node name

Choose a name for the daemon in the tailnet, for example `monobuild`. It must be free in your tailnet: letters, digits and `-`, at most 63 characters. There is no default; the daemon does not start without it.

The web UI address is then `https://monobuild.example-tailnet.ts.net`.

## 3. Create an auth key (optional)

Without an auth key, the daemon log shows a login URL at the first start, and you open it in a browser. With an auth key, the node logs in by itself.

1. In the admin console, open **Settings > Keys > Generate auth key**.
2. Do not set tags for the **owner** login: a tagged node has no owner, and the daemon refuses it. Do not make the key ephemeral: an ephemeral node is removed when it is offline.
3. Save the key in a file that only you can read:

```sh
umask 077
printf '%s\n' 'tskey-auth-...' > ~/.config/monobuild/ts-authkey
```

The key is only needed for the first start. After that, the node uses its state.

## 4. Configure the login

Replace `~/.config/monobuild/daemon.json` with one of the two variants. Keep your `allowedRoots`; `web.listen` is optional.

### Variant A: owner

```json
{
  "allowedRoots": [
    "~/src"
  ],
  "web": {
    "listen": "127.0.0.1:7781",
    "tailscale": {
      "enabled": true,
      "hostname": "monobuild",
      "auth": "owner",
      "authKeyFile": "~/.config/monobuild/ts-authkey"
    }
  }
}
```

- `web.listen`: optional: the local web UI without login
- `web.tailscale.authKeyFile`: leave it out without an auth key

### Variant B: oidc

1. At your OpenID Connect provider, add an app (a confidential client) with the redirect URI `https://monobuild.example-tailnet.ts.net/auth/callback`. Allow the scopes `openid email profile groups`.
2. Note the **client ID** that the provider generated. With many providers it is not the app name.
3. Save the client secret in a file that only you can read:

```sh
umask 077
printf '%s\n' '<client secret>' > ~/.config/monobuild/oidc-secret
```

4. Put your user into the group `monobuild` at the provider, or choose another group below.
5. Write `daemon.json`:

```json
{
  "allowedRoots": [
    "~/src"
  ],
  "web": {
    "listen": "127.0.0.1:7781",
    "oidc": {
      "issuer": "https://auth.example.com",
      "clientID": "<client ID>",
      "clientSecretFile": "~/.config/monobuild/oidc-secret",
      "group": "monobuild"
    },
    "tailscale": {
      "enabled": true,
      "hostname": "monobuild",
      "auth": "oidc",
      "authKeyFile": "~/.config/monobuild/ts-authkey"
    }
  }
}
```

- `web.listen`: optional: the local web UI without login
- `web.oidc.group`: "" lets each user of the provider in
- `web.tailscale.authKeyFile`: leave it out without an auth key

## 5. Restart the service

```sh
monobuild daemon install
```

On a server, turn on linger, so that the node stays in the tailnet without a login: `loginctl enable-linger "$USER"`.

The builds over the socket work at once; the node joins the tailnet in the background.

## 6. Log in the node (only without an auth key)

Find the login URL in the log and open it:

```sh
journalctl --user -u monobuild | grep -i "login.tailscale.com" | tail -n 1
```

## 7. Check the daemon

```sh
monobuild daemon status
```

The output must show `tailnet web UI https://monobuild.example-tailnet.ts.net`. The log (JSON, one record per line) must have a record with `"msg":"web UI on the tailnet"`.

## 8. Open the web UI

Open `https://monobuild.example-tailnet.ts.net` on a device in your tailnet.

- The first request can take some seconds: Tailscale gets the certificate for the name.
- **owner:** the overview opens at once. Other Tailscale users get `forbidden`.
- **oidc:** the login page opens. Click **Log in with single sign-on** and log in at your provider. The overview then shows "signed in as" with your name. The session lasts 12 hours.

## 9. Protect the state

The daemon keeps the node in `~/.local/state/monobuild/tailscale` (or `$XDG_STATE_HOME/monobuild/tailscale`). This folder is the identity of the node in your tailnet: keep it like a private key, and do not copy it to another machine.

## 10. Remove the tailnet web UI

1. Remove the `web.tailscale` part from `daemon.json` (and `web.oidc` if no other listener uses it), then run `monobuild daemon install`.
2. Remove the node in the admin console (**Machines**).
3. Delete `~/.local/state/monobuild/tailscale` and the key and secret files.

## Problems

| Symptom | Cause and fix |
|---|---|
| The daemon does not start: `web.tailscale.hostname must be set` | Set `hostname`; there is no default. |
| `the node is tagged` | The auth key had tags. Use a key without tags, or `auth: oidc`. Delete the `tailscale` folder, remove the node, and start again. |
| The browser waits, or a TLS error | HTTPS Certificates are off, or the first certificate is still coming. Wait some seconds and reload. |
| The node is named `monobuild-1` | A node with the same name already exists. Remove the old node in the admin console, delete the `tailscale` folder, and start again. With **oidc**, the redirect URI must match the name. |
| The provider says the client does not exist | `clientID` is the app name, not the generated client ID. |
| `You are not in the group monobuild.` | Add your user to the group at the provider, or change `group`. |
| `The identity provider cannot be reached.` | The daemon reads the provider at the first login. Check `issuer` and that this machine can reach it. |
