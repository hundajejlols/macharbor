# Backups & restore

MacHarbor backs up containers, Compose projects, and Linux machines together
with their data into a folder on your Mac or an external drive.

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
running containers, Compose projects, and Linux machines at a chosen time:

- Keeps the last **7** automatic backups per object by default (configurable).
- Catches up a missed run automatically when the Mac wakes from sleep.
- Deletes only older automatic backups (never manual ones) and stops before
  leaving less than **5 GB** of free disk space.
- Reports any failures from the last run on the **Backups** tab and in a banner
  at the top of the overview.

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
- **Restored copies:** a copy uses the same ports as the original (so both
  cannot run at the same time) and does not start automatically after a reboot.
  Console logins are not copied; a restored copy falls back to the panel login.
- **Images:** images that can be pulled again from a registry are not copied;
  locally built images are.
- **Portable format:** each backup is a directory of compressed `tar` archives,
  so your data can always be unpacked without MacHarbor.
