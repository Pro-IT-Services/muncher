# Security policy

## Reporting a vulnerability

Please report security problems privately, not in a public issue:
**[Report a vulnerability](https://github.com/Pro-IT-Services/muncher/security/advisories/new)**
(GitHub's private vulnerability reporting).

Include what an attacker can do, the version or commit, and the steps to reproduce it. You
should get an answer within a week. Once a fix is released, the advisory is published with
credit to you, unless you prefer otherwise.

## Supported versions

Fixes go into the newest release only. Update to the latest version from the
[releases page](https://github.com/Pro-IT-Services/muncher/releases) before reporting.

## Scope

In scope: the Muncher server, its web app, the Jellyfin-compatible API, the installers and
packages, the Docker image, the FFmpeg builds published here, and the Muncher client apps.

Out of scope: problems that need an already compromised server or admin account, missing
hardening without a demonstrated impact, and denial of service by flooding a server that is
exposed to the internet without a reverse proxy.
