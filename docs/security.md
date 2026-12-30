# Security model

Piper opens the URLs it is given in a real browser and stores what it sees. Whoever can start a comparison decides what the machine connects to, and the pages themselves are untrusted code.

## What is protected, and how

**Internal networks (SSRF).** All traffic of Chromium, including redirects, subresources and WebSockets, goes through a proxy inside Piper. It refuses loopback, private, link-local, multicast and reserved addresses, over IPv4 and IPv6, and the metadata addresses of cloud providers. Only `http` and `https` URLs are accepted. WebRTC and QUIC cannot leave outside the proxy.

**DNS rebinding.** The proxy resolves a name once, checks every address in the answer, and connects to an address it checked. A second DNS answer cannot change the destination.

**Authorised internal hosts.** To compare a site on localhost or in a private network, name its host explicitly, with a port if possible. The authorisation covers that exact host, not its subdomains, and a name that resolves to a cloud metadata address is still refused. A page you authorise can be read by you, and it can also be requested by the other page of the same comparison, so do not authorise a host while comparing a page you do not trust.

**The browser.** Pages run in the Chromium sandbox, in a temporary profile that is deleted afterwards. Chromium does not inherit the environment of Piper. Piper does not turn the sandbox off by itself, not even as root. In Docker the sandbox works through a seccomp profile; see below. Keep Chromium up to date: it is not part of Piper.

**Credentials.** Headers and cookies are sent only to the origin of the page they belong to. They are not written to the database, reports or logs. Values of URL parameters that look like secrets are replaced with `REDACTED` in everything that is stored or shown. A page can still display a secret in its content, and then it is in the screenshot.

**The web interface and API.** The server listens on `127.0.0.1` and refuses any other address without a token of at least 16 characters. Without a token it answers only to a `Host` that names this machine, which stops rebinding attacks from a website you visit. Requests started by other sites are refused. With a token, browsers receive an `HttpOnly`, `SameSite=Strict` session cookie that does not contain the token, and wrong tokens are rate limited. There is one token and no user accounts: everybody who has it sees all comparisons.

**Artifacts.** Screenshots and reports can contain personal data and unreleased work. They stay in the data directory, are named only by random identifiers, and are sent nowhere. The HTML export is one file with everything embedded: treat it like the screenshots it contains.

**Verification.** Proposed CSS is injected in a temporary browser session. Piper never writes to the site.

## What is not protected

- Other users or programs with access to your account on the machine can read the data directory.
- Piper serves plain HTTP. Put a TLS proxy in front before using it over a network.
- A comparison sends ordinary requests to the sites, as a visitor would, and runs their JavaScript. Loading a URL that changes something changes it.
- A vulnerability in Chromium that escapes its sandbox reaches whatever the process user can reach. Use the container for pages you do not trust.
- The proxy limits where a page can connect, not what it can send to public addresses.

## Docker

The compose file runs Piper as an unprivileged user with a read-only root filesystem, no capabilities, `no-new-privileges`, and memory and process limits. The port is published on `127.0.0.1` only, and a token is required because the server listens on all interfaces inside the container.

Chromium builds its sandbox from an unprivileged user namespace, which the default seccomp profile of Docker forbids. [`docker/seccomp.json`](../docker/seccomp.json) is that default profile ([moby/profiles](https://github.com/moby/profiles), Apache-2.0, seccomp v0.3.0) with one rule added at the end: `clone`, `unshare` and `chroot` are allowed without a capability. This exposes more of the kernel to the container than the default does, in exchange for isolating each page from Piper and its data.

Hosts that restrict user namespaces with AppArmor, such as Ubuntu 24.04, may also need `kernel.apparmor_restrict_unprivileged_userns=0` or an AppArmor profile that grants `userns`. If Chromium reports `No usable sandbox`, fix the host instead of turning the sandbox off.
