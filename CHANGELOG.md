# Changelog

All notable changes to MacHarbor are listed here. Versions follow
[Semantic Versioning](https://semver.org); until 1.0, a minor version may break
things.

## [Unreleased]

- **Add device** says when macOS does not let MacHarbor reach your local network, and where to allow it,
  instead of "No answer".
- **The update check** works also when GitHub limits requests from your internet address.

## [0.9.0] - 2027-01-01

Linux devices: manage the containers of a Raspberry Pi from the panel on your Mac. Use **Update** in
the panel or run `macharbor update`; your account, settings and backups stay as they are.

- **Add device**, in the list on the left: run one command on a Raspberry Pi or another 64-bit Linux
  computer, enter the address and code it shows, and its apps appear under its name. Start, stop, logs,
  console, charts, new containers and Compose projects work as on the Mac. The device gets only a small
  background service, no second panel. See the [guide](docs/linux-devices.md).
- A device that is off shows its last known apps and what to do. The app library and backups work
  only for the Mac so far.
- **A deleted app** no longer comes back to the list for a moment.

## [0.8.0] - 2026-12-27

An app library: pick a service, click once, and it runs. Use **Update** in the panel or run
`macharbor update`; your account, settings and backups stay as they are.

- **App library**, behind the shop icon in the top bar: Jellyfin, Navidrome, Audiobookshelf, Immich,
  Nextcloud, Paperless-ngx, Uptime Kuma, FreshRSS and a game server for Minecraft with one click. MacHarbor
  finds a free name and port, sets up databases and first passwords, shows the progress and what to do
  first. Canceled or failed installs remove everything they made, and nothing else.
- **Backups** of some apps left an empty volume without a name each time. They do not any more.

## [0.7.2] - 2026-12-27

A settings page, and two things that make the panel nicer to use every day. Use **Update** in
the panel or run `macharbor update`; your account, settings and backups stay as they are.

- **Charts of an app** no longer blink with "Loading…" every few seconds.
- **New** is in the top right corner now, next to your account, on every page.
- **Settings**, behind the gear in the top bar: light or dark theme, the charts and the task log, start at
  login, your username and password, how long a login lasts, logging out other devices, who can reach the
  panel, its port and certificate, updates and going back a version, consoles, logs for a bug report, the
  setup again, and removing MacHarbor.

## [0.7.1] - 2026-12-26

Two fixes for the new setup, found on a real Mac mini. Use **Update** in the panel or run
`macharbor update`; your account, settings and backups stay as they are. If the setup said
that macOS did not accept **Start when power is connected**, choose it again in the
**Server** tab.

- **A calmer first start:** the terminal no longer talks about an "invalid or missing
  certificate" and TLS errors when everything is fine.
- **Start when power is connected** works together with the start after a power failure.
  In macOS these are one choice, and MacHarbor turned one off with the other.

## [0.7.0] - 2026-12-26

The setup now does the whole job: it prepares the Mac to run as a server and installs
the programs it needs. All of it is also in the panel: click the name of your Mac and
open **Server** or **Programs**. Use **Update** in the panel or run `macharbor update`;
your account, settings and backups stay as they are, and nothing on the Mac changes
until you ask for it.

- **Make this Mac a server:** a new step of the setup, also a tab on the page of your Mac.
  **Express** does everything with one click, **Advanced** asks about each thing first:
  never sleep, start again after a power failure and when power is connected, screen saver
  off, macOS updates that wait for you, SSH, Screen Sharing, automatic login, OrbStack and
  Tailscale at login. Your Mac password is asked once, on the Mac. Two switches stay yours,
  because Apple does not let apps touch them; MacHarbor opens the right window. It never
  turns off the disk encryption. In a terminal: `macharbor server`.
- **Restart test:** at the end of the setup, or later from the Server tab, MacHarbor restarts
  the Mac and lists what came back by itself.
- **Undo for the server settings:** the Server tab puts each setting back to how it was, and
  tells you when something, such as an update of macOS, has turned one off.
- **Programs:** the setup and a new tab on the page of your Mac list Homebrew, OrbStack,
  Tailscale, Tart and QEMU, show what is installed, and install the rest with a button,
  real progress and a way to cancel. MacHarbor checks the signature of what it installs
  itself. When the Mac password is needed, macOS asks for it on the Mac's own screen,
  never in the browser. On an Intel Mac it links to the download pages of OrbStack and
  Tailscale instead.
- **First-run setup:** your account is saved in the first step and you are logged in at
  once. If you close or reload the page, log in and go on where the rest of the setup
  waits. The access choice works without a restart, and the page warns about a password
  that is easy to guess.
- **macOS permissions survive updates:** releases are now signed with the same
  certificate every time, so macOS keeps the permissions you gave MacHarbor, such as
  access to a backup folder. It asks one last time after the update to this version.
- **Backups no longer hang on a macOS question:** when macOS asks on the Mac's screen
  whether MacHarbor may use a folder, the panel says so. Without an answer the backup ends
  with a clear message, and your app keeps running.

Known limits: tested on Apple Silicon with macOS 26, partly in a virtual machine. Not
tested: Intel Macs, a Mac with FileVault, and a start after a real power failure. OrbStack
or Tailscale can stop the restart test while they still wait for your first clicks on the Mac.

## [0.6.1] - 2026-12-26

A task log at the bottom of the panel. Use **Update** in the panel or run
`macharbor update`; your account, settings and backups stay as they are. The log is
empty at first and fills from the update on.

- **Tasks:** a bar at the bottom of the panel lists what MacHarbor did and does: starts,
  stops, new and deleted objects, backups, restores and updates, with the time, the user
  and the result. A running task shows its progress; click a task to see why it failed.
  The last 500 tasks are kept, also over a restart.

## [0.6.0] - 2026-12-26

Backups for virtual machines, and a login of your own from the start. Use **Update**
in the panel or run `macharbor update`; your account, settings and backups stay as
they are. If automatic backups are on, running virtual machines now restart once a
day at that time.

- **Backups of virtual machines:** **Back up now** at every Tart and QEMU virtual
  machine copies its disk and settings. It shuts down, is cloned in a moment, and
  starts again while the copy is compressed. Restore it as a copy or in place of
  the current one. The daily backup includes running virtual machines, so they
  restart at that time.
- **Your own user and password** for a new Ubuntu, Debian or Fedora virtual machine
  with Tart. You choose them in the form, instead of the well-known `admin` / `admin`.
- **Stop** and **Restart** shut a Tart virtual machine down properly; before, they
  cut its power. Needs Tart 2.12.0 or newer.
- **The console of a virtual machine** asks for the user and password of the virtual
  machine itself. The separate console login for virtual machines is gone.

Known limits: backups and the console were not tested with a macOS guest. macOS and
custom Tart images still come with the user `admin` and the password `admin`: change
it with `passwd`.

## [0.5.0] - 2026-12-25

Full virtual machines next to your containers. Coming from an earlier version, use
**Update** in the panel or run `macharbor update`; your account, settings and
backups stay as they are.

- **Full virtual machines** with Tart (ready-made Linux and macOS, on Apple
  Silicon) or QEMU (your own ISO and disk images for ARM64). Install the engine you
  want with Homebrew and choose **+ New -> Virtual machine**.
- **Display:** the screen of a virtual machine opens in the browser.
- **Installer files for QEMU** are uploaded in the panel, and **Eject** removes the
  disc once the system is installed.
- **Start with this Mac:** choose for every virtual machine whether it starts
  after a restart of the Mac. MacHarbor itself must start at login.
- **An address of its own:** with bridged networking a virtual machine gets an
  address from your router, like any other device. QEMU needs a separate network
  service for this; see the [FAQ](docs/faq.md).

Known limits: backups do not include virtual machines yet, and with NAT neither the
Mac nor other devices can connect to a QEMU machine.

## [0.4.0] - 2026-12-25

A new look: the page that opens first now answers where your app is, whether it
runs, and how to open it. Coming from 0.2.0 or 0.3.0, use **Update** in the panel
or run `macharbor update`; your account, settings and backups stay as they are.

- **Overview:** your apps come first, each with its port, state, CPU, memory and
  one main button: **Open**, **Start** or **Console**. A Compose project is one
  app. The charts of the Mac moved below. A strip on top says when the last daily
  run did not back something up.
- **Compose projects** have a page of their own and are started, stopped and
  restarted as one.
- **The page of an app** shows its address with a copy button, how long it has been
  running, its latest backups with **Restore**, its charts, and technical details:
  image, ports, folders and creation date.
- **Delete a whole Compose project** from its page or the list, after typing its
  name. Its containers, networks and the compose file made by MacHarbor go away;
  volumes, folders and backups stay.
- **New container:** separate fields for each port, folder and variable, and every
  mistake is explained next to its field. A port that another app or program of the
  Mac already uses is refused before anything is created, and a container that
  cannot start is no longer left behind. `~/` works in folder paths, and the
  console login is optional.
- **The left list** is one list of all containers and Linux machines by their
  numbers, with an icon for each kind.
- A stopped container still shows its ports.
- **On phones** the top bar is one row, the account menu stays on the screen, and
  the apps fit without scrolling sideways.
- Refreshing the page keeps the tab you are on. The **Shell** and **Backups** of
  the Mac are now tabs at the top.
- A new logo, also in the browser tab and on the home screen of a phone.

## [0.3.0] - 2026-12-21

Backups, and a setup in the browser on the first start. Coming from 0.2.0, use
**Update** in the panel or run `macharbor update`; your account and settings stay
as they are.

- **Backups:** **Back up now** at every container and Linux machine copies the
  object with its data; for a Compose project, all of it. Folders over 5 GB start
  unticked. **Node → Backups** lists the backups and restores them as a copy or in
  place of the current object, whose state is backed up first. The folder is
  `~/MacHarbor Backups` until you choose another one, for example on an external
  drive.
- **Automatic backups:** one switch backs up everything that is running, every day
  at a chosen time, and keeps the last 7 of each object, or another number. A
  missed run is made up. Off by default.
- **Setup on the first start:** `macharbor serve` without a password no longer
  exits. It opens a setup in the browser: your account, a check of OrbStack, who
  can reach the panel (home network, or also Tailscale), and start at login. The
  terminal prints links with a one-time code, also for setting up a Mac without
  a screen from another computer.
- The choice about Tailscale is kept in `settings.json` in the data folder; the
  `--allow-tailscale` flag, also as `--allow-tailscale=false`, wins over it.

## [0.2.0] - 2026-12-18

MacHarbor can now update itself, but only when you say so. Versions 0.1.3 and
older have no updater: download this release once by hand, as in the README's
quick start, and restart MacHarbor.

- Releases are signed: each release includes `SHA256SUMS.sig`, an Ed25519
  signature of `SHA256SUMS` made with the project key.
- The panel shows when a newer release is available, with its release notes.
  MacHarbor asks GitHub once a day; `--no-update-check` turns this off.
- **`macharbor update`** installs the latest release after a yes/no question and
  checks its signature first. `--check` only reports, and `--rollback` goes back
  to the previous version.
- **Update button in the panel:** the badge opens the release notes and installs
  the release after a click, with the same signature check. The new version runs
  once you click **Restart**; the login screen then says which version it was
  updated to.
- Consoles that end because the server stops always get their `console closed`
  record in the log.

## [0.1.3] - 2026-12-14

- **Node → Shell:** an interactive shell on the Mac host itself, reached from the
  node page after signing in with the panel account.
- **Proxmox-style object IDs:** every container and Linux machine gets a
  persistent numeric ID starting at `100` (stored in `vmids.json`), shown in
  the resource tree (`100 (name)`), the overview table (`ID` column), the detail
  page, and search.
- **`mhb ls` and `mhb enter <id|name>`:** list numbered objects and jump straight
  into a running container or Linux machine from the terminal. Available
  automatically inside **Node → Shell**, and in regular Terminal or SSH sessions
  via a symlink (`mhb -> macharbor`) or directly as `macharbor enter`.

## [0.1.2] - 2026-12-14

- The panel shows the MacHarbor version next to its name, in the top left corner.
- A rewritten README with a quick start in three steps.

## [0.1.1] - 2026-12-13

- Releases now include the launchd scripts (`macharbor-launchd-install.sh` and
  `macharbor-launchd-uninstall.sh`, listed in `SHA256SUMS`), so "Start at
  login" works with a downloaded binary, without a clone of the repository.
- README: install with `curl` and check the download against `SHA256SUMS`.

## [0.1.0] - 2026-12-13

First public release.

- Web panel over HTTPS (self-signed certificate) with one administrator account,
  login rate limiting, and access from the local network only (`--allow-tailscale`
  to also allow your tailnet).
- Overview of the Mac and all OrbStack containers, Compose projects and Linux
  machines, updated live.
- Create containers, Compose projects and Linux machines; start, stop, restart,
  delete; container logs.
- CPU, memory and network charts for the host and each workload (hour, day, week),
  kept across restarts.
- Console tab: a terminal in the browser for running containers and machines.
- Console login: machines created in the panel use their own Linux login;
  containers and Compose projects use a login stored by MacHarbor (bcrypt hash);
  other objects ask for the panel account. Existing objects can get, change or
  lose a console login from their Summary tab.
- launchd user agent installer (`deploy/launchd/install.sh`).
- `macharbor version` and the panel's user menu show the version.

A login session ends 12 hours after the last panel request. Typing in a console
or watching live updates does not count as activity, so a console left open
alone ends with "Logged out" after 12 hours.

Known limitations, planned for 0.1.x:

- The login limiter counts each IPv6 address separately; a client with many
  addresses in one /64 gets more attempts.
- The local-network check recognises VPN tunnels by interface name only.
- Container logs, Docker labels containing commas and very large metric
  history files are handled without size limits.
