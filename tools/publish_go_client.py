#!/usr/bin/env python3
"""Publish the Go client to its own update channel (never touches the Python one)."""
from __future__ import annotations

import argparse
import hashlib
import json
import re
import shutil
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path


def read_version(source: Path) -> str:
    text = source.read_text(encoding="utf-8")
    match = re.search(r'AppVersion\s*=\s*"([^"]+)"', text)
    if not match:
        raise SystemExit(f"versione Go non trovata in {source}")
    return match.group(1)


ARTIFACT_RE = re.compile(r"^nasbox-go-(\d+)\.(\d+)\.(\d+)$")


def read_server_version(source: Path) -> str:
    """Daemon version from serverd.go, so requires_server cannot go stale."""
    text = source.read_text(encoding="utf-8")
    match = re.search(r'var version\s*=\s*"([^"]+)"', text)
    if not match:
        raise SystemExit(f"versione demone non trovata in {source}")
    return match.group(1)


def changelog_section(changelog: Path, version: str) -> str:
    """Return the body of the '## <version> - <date>' section, or ''."""
    if not changelog.is_file():
        return ""
    lines = changelog.read_text(encoding="utf-8").splitlines()
    body: list[str] = []
    inside = False
    for line in lines:
        if line.startswith("## "):
            if inside:
                break
            inside = line[3:].split(" ", 1)[0] == version
            continue
        if inside:
            body.append(line)
    return "\n".join(body).strip()


def prune_channel(dest: Path, current: str, keep: int) -> list[str]:
    """Keep only the newest `keep` binaries (the current one always survives).

    The channel lives inside the synced NASBox share: every stale binary is
    copied to each PC still running a client that syncs it, so old releases
    are removed. Leftover updater state/lock files and interrupted copies are
    never valid channel content and are removed as well.
    """
    versions = []
    removed = []
    for entry in dest.iterdir():
        if not entry.is_file():
            continue
        match = ARTIFACT_RE.match(entry.name)
        if match:
            versions.append((tuple(int(part) for part in match.groups()), entry))
        elif entry.name.startswith("nasbox-go-") and (
            entry.name.endswith((".lock", ".tmp", ".update-state.json"))
            or ".update-state.json" in entry.name
        ):
            entry.unlink()
            removed.append(entry.name)
    versions.sort(reverse=True)
    survivors = {path.name for _, path in versions[:keep]}
    survivors.add(f"nasbox-go-{current}")
    for _, path in versions:
        if path.name not in survivors:
            path.unlink()
            removed.append(path.name)
    return sorted(removed)


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", required=True, help="binario Go da pubblicare")
    parser.add_argument("--dest-dir", required=True)
    parser.add_argument("--notes", default="")
    parser.add_argument("--target", default="linux-amd64", help="es. linux-amd64 o linux-arm64")
    parser.add_argument(
        "--requires-server",
        default="",
        help="versione minima del demone (default: quella dichiarata in serverd.go)",
    )
    parser.add_argument(
        "--signer",
        default="",
        help="binario nasbox-sign-manifest: se presente, il manifesto viene "
        "firmato prima di essere pubblicato (niente finestra col manifesto "
        "senza firma, che i client rifiutano)",
    )
    parser.add_argument(
        "--sign-key",
        default="",
        help="chiave privata Ed25519 per --signer (richiesta se --signer e' dato)",
    )
    parser.add_argument(
        "--keep",
        type=int,
        default=2,
        help="versioni da conservare nel canale (corrente inclusa, minimo 1)",
    )
    parser.add_argument(
        "--version-file",
        default="client-go/internal/version/version.go",
    )
    args = parser.parse_args()

    if bool(args.signer) != bool(args.sign_key):
        raise SystemExit("--signer e --sign-key vanno dati insieme")

    repo = Path(__file__).resolve().parents[1]
    version = read_version(repo / args.version_file)
    requires_server = args.requires_server or read_server_version(
        repo / "client-go/internal/serverd/serverd.go"
    )
    binary = Path(args.binary).expanduser().resolve()
    if not binary.is_file():
        raise SystemExit(f"binario non trovato: {binary}")
    content = binary.read_bytes()
    digest = hashlib.sha256(content).hexdigest()

    dest = Path(args.dest_dir).expanduser().resolve()
    dest.mkdir(parents=True, exist_ok=True)
    artifact = f"nasbox-go-{version}"
    target = dest / artifact
    tmp = dest / (artifact + ".tmp")
    shutil.copy2(binary, tmp)
    tmp.replace(target)
    target.chmod(0o755)

    manifest = {
        "version": version,
        "channel": "go-stable",
        "artifact": artifact,
        "sha256": digest,
        "size": len(content),
        "notes": args.notes,
        "changelog": changelog_section(repo / "CHANGELOG.md", version),
        "target": args.target,
        "requires_server": requires_server,
        "published_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
    }
    manifest_tmp = dest / "manifest-go.json.tmp"
    manifest_tmp.write_text(
        json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    sig_dest = dest / "manifest-go.json.sig"
    if args.signer:
        # Sign the not-yet-published manifest first, then swap signature and
        # manifest back to back: clients never observe a manifest whose
        # signature belongs to the previous release. (Publishing first and
        # signing in a separate manual step left exactly that window.)
        sig_tmp = dest / "manifest-go.json.sig.tmp"
        subprocess.run(
            [args.signer, "-key", args.sign_key, "-manifest", str(manifest_tmp), "-output", str(sig_tmp)],
            check=True,
        )
        sig_tmp.replace(sig_dest)
        manifest_tmp.replace(dest / "manifest-go.json")
        print(f"firmato  : {sig_dest.name} (prima dello swap del manifesto)")
    else:
        manifest_tmp.replace(dest / "manifest-go.json")
        print(
            "ATTENZIONE: manifesto pubblicato SENZA firma; firmarlo subito con "
            "nasbox-sign-manifest o i client rifiuteranno l'aggiornamento.",
            file=sys.stderr,
        )

    removed = prune_channel(dest, version, max(1, args.keep))

    print(f"versione : {version} (canale go-stable)")
    print(f"archivio : {artifact}  {len(content)} byte")
    print(f"sha256   : {digest}")
    print(f"cartella : {dest}")
    if removed:
        print(f"rimossi  : {', '.join(removed)}")


if __name__ == "__main__":
    main()
