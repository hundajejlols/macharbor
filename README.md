<div align="center">

<img src="web/public/favicon.svg" alt="MacHarbor logo" width="64" height="64">

# MacHarbor

**Proxmox doesn't run on macOS. MacHarbor is a free, open-source web panel for turning a headless Mac mini (or any Mac) into a home server.**

Manage [OrbStack](https://orbstack.dev) containers, Compose projects, Linux machines, and full virtual machines from any browser on your network, with live metrics, built-in backups, and in-browser consoles.

[![Latest release](https://img.shields.io/github/v/release/hundajejlols/macharbor?label=release)](https://github.com/hundajejlols/macharbor/releases/latest)
[![CI](https://github.com/hundajejlols/macharbor/actions/workflows/ci.yml/badge.svg)](https://github.com/hundajejlols/macharbor/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![macOS](https://img.shields.io/badge/macOS-Apple%20Silicon%20%7C%20Intel-lightgrey?logo=apple)

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/overview-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/overview-light.png">
  <img src="docs/images/overview-light.png" alt="MacHarbor overview showing a headless Mac mini's live CPU, memory, disk, and network usage, apps with ports and actions, numbered sidebar, and history charts">
</picture>

</div>

> [!NOTE]
> MacHarbor is in active `0.x` development. It runs day to day on the author's
> headless Mac mini, though rough edges and breaking changes between minor
> versions should be expected.

## Quick start

**Requires** only a Mac. The setup installs [OrbStack](https://orbstack.dev) and
the rest for you on Apple Silicon with macOS 15 or newer. On an Intel Mac it links
to the download pages of OrbStack and Tailscale instead.

**1. Download** the latest release and verify its checksum (for an Intel Mac,
replace `arm64` with `amd64`):

```sh
mkdir -p ~/macharbor && cd ~/macharbor
base=https://github.com/hundajejlols/macharbor/releases/latest/download
curl -fsSLO "$base/macharbor-darwin-arm64"
curl -fsSLO "$base/SHA256SUMS"
shasum -a 256 -c SHA256SUMS --ignore-missing   # must print "OK"
mv macharbor-darwin-arm64 macharbor && chmod +x macharbor
```

**2. Start MacHarbor:**

```sh
~/macharbor/macharbor serve
```

**3. Finish the setup in your browser.** On the first run MacHarbor opens a guide
with five steps. Everything after the first one can be skipped and done later in
the panel:

| Step | What happens |
| --- | --- |
| **Account** | You create the login for the panel. |
| **Server** | One click prepares the Mac to run all day: no sleep, start after a power failure, SSH and more. Or answer a question for each. |
| **Programs** | A button each for Homebrew, OrbStack, Tailscale, Tart and QEMU. Take what you need. |
| **Access** | Home network only, or also your own devices over Tailscale. |
| **Start** | MacHarbor starts at login. Then, if you like, it restarts the Mac and shows what came back by itself. |

On a **headless Mac mini**, open one of the setup links printed in the terminal
from another computer. The browser warns once that the connection is not private,
because MacHarbor signs its own certificate. In Safari choose **Show Details**, then
**visit this website**; in Chrome choose **Advanced**, then **Proceed**.

When macOS needs your Mac password, it asks in a window on the Mac's own screen,
never in the browser; without a screen, the page gives you a command for SSH.

After setup, open **`https://<your-mac>.local:8443`** (or
`https://localhost:8443` locally). To skip the browser wizard, set a password in
the terminal first: `~/macharbor/macharbor admin set-password --user admin`.

**4. Install your first app.** With OrbStack running, click the shop icon in the top
bar, pick an app such as Jellyfin, and click **Install**.

See the [Headless Mac mini & start at login guide](docs/headless-setup.md) for
unattended reboot/power-loss settings, `serve` flags, clearing macOS browser
quarantine, and building from source.

## Why MacHarbor

Proxmox VE is a Linux operating system and does not run on macOS. If you want to
park a **Mac mini** on a shelf with no monitor, keyboard, or mouse and manage
self-hosted apps like a proper home server — without wiping macOS — MacHarbor
gives you a Proxmox-style panel in a single Go binary. It is tailored for a
headless Mac mini, and works equally well on a Mac Studio, iMac, or MacBook.

As of December 2026:

| | MacHarbor | [Proxmacs](https://github.com/buldezir/proxmacs) | [Udon](https://udon.sh) |
| --- | --- | --- | --- |
| **Workloads** | Containers, Compose projects, and Linux machines via OrbStack; full VMs via Tart or QEMU | Full Linux and macOS VMs via Tart (QEMU on Linux) | Containers (Apple container engine or OrbStack) |
| **One-click apps** | 9, each tested with backup and restore | None listed | Over 80 |
| **Macs** | Apple Silicon and Intel (any macOS supported by OrbStack) | Apple Silicon (macOS 26+) or Linux on Mac | Apple Silicon (macOS 26+) |
| **Backups** | Containers and VMs, manual or daily, to a folder or drive, with in-place or copy restore | VM backups to a drive, network share, or Proxmox Backup Server, also offsite | None listed on its site |
| **License & price** | Free, MIT | Free, AGPL-3.0 | Paid, one-time, after a trial |

- **Choose MacHarbor** for apps, Compose stacks, Linux machines and full virtual
  machines in one free panel with backups, or if you run an Intel Mac.
- **Choose Proxmacs** if you need backups to a network share or offsite.
- **Choose Udon** if you want a much larger app catalog, built-in file sharing,
  or an AI assistant.

## What's included

- **Apps-first overview:** every container, Compose project, and Linux machine
  in one numbered Proxmox-style list (`100`, `101`, …) with ports, live CPU and
  memory, and direct **Open**, **Start**, or **Console** actions — mobile-ready
  for phones too.
- **App library:** install Jellyfin, Navidrome, Audiobookshelf, Immich,
  Nextcloud, Paperless-ngx, Uptime Kuma, FreshRSS or a game server for Minecraft
  from the shop icon in the top bar. MacHarbor picks a free port, shows the
  progress, and removes everything again when you cancel or something fails. The
  list is small on purpose: each app was installed, backed up and restored on a
  real Mac first.
- **Guided creation & Compose stacks:** dedicated fields for ports, host folders
  (`~/` supported), and environment variables, with live port-conflict checks
  and free-port suggestions. Manage and delete whole Compose projects as one
  app.
- **Full virtual machines:** Linux and macOS with [Tart](https://tart.run), or
  your own ARM64 ISO and disk images with QEMU, with their screen in the browser
  and a **Start with this Mac** switch. See the [FAQ](docs/faq.md) for setup.
- **History charts:** CPU, memory, network, and disk history for the Mac (and
  CPU/memory for each app) over the last hour, day, week, month, or year,
  persisted across restarts.
- **Built-in backups:** back up any container, Compose project, Linux machine, or virtual machine
  with folder selection and confirmation, or schedule automatic daily backups
  and restore as a copy or in place.
- **Browser Shell & Console:** interactive terminals in the browser for the Mac
  host and running workloads behind dedicated logins, plus `mhb ls` and
  `mhb enter <id|name>` (built into the Shell tab, or usable via symlink from
  Terminal/SSH).
- **Server setup for the Mac:** one click, or a question for each thing, for no
  sleep, power recovery, macOS updates that wait, SSH, Screen Sharing and
  automatic login, with undo and a restart test that shows what comes back;
  `macharbor server` does the same in a terminal.
- **Signed opt-in updates:** Ed25519-verified updates from the panel or
  `macharbor update`, with one-command rollback and no surprise auto-restarts.

<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/images/app-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/images/app-light.png">
        <img src="docs/images/app-light.png" alt="Compose project page showing copyable local address, container stats, recent backups with Restore, and CPU and memory charts">
      </picture>
      <sub><b>Compose app page</b> — copyable address, container metrics, backups, and charts</sub>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/images/library-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/images/library-light.png">
        <img src="docs/images/library-light.png" alt="App library with tiles for Jellyfin, Navidrome, Audiobookshelf, Immich, Nextcloud, Paperless-ngx, Uptime Kuma, FreshRSS and a game server for Minecraft">
      </picture>
      <sub><b>App library</b> — pick an app, click Install</sub>
    </td>
  </tr>
</table>

## Roadmap

What is planned next (tracked in order of delivery):

- [ ] **Linux devices** such as a Raspberry Pi in the same panel, installed with
  [one command](docs/linux-devices.md) (comes with 0.9.0)
- [ ] **Homebrew tap** (`brew install`) and Homebrew update support in the panel
- [ ] **Native macOS services** (such as Ollama) managed alongside containers

## Security

> [!IMPORTANT]
> The panel account is as powerful as your Mac user. Anyone who signs in can
> create containers that mount host folders and read or modify your files. Use a
> strong password and do not share the account.

- **Local network only:** MacHarbor accepts connections only from LAN addresses,
  plus your Tailscale tailnet when explicitly enabled. Do not expose it to the
  internet.
- **No public reverse proxy:** placing the panel behind a tunnel or proxy
  (Caddy, nginx, Cloudflare Tunnel) makes every request look local and bypasses
  the network check. Use Tailscale or a VPN for remote access.
- **Protected first-run setup:** claiming a new server requires a one-time code
  printed in the terminal.
- **Layered console auth:** browser consoles require an active panel session and
  their own login prompt.

Report security issues privately using [SECURITY.md](SECURITY.md).

## Documentation

| Guide | Covers |
| --- | --- |
| [Headless Mac mini & start at login](docs/headless-setup.md) | `launchd` auto-start, unattended reboot/power settings, `serve` flags, macOS quarantine, building from source |
| [Linux devices](docs/linux-devices.md) | Raspberry Pi and other Linux computers: install, update, remove, security (comes with 0.9.0) |
| [Backups & restore](docs/backups.md) | Manual and daily automatic backups, folder selection, restore modes, caveats |
| [Browser console & `mhb` CLI](docs/console.md) | Host Shell, workload Console login rules, `mhb ls` / `mhb enter`, limits and audit logging |
| [Updating & rollback](docs/updating.md) | Signed releases, panel Update + Restart flow, `macharbor update --check` and `--rollback` |
| [FAQ](docs/faq.md) | Mac mini home-server checklist, Proxmox comparison, other Macs, Tailscale, OrbStack licensing |
| [Changelog](CHANGELOG.md) | Release history and breaking changes |

## Development

Requires Go 1.27+ and Node.js 22.12+.

```sh
make build   # build the embedded Svelte 5 panel and ./macharbor
make test    # run Go and frontend tests
make vet     # run go vet and gofmt checks
```

For frontend hot reload against a running server (`MACHARBOR_URL`, default
`https://127.0.0.1:8443`): `cd web && npm run dev`.

## License

Created by Arkadiusz Matuszewski ([@hundajejlols](https://github.com/hundajejlols))
and released under the [MIT license](LICENSE).

Not affiliated with Proxmox Server Solutions GmbH. [OrbStack](https://orbstack.dev)
is a separate product (free for personal, non-commercial use).

The names and icons in the app library belong to their projects, which are not
affiliated with MacHarbor and do not endorse it. The MIT license does not cover
the icons: see [their sources and licenses](web/public/apps/SOURCES.md).

<sub>Built with AI assistance.</sub>
