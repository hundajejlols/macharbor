# Browser console & `mhb` CLI

MacHarbor includes an in-browser terminal for both the Mac host and every
running container or Linux machine, plus a matching command-line helper (`mhb`).

## Browser Shell and Console

- **Shell tab (overview):** opens a login shell on the Mac itself.
- **Console tab (workload page):** opens a shell inside a running container or
  Linux machine.

Every console requires a login before the shell starts, on top of an active
panel session:

| Target | Login used |
| --- | --- |
| The Mac itself (**Shell** tab of the overview) | Your panel account. |
| Linux machine created in the panel | The machine's own Linux login (user and password set during creation; MacHarbor sets it inside the machine and does not store it). |
| Virtual machine | The virtual machine's own login: the same user and password as inside it. MacHarbor does not store it. |
| Container or Compose project created with a console login | MacHarbor's login prompt using the user and password from creation (stored only as a bcrypt hash). The shell runs as the image's default user. |
| Container created without a console login, or any container or Linux machine created outside MacHarbor | Your panel account. |

For a ready-made Linux (Ubuntu, Debian, Fedora on Tart) you choose the user and
password when you create the virtual machine. MacHarbor sets them inside before it
joins your network, and does not save the password. If you choose a user other than
`admin`, the account `admin` stays for Tart, but nobody can log in with a password
to it. Other `ghcr.io/cirruslabs` images (macOS, or one entered as a custom image) come with
the user `admin` and the password `admin`; change it with `passwd`. The console of a QEMU virtual
machine is its serial line, like a screen and keyboard: a user who stays logged in
there is still logged in when the console is opened again, so type `exit` first.

To add, change, or remove the console login of a container or Linux machine later, use the **Console
login** section on its detail page.

## Entering from the terminal (`mhb`)

Every container and Linux machine gets a persistent Proxmox-style numeric ID
(`100`, `101`, …) displayed in the panel. Use `mhb` to list workloads or attach
directly to a running shell:

```sh
mhb ls                # list objects with their ID, type, state, and name
mhb enter 101         # attach by numeric ID
mhb enter <name>      # or by name
```

Inside the browser **Shell** tab, `mhb` is automatically on `PATH`. To use it
from regular macOS Terminal or SSH sessions, create a symlink to the `macharbor`
binary:

```sh
ln -sf ~/macharbor/macharbor /usr/local/bin/mhb
```

(You can also run `macharbor ls` and `macharbor enter` directly.)

## Limits and logging

- At most **8** consoles can be open at once.
- A console closes after **15 minutes** without input or output (configurable
  with `--console-idle`, minimum `30s`).
- MacHarbor's login prompt closes after **3** failed attempts, applies a
  per-address rate limit, and times out after **60 seconds**. Linux machine
  logins follow the machine's own PAM rules.
- Console input and output are never logged; the server log only records when a
  console opens and closes.
- Console login hashes are stored in `console-logins.json` inside the data
  directory.
