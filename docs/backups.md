# Backups & restore

MacHarbor backs up containers, Compose projects, Linux machines, and virtual
machines (Tart and QEMU) together with their data into a folder on your Mac or an external drive.

## Manual backups

Click **Back up now** on an app's page or in the overview list. MacHarbor shows
what will be copied and lets you confirm before starting. For a container that
belongs to a Compose project, the entire project is backed up together.

- **What is copied:** configuration, files modified inside the container,
  Docker volumes, and the Mac folders you select. Host folders larger than 5 GB
  start unticked so a media library is not copied by accident; your selection is
  remembered for future backups. Linux machines are always copied whole.
- **Brief stop during backup:** containers stop while being copied so their data
  stays consistent, then start again automatically.
- **Virtual machines** are copied whole: disk and settings. The VM shuts down,
  its files are cloned in a moment, and it starts again while the copy is
  compressed. See [Virtual machines](#virtual-machines).
- **Destination folder:** defaults to `~/MacHarbor Backups`. Use **Change** on
  the **Backups** tab of the overview to point it at an external drive; a backup
  on the same disk protects against mistakes, not disk failure.

## Restoring

Each app page shows its recent backups with **Restore**. The **Backups** tab of
the overview lists every backup with **Restore** and **Delete**.

- **Restore as a copy** creates a new object next to the current one and leaves
  it stopped.
- **Replace** restores the backup in place of the current object after backing
  up its current state first.

## Automatic daily backups

On the **Backups** tab (off by default), you can schedule a daily backup of all
running containers, Compose projects, Linux machines, and virtual machines at a
chosen time. Virtual machines restart for it, so pick a quiet hour:

- Keeps the last **7** automatic backups per object by default (configurable).
- Catches up a missed run automatically when the Mac wakes from sleep.
- Deletes only older automatic backups (never manual ones) and stops before
  leaving less than **5 GB** of free disk space.
- Reports any failures from the last run on the **Backups** tab and in a banner
  at the top of the overview.

## Virtual machines

- **The guest must shut down by itself.** MacHarbor asks it and never cuts the
  power for a backup. If it is still on after 3 minutes, the backup fails, the VM
  stays on, and the panel says so. A VM that was running is started again also
  after an error, a cancel, or a restart of MacHarbor.
- **Tart** has to be version 2.12.0 or newer. A macOS guest needs the Tart Guest
  Agent and `sudo` without a password, as in the Cirrus Labs images; otherwise it
  only asks on its screen whether to shut down. Backups of macOS guests have not
  been tested yet.
- **Not possible:** a Tart VM that runs but was started outside MacHarbor (shut it
  down first), a paused or suspended VM, and a Tart VM with a layered disk.
- **Installer discs** (ISO files) are not in the backup. A restored VM gets its
  disc back if the file is still in MacHarbor.
- **A copy** gets its own network address and does not start with the Mac. Inside
  it is the same system, with the same name, accounts, and keys.
- **Replace** keeps the VM off until its current state is backed up and the old one
  is in place.
- **By hand:** every file is a `.gz` that `gunzip` unpacks into the original file of
  the VM.

## What to know before relying on backups

- **Unencrypted archives:** backups are not encrypted and contain environment
  variables and secrets from your apps. Only your Mac user can read the default
  folder, though an external drive may not enforce macOS permissions.
- **Full copies:** each backup is a full copy, so 7 backups of a 2 GB app can
  use up to 14 GB.
- **What is skipped:** stopped objects are excluded from the daily run.
  Containers started with `--rm` cannot be backed up because stopping deletes
  them. System paths and sockets (such as the Docker socket) are not copied.
- **Compose `.env` files:** the Compose file is saved, while `.env` is not; the
  resolved environment values given to the containers are preserved in the
  backup.
- **macOS permission:** the first time MacHarbor uses a folder such as Documents, or
  an external drive, macOS may ask on the Mac's own screen. Click **Allow**. Until then
  the backup does not start, and the app is not stopped. If you clicked Don't Allow, change it in
  System Settings, Privacy & Security, Files & Folders.
- **Restored copies:** a copy uses the same ports as the original (so both
  cannot run at the same time) and does not start automatically after a reboot.
  Console logins are not copied; a restored copy falls back to the panel login.
- **Images:** images that can be pulled again from a registry are not copied;
  locally built images are.
- **Portable format:** each backup is a directory of compressed `tar` archives,
  so your data can always be unpacked without MacHarbor.
