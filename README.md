# MacHarbor

MacHarbor turns a Mac into a home server you manage from the browser. It is a small
Go program with a built-in web panel in the spirit of Proxmox: one view of the Mac
and everything running on it, with containers, Compose projects and Linux machines
through [OrbStack](https://orbstack.dev).

> **Status: early (0.x).** It runs day to day on the author's Mac mini, but expect
> rough edges and breaking changes between minor versions.

## Features

- **Overview**: the Mac's CPU, memory, disk and network, and every container,
  Compose project and Linux machine in one tree, updated live.
- **Create**: containers (image, ports, environment, volumes, restart policy),
  Compose projects (paste a `compose.yaml`) and OrbStack Linux machines.
- **Manage**: start, stop, restart and delete, with logs for containers.
- **Charts**: CPU, memory and network history for the host and each workload
  (last hour, day or week), kept across restarts.
- **Console**: a terminal in the browser for any running container or machine,
  behind its own login (see [Console](#console)).
- **Secure by default**: HTTPS with a self-signed certificate, one administrator
  account, login rate limiting, and access from your local network only unless
  you allow Tailscale.

Planned: a shell on the Mac itself, full virtual machines (Tart, then QEMU),
a "server mode" that tunes macOS for always-on use, and an installer.

## Requirements

- macOS on Apple Silicon or Intel
- [OrbStack](https://orbstack.dev) installed and running
- To build from source: Go 1.27 or later and Node.js 22.12 or later

## Install

On Apple Silicon (on an Intel Mac, use `macharbor-darwin-amd64` instead):

```sh
mkdir -p ~/macharbor && cd ~/macharbor
base=https://github.com/hundajejlols/macharbor/releases/latest/download
curl -fsSLO "$base/macharbor-darwin-arm64"
curl -fsSLO "$base/SHA256SUMS"
shasum -a 256 -c SHA256SUMS --ignore-missing   # must print "OK"
mv macharbor-darwin-arm64 macharbor && chmod +x macharbor
```

If you download the binary with a browser from
[Releases](https://github.com/hundajejlols/macharbor/releases) instead, macOS
quarantines it because it is not notarized yet; clear that once with
`xattr -d com.apple.quarantine ~/macharbor/macharbor`.

Or build it yourself:

```sh
git clone https://github.com/hundajejlols/macharbor.git
cd macharbor
make build        # builds the panel and ./macharbor
```

## First start

```sh
~/macharbor/macharbor admin set-password --user admin   # asks for the password
~/macharbor/macharbor serve
```

Open `https://<your-mac>.local:8443` and log in. The certificate is self-signed,
so the browser warns once. Data (the
administrator password hash, the certificate, metric history and console logins)
lives in `~/Library/Application Support/MacHarbor`.

`serve` flags:

| Flag | Default | Meaning |
| --- | --- | --- |
| `--listen` | `:8443` | address and port |
| `--data-dir` | `~/Library/Application Support/MacHarbor` | data directory |
| `--allow-tailscale` | off | also accept connections from your Tailscale network |
| `--console-idle` | `15m` | close a console after this long without input or output (minimum `30s`) |

Only clients on your local network (and, with `--allow-tailscale`, your tailnet)
can reach the panel. Do not expose the port to the internet.

## Security model

- **The panel account is as powerful as your Mac user.** It can create containers
  that mount any folder of the Mac and run any Compose file, so anyone who logs in
  can read and change your files. Use a strong password and do not share the
  account.
- **Network access is decided by the client's address.** MacHarbor accepts
  connections only from local-network addresses (and Tailscale with
  `--allow-tailscale`). Behind a reverse proxy or tunnel (Caddy, nginx,
  Cloudflare Tunnel, …) every request comes from the proxy's local address, so
  that check no longer protects you. Do not put MacHarbor behind a proxy that is
  reachable from the internet; use Tailscale or another VPN for remote access.
- **Consoles have their own login** (see [Console](#console)), but a console still
  needs a logged-in panel session first.

Report security problems privately as described in [SECURITY.md](SECURITY.md).

## Start at login

The launchd scripts are part of every release. `macharbor-launchd-install.sh`
installs MacHarbor as a launchd user agent: it starts `macharbor serve` when
you log in and starts it again within 10 seconds if it exits with an error (a
crash, a port in use, no password set yet):

```sh
cd ~/macharbor
base=https://github.com/hundajejlols/macharbor/releases/latest/download
curl -fsSLO "$base/macharbor-launchd-install.sh"
curl -fsSLO "$base/macharbor-launchd-uninstall.sh"
shasum -a 256 -c SHA256SUMS --ignore-missing   # must print "OK" for each file
sh macharbor-launchd-install.sh "$HOME/macharbor/macharbor" --allow-tailscale
```

In a clone of the repository the same scripts are `deploy/launchd/install.sh`
and `deploy/launchd/uninstall.sh`.

Use absolute paths in flags such as `--data-dir`. Running the script again
replaces the installed agent.

- Status: `launchctl print gui/$(id -u)/com.macharbor.serve`
- Restart (for example after `macharbor admin set-password` or a new binary):
  `launchctl kickstart -k gui/$(id -u)/com.macharbor.serve`
- Remove: `sh ~/macharbor/macharbor-launchd-uninstall.sh`
- Log: `macharbor.log` next to the binary. It is not rotated.

A clean stop (`kill <pid>`, `launchctl kill TERM …`) is not restarted: MacHarbor
stays down until the next login or a `kickstart`. macOS lists the agent under
System Settings → General → Login Items & Extensions; switching it off there
disables it.

To come back on its own after a reboot or power loss, with nobody at the Mac:

- turn on automatic login for this user (System Settings → Users & Groups →
  Automatically log in as; FileVault must be off);
- on a Mac mini, turn on "Start up automatically after a power failure"
  (System Settings → Energy);
- let OrbStack start at login (OrbStack → Settings → General).

Automatic login leaves the Mac's own screen unlocked for anyone who can touch it;
that is the trade-off of an unattended home server. MacHarbor runs as a user
agent, not a system daemon, because OrbStack only runs inside a logged-in user
session.

## Console

The Console tab opens a shell inside a running container or Linux machine, in the
browser. Only logged-in panel users can open one, and at most 8 consoles can be
open at once. A console closes after 15 minutes without input or output (see
`--console-idle`). Console input and output are never logged; the log only
records when a console opens and closes.

Every console asks for a login before the shell starts:

- **Machines created in the panel** show the machine's own Linux login, with the
  user and password from the create form. MacHarbor sets that password inside the
  machine and does not keep it.
- **Containers and Compose projects** show a login prompt drawn by MacHarbor, with
  the user and password from the create form. Only a bcrypt hash is kept, in
  `console-logins.json` in the data directory. The shell itself runs as the
  image's default user.
- **Everything else** (objects created before or outside MacHarbor) asks for the
  panel account.

The MacHarbor prompt closes the session after 3 failed attempts, has a per-IP
limit, and must be completed within 60 seconds. Linux logins follow the machine's
own rules. To give an existing object its own login, or to change or remove one,
use the "Console login" box on its Summary tab; this asks for the panel password.

## Development

```sh
make build   # panel + binary, version from `git describe`
make test    # Go and panel tests
make vet     # go vet and gofmt
```

During panel work, `cd web && npm run dev` serves the panel with hot reload and
sends API calls to a running MacHarbor (`MACHARBOR_URL`, default
`https://127.0.0.1:8443`).

The code: `cmd/macharbor` (the command), `internal/api` (HTTP API and console),
`internal/orbstack` (the OrbStack engine), `internal/auth`, `internal/metrics`,
`internal/netx` (TLS and network access rules), `web/` (Svelte panel, embedded in
the binary).

## Author and license

MacHarbor is written by Arkadiusz Matuszewski
([@hundajejlols](https://github.com/hundajejlols)) and released under the
[MIT license](LICENSE).
