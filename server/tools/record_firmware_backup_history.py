"""Refresh the Hub's backup-only index from the canonical repository.

Run with the full source checkout and its Git history:
    python3 server/tools/record_firmware_backup_history.py <previous-release-commit>

The argument identifies the deployment being superseded. Existing immutable
pins are preserved. Files enter the index only when the recorded ZIP hash and
the canonical download path agree in the same snapshot.
"""

import argparse
import hashlib
import io
import json
from pathlib import Path, PurePosixPath
import re
import subprocess
from zipfile import ZipFile


ROOT = Path(__file__).resolve().parents[2]
INDEX = ROOT / "server/internal/firmware/historical_backup_releases.json"


def git(*args):
    return subprocess.check_output(["git", "-C", ROOT, *args])


def collect(revision):
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("Supply the full commit ID of the prior canonical release")
    records = json.loads(INDEX.read_bytes()) if INDEX.exists() else []
    seen = {r["archive_sha256"] for r in records}
    # Prefer snapshots of master. Merged development builds could also have
    # been installed before all public versions were consolidated into 1.0.0.
    revisions = []
    for history in (["--first-parent"], ["--full-history", "--topo-order"]):
        revisions.extend(
            git("log", *history, "--format=%H", revision, "--", "firmware/releases.json")
            .decode().splitlines()
        )
    for commit in dict.fromkeys(revisions):
        catalog = json.loads(git("show", f"{commit}:firmware/releases.json"))
        for release in catalog["releases"]:
            if release.get("hub_ota_protocol") != 1 and release.get("ota_protocol") not in (
                "esp8266-ab-v1", "esp32-factory-v1",
            ):
                continue
            digest = release["archive_sha256"]
            if digest in seen:
                continue
            path = PurePosixPath(
                "firmware", release["model_family"], "modified", "releases",
                release["model"], release.get("display_variant", ""),
                release["firmware_version"] + ".zip",
            )
            blob = subprocess.run(
                ["git", "-C", ROOT, "show", f"{commit}:{path}"], capture_output=True
            )
            if blob.returncode or hashlib.sha256(blob.stdout).hexdigest() != digest:
                # Some intermediate commits changed the archive before the
                # catalog. A later matching snapshot can still supply this pin.
                continue
            record = {"catalog_commit": commit, **release}
            if release.get("ota_protocol") == "esp8266-ab-v1":
                with ZipFile(io.BytesIO(blob.stdout)) as archive:
                    bank = archive.read("bank-1.bin")
                    record["bank1_sha256"] = hashlib.sha256(bank).hexdigest()
                    record["bank1_bytes"] = len(bank)
            records.append(record)
            seen.add(digest)
    return records


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("revision")
    records = collect(parser.parse_args().revision)
    INDEX.write_text(json.dumps(records, indent=2) + "\n", encoding="utf-8")
