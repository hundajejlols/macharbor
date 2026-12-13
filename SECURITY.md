# Security

MacHarbor controls containers and machines on your Mac, so please report
security problems privately: use GitHub's "Report a vulnerability" button on the
Security tab of this repository. Do not open a public issue for them.

Please include what you found, how to reproduce it and the version
(`macharbor version`). You will get an answer as soon as possible.

## What MacHarbor protects, and what it does not

MacHarbor is meant for a home network. Its trust model:

- The panel account has the same power as the Mac user running MacHarbor: it can
  mount any host folder into a container and run any Compose file. A problem that
  needs a valid panel login to do that is not a vulnerability; a way to get or
  extend that power without the login is.
- Access is limited to local-network clients (and Tailscale with
  `--allow-tailscale`) by the connection's source address. MacHarbor must not run
  behind a reverse proxy or tunnel that is reachable from the internet, because
  every request would then look local. Use a VPN such as Tailscale for remote
  access.
