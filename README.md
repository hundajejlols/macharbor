<div align="center">

<img src="web/public/favicon.svg" alt="" width="88" height="88">

# MacHarbor

**Turn a Mac mini, or any other Mac, into a home server you manage from the browser.**

Containers, Compose projects and Linux machines from [OrbStack](https://orbstack.dev),
with live charts of the Mac itself, in one self-hosted web panel: a free,
open-source, Proxmox-style dashboard for macOS.

[![Latest release](https://img.shields.io/github/v/release/hundajejlols/macharbor?label=release)](https://github.com/hundajejlols/macharbor/releases/latest)
[![CI](https://github.com/hundajejlols/macharbor/actions/workflows/ci.yml/badge.svg)](https://github.com/hundajejlols/macharbor/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![macOS](https://img.shields.io/badge/macOS-Apple%20Silicon%20%7C%20Intel-lightgrey?logo=apple)

[Quick start](#quick-start) ·
[Features](#features) ·
[Comparison](#how-it-compares) ·
[Security](#security) ·
[Start at login](#start-at-login) ·
[Backups](#backups) ·
[Updating](#updating) ·
[Console](#console) ·
[FAQ](#faq) ·
[Development](#development)

</div>

> [!NOTE]
> MacHarbor is young (0.x). It runs day to day on the author's Mac mini, but
> expect rough edges, and breaking changes between minor versions.

## Features

| | |
| --- | --- |
| 📊 **Overview** | CPU, memory, disk and network of the Mac, and every container, Compose project and Linux machine with its port and state, in one list with persistent Proxmox-style numeric IDs (`100`, `101`, …), updated live. |
| ➕ **Create** | Containers (image, ports, environment, volumes, restart policy), Compose projects (paste a `compose.yaml`) and OrbStack Linux machines. |
| 🔁 **Manage** | Start, stop, restart and delete, also a whole Compose project at once, with logs for containers. |
| 📈 **Charts** | CPU, memory and network history for the Mac and for each workload, over the last hour, day or week, kept across restarts. |
| 🖥️ **Console** | A terminal in the browser for the Mac itself (the **Shell** tab of the overview) and any running container or machine, behind its own login, plus `mhb enter` from the shell. |
| 💾 **Backups** | Back up a container, a Compose project or a Linux machine with one click, with its data, and restore it as a copy or in place of the current one. By hand, or every day for everything that runs. |
| 🔒 **Secure by default** | HTTPS, one administrator account, login rate limiting, and access from your local network only (Tailscale if you allow it). |

**Planned:** full virtual machines (Tart, then QEMU),
a "server mode" that tunes macOS for always-on use, and an installer.

## How it compares

Other projects also turn a Mac into a server. As of December 2026:

| | MacHarbor | [Proxmacs](https://github.com/buldezir/proxmacs) | [Udon](https://udon.sh) |
| --- | --- | --- | --- |
| **Runs** | Containers, Compose projects and Linux machines, through OrbStack | Full Linux and macOS virtual machines, through Tart (QEMU on Linux) | Containers (Apple's container engine or OrbStack), Linux virtual machines, a catalog of apps |
| **Macs** | Apple Silicon and Intel | Apple Silicon, macOS 26 or later, or a Mac that runs Linux | Apple Silicon, macOS 26 or later |
| **Backups** | Containers, Compose projects and Linux machines, by hand or once a day, to a folder or drive | Virtual machines, by hand or on a schedule, to a drive, a network share or Proxmox Backup Server | See its site |
| **Price** | Free, MIT license | Free, AGPL-3.0 license | Paid, one-time license after a free trial |

- **Choose MacHarbor** for Docker containers, Compose projects and light Linux
  machines in one panel, or if your Mac has an Intel processor.
- **Choose Proxmacs** for full virtual machines with offsite backups.
- **Choose Udon** for an app catalog, file sharing or an AI assistant.

## Quick start

**You need** a Mac (Apple Silicon or Intel) with [OrbStack](https://orbstack.dev)
installed and running.

**1. Download** the latest release and check it. On an Intel Mac, replace
`arm64` with `amd64`.

```sh
mkdir -p ~/macharbor && cd ~/macharbor
base=https://github.com/hundajejlols/macharbor/releases/latest/download
curl -fsSLO "$base/macharbor-darwin-arm64"
curl -fsSLO "$base/SHA256SUMS"
shasum -a 256 -c SHA256SUMS --ignore-missing   # must print "OK"
mv macharbor-darwin-arm64 macharbor && chmod +x macharbor
```

**2. Start MacHarbor.**

```sh
~/macharbor/macharbor serve
```

**3. Finish the setup in the browser.** It opens by itself on the first start
and asks for a username and password, checks OrbStack, and lets you choose who
can reach the panel and whether MacHarbor starts when you log in. For a Mac
without a screen, open one of the links that the terminal prints on another
computer. The certificate is self-signed, so the browser warns once; accept it
to continue.

Later, open **`https://<your-mac>.local:8443`** (or `https://localhost:8443` on
the Mac itself). To skip the setup, set the password in the terminal first:
`~/macharbor/macharbor admin set-password --user admin`.

<details>
<summary><b>Downloaded with a browser instead?</b></summary>

macOS quarantines files downloaded by a browser, and the binary is not notarized
yet, so it refuses to open. Clear the flag once:

```sh
xattr -d com.apple.quarantine ~/macharbor/macharbor
```

</details>

<details>
<summary><b>Build from source</b></summary>

You need Go 1.27 or later and Node.js 22.12 or later.

```sh
git clone https://github.com/hundajejlols/macharbor.git
cd macharbor
make build        # builds the panel and ./macharbor
```

</details>

### Options

| `serve` flag | Default | Meaning |
| --- | --- | --- |
| `--listen` | `:8443` | Address and port to listen on. |
| `--data-dir` | `~/Library/Application Support/MacHarbor` | Password hash, certificate, metric history, console logins and settings. |
| `--allow-tailscale` | your choice in the setup, else off | Also accept connections from your Tailscale network. `--allow-tailscale=false` turns it off. |
| `--console-idle` | `15m` | Close a console after this long without input or output (minimum `30s`). |
| `--no-update-check` | off | Do not ask GitHub once a day whether a newer release exists. |

Other commands: `macharbor version`, `macharbor update` (see [Updating](#updating)) and
`macharbor admin set-password --user <name>`.
After changing the password, restart MacHarbor.

## Security

> [!IMPORTANT]
> The panel account is as powerful as your Mac user. Anyone who logs in can
> create containers that mount any folder of the Mac, so they can read and
> change your files. Use a strong password and do not share the account.

- **Local network only.** MacHarbor accepts connections only from local-network
  addresses, plus your tailnet if you allow it. Do not expose the port
  to the internet.
- **No public reverse proxy.** Behind a proxy or tunnel (Caddy, nginx,
  Cloudflare Tunnel, …) every request comes from the proxy's local address, so
  the network check no longer protects you. For remote access, use Tailscale or
  another VPN.
- **The first setup needs a one-time code** from the terminal, so nobody else in
  your network can claim a new server.
- **Consoles have their own login**, and still need a logged-in panel session
  first.

Report security problems privately, as described in [SECURITY.md](SECURITY.md).

## Start at login

The setup does this for you if you leave "Start MacHarbor when I log in to this
Mac" on. It installs a launchd user agent, which starts `macharbor serve` when
you log in, and starts it again within 10 seconds if it exits with an error (a
crash, a port in use).

To install it later, or to change its `serve` flags, use the scripts that come
with every release:

```sh
cd ~/macharbor
base=https://github.com/hundajejlols/macharbor/releases/latest/download
curl -fsSLO "$base/macharbor-launchd-install.sh"
curl -fsSLO "$base/macharbor-launchd-uninstall.sh"
shasum -a 256 -c SHA256SUMS --ignore-missing   # must print "OK" for each file
sh macharbor-launchd-install.sh "$HOME/macharbor/macharbor" --allow-tailscale
```

Pass any `serve` flags after the binary, with absolute paths. Running the script
again replaces the installed agent. In a clone of the repository the scripts are
`deploy/launchd/install.sh` and `deploy/launchd/uninstall.sh`.

| Task | Command |
| --- | --- |
| Status | `launchctl print gui/$(id -u)/com.macharbor.serve` |
| Restart (new password or binary) | `launchctl kickstart -k gui/$(id -u)/com.macharbor.serve` |
| Remove | `sh ~/macharbor/macharbor-launchd-uninstall.sh` (download it as above) |
| Log | `~/macharbor/macharbor.log` (not rotated) |

A clean stop (`kill <pid>`) is not restarted: MacHarbor stays down until the next
login or a `kickstart`. macOS lists the agent under System Settings → General →
Login Items & Extensions; switching it off there disables it.

<details>
<summary><b>Run unattended, with nobody at the Mac</b></summary>

To come back on its own after a reboot or a power loss:

- turn on automatic login for this user (System Settings → Users & Groups →
  Automatically log in as; FileVault must be off);
- on a Mac mini, turn on "Start up automatically after a power failure"
  (System Settings → Energy);
- let OrbStack start at login (OrbStack → Settings → General).

Automatic login leaves the Mac's own screen unlocked for anyone who can touch it;
that is the trade-off of an unattended home server. MacHarbor runs as a user
agent, not a system daemon, because OrbStack only runs inside a logged-in user
session.

</details>

## Backups

**Back up now**, next to each container and machine, copies the object with its
data into a folder of the Mac. A container of a Compose project backs up the
whole project.

- **What is copied:** the settings, the files changed inside the container, the
  volumes, and the Mac folders you tick. Folders over 5 GB start unticked, so a
  film library is not copied by accident; the choice is remembered. A Linux
  machine is always copied whole.
- **While it runs**, the container stops, so that its data is complete and
  consistent, and starts again by itself.
- The page of an app shows its latest backups, with **Restore**. The **Backups** tab of
  the overview lists all of them, and has **Restore** and **Delete**. It also shows the folder, `~/MacHarbor Backups` at first. **Change** it to a folder on
  an external drive: a backup on the same disk helps after a mistake, not when
  the disk fails.
- **Restore as a copy** makes a new object next to the current one and does not
  start it. **Replace** puts the backup in place of the current object, after
  backing up the current state.

**Automatic backups**, on the same page and off at first, back up everything that
is running, every day at the time you choose, and keep the last 7 of each object,
or another number. A run that the Mac slept through starts when it wakes up. Only
automatic backups are ever deleted, and at least 5 GB of the disk stays free. The
page shows what went wrong in the last run.

<details>
<summary><b>What to know before you rely on it</b></summary>

- Backups are not encrypted and contain the passwords in your apps' settings.
  Only your Mac user can read the folder, but an external drive may not enforce
  that.
- Every backup is a full copy, so seven backups of a 2 GB app can take up to 14 GB.
- The daily run leaves out what is stopped, and containers started with `--rm`.
- A copy uses the same ports as the original, so the two cannot run at the same
  time, and it does not start by itself after a reboot.
- Containers started with `--rm` cannot be backed up, because stopping deletes
  them. System paths and sockets, such as the Docker socket, are not copied.
- A project's Compose file is copied, its `.env` file is not. The values it gave
  to the containers are in the backup.
- Console logins are not copied; a restored copy uses the panel account.
- Images that can be downloaded again are not copied. An image built on this Mac
  is.
- Each backup is a folder of compressed `tar` files, so the data can also be unpacked
  without MacHarbor.

</details>

## Updating

MacHarbor never updates itself: you start every update, in the panel or in the
terminal. Both check the project's signature and the checksum before they replace
the binary, and keep the previous version. Containers and machines keep running.

**In the panel**, a badge next to the version shows when a newer release is
available. Click it to read what changed, then click **Update**. MacHarbor
installs the release and keeps running the old version until you click
**Restart**, now or later. The restart signs everyone out, closes open consoles
and cancels anything being created at that moment.

**In the terminal:**

```sh
~/macharbor/macharbor update
```

It shows what changed and asks before it downloads anything. Then restart
MacHarbor; the command prints how.

| Command | What it does |
| --- | --- |
| `macharbor update` | Install the latest release after a yes/no question. |
| `macharbor update --check` | Only tell whether a newer release exists: exit code `10` if so, `0` if not, `1` on an error. |
| `macharbor update --rollback` | Go back to the version before the last update, kept as `macharbor.old`. |

`--yes` skips the question, for scripts. `serve --no-update-check` turns off the
daily check behind the badge, and with it the panel's **Update** button;
`macharbor update` still works.

If the panel does not come back after an update, look at the log and run
`~/macharbor/macharbor update --rollback` on the Mac, then start MacHarbor again.

**From 0.1.3 or older:** these versions have no `update` command. Download the new
binary once by hand, as in the [quick start](#quick-start), and restart MacHarbor.

## Console

The **Shell** tab on the Node page opens a login shell on the Mac itself, and the
**Console** tab opens a shell inside a running container or Linux machine, right
in the browser. Every console asks for a login before the shell starts:

| Target | Login |
| --- | --- |
| The Mac itself (the **Shell** tab of the overview) | The panel account. |
| Machine created in the panel | The machine's own Linux login, with the user and password from the create form. MacHarbor sets that password inside the machine and does not keep it. |
| Container or Compose project created in the panel | A login prompt drawn by MacHarbor, with the user and password from the create form. Only a bcrypt hash is kept. The shell runs as the image's default user. |
| A container created without a console login, and anything created outside MacHarbor | The panel account. |

To give an existing object its own login, or to change or remove one, use the
**Console login** section on its Summary tab.

### Entering from the shell (`mhb`)

Every container and Linux machine gets a persistent numeric ID (`100`, `101`, …)
shown in the panel. Use `mhb` to list them or attach to a running shell:

```sh
mhb ls                # list objects with their ID, type, state and name
mhb enter 101         # attach by numeric ID
mhb enter <name>      # or by name
```

Inside the **Shell** tab of the overview, `mhb` is automatically available on `PATH`. To use it
from regular macOS Terminal or SSH sessions, create a symlink to `macharbor`:

```sh
ln -sf /path/to/macharbor /usr/local/bin/mhb
```

<details>
<summary><b>Limits and logging</b></summary>

- At most 8 consoles are open at once.
- A console closes after 15 minutes without input or output (`--console-idle`).
- The MacHarbor login prompt closes after 3 failed attempts, has a per-address
  limit, and must be completed within 60 seconds. Linux logins follow the
  machine's own rules.
- Console input and output are never logged; the log only records when a console
  opens and closes.
- Console logins are kept in `console-logins.json` in the data directory.

</details>

## FAQ

### How do I use a Mac mini as a home server?

1. Install [OrbStack](https://orbstack.dev), which runs the containers and Linux
   machines.
2. Install MacHarbor with the [quick start](#quick-start) and open the panel from
   any computer on your network.
3. Set it to [start at login](#start-at-login). The same section lists the
   settings that bring the Mac back on its own after a reboot or a power loss.
4. Keep the Mac awake: in System Settings → Energy, turn on "Prevent automatic
   sleeping when the display is off".

Then create containers, Compose projects and Linux machines in the panel.

### Is there a Proxmox for Mac?

Proxmox VE is an operating system of its own and does not run on macOS.
MacHarbor brings a similar way of working to a Mac without replacing macOS: a
list of objects with numeric IDs, live charts and consoles in the browser. It
manages containers and Linux machines, not full virtual machines yet; those are
planned.

### Can I run Docker containers and Compose projects on it?

Yes, anything OrbStack can run. Create a container from an image, or paste a
`compose.yaml`. Containers that already exist in OrbStack show up as well.

### Does it work on a Mac Studio, an iMac or a MacBook?

Yes, on any Apple Silicon or Intel Mac that runs OrbStack. The Mac has to stay
awake and logged in, so a desktop Mac is the easier choice.

### Can I reach it away from home?

Yes, over [Tailscale](https://tailscale.com) if you allow it in the setup or with
`--allow-tailscale`, or through another VPN into your home network. Do not expose
the panel to the internet; see [Security](#security).

### Is it free?

MacHarbor is free and open source under the MIT license. OrbStack is a separate
product: free for personal, non-commercial use and
[paid for commercial use](https://orbstack.dev/pricing).

## Development

```sh
make build   # panel and binary, version from `git describe`
make test    # Go and panel tests
make vet     # go vet and gofmt
```

While working on the panel, `cd web && npm run dev` serves it with hot reload and
sends API calls to a running MacHarbor (`MACHARBOR_URL`, default
`https://127.0.0.1:8443`).

| Path | Contents |
| --- | --- |
| `cmd/macharbor` | The command line |
| `internal/api` | HTTP API and console |
| `internal/orbstack` | The OrbStack engine |
| `internal/backup`, `internal/dockerapi` | Backups, and the client for OrbStack's Docker API |
| `internal/auth`, `internal/metrics` | Sessions and metric history |
| `internal/netx` | TLS and network access rules |
| `web/` | The Svelte panel, embedded in the binary |

Changes are listed in [CHANGELOG.md](CHANGELOG.md).

## License

MacHarbor is written by Arkadiusz Matuszewski
([@hundajejlols](https://github.com/hundajejlols)) and released under the
[MIT license](LICENSE).
