# Security Policy

## Supported versions

Security fixes are applied to the most recent stable version.

## Reporting a vulnerability

Do not open a public issue with exploitable details, keys, IP addresses or real
configurations. After publication on GitHub, use the repository's private
vulnerability reporting, if enabled; otherwise contact the repository owner
privately via their GitHub profile.

Include steps to reproduce the issue, the client and server versions involved
and the possible impact. You will receive confirmation and updates on the
remedy.

## Trust model

NASBox is designed for a **single-owner repository**: whoever holds a
client SSH key for the NAS is trusted like the NAS user themselves (the
daemon runs with that user's rights, exactly like any SSH login). There are
no NASBox user accounts or per-folder ACLs in the daemon, deliberately:
identity is delegated to the layers around it —

- **per-person/per-device SSH keys** (revoke a key to revoke that device);
- **network identity** (a VPN/Tailscale/WireGuard ACL, or the bastion
  account used as jump host) decides who can reach the NAS at all;
- **share links** (below) grant narrow, expiring, revocable access to
  specific files/folders without any account.

If you need real multi-user separation (mutually distrusting users on one
NAS), run one repository/share per trust domain today; native accounts are a
roadmap item, not a hidden assumption you should rely on.

## Remote access without exposing the NAS

Recommended, lightest first (the NAS runs nothing extra in the first two):

1. **Outbound reverse tunnel to a bastion you control** — the NAS connects
   out (`tools/nasbox-reverse-tunnel.sh`, one `ssh` process), the tunnel
   binds to localhost on the bastion only, clients come in through their
   existing jump-host settings. No inbound ports on the home router.
2. **VPN to your home network** (WireGuard/Tailscale on the router or a
   small host there; keep the tunnel AllowedIPs as narrow as you can).
3. Direct WAN SSH only with key-only auth and rate limiting at the edge.

Never expose the web UI (port 8080) to the Internet over plain HTTP: its
password and share links would travel in cleartext. Use it on the LAN, over
the tunnel/VPN above, or behind an HTTPS reverse proxy
(`WEB_TLS_CERT`/`WEB_TLS_KEY`, or `WEB_PUBLIC_URL` when a proxy terminates
TLS).

## Share links

- Tokens are 192-bit random; unknown tokens get 404, repeated failures get
  rate-limited (429). Links expire and can be revoked instantly.
- Kinds: single-file download, folder browse/download (confined to the
  linked folder), and receive-only upload drops.
- An optional password is stored only as a salted SHA-256 hash and checked
  statelessly (HTTP Basic Auth) — there is no session to steal.
- The daemon appends one line per served download/upload to
  `state/share-downloads.log`: timestamp, short link id (hash prefix,
  never the token), kind, path, source IP, size. Treat that file as
  sensitive-ish operational data.
