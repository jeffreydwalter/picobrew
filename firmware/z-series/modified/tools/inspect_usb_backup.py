#!/usr/bin/env python3
"""Inspect the storage layout in a private Z-series Hub USB backup, offline."""

import argparse
import io
import json
from pathlib import Path
import secrets
import struct
import sys
import zipfile

FIRMWARE = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(FIRMWARE / "common/tools"))
import esp_usb
from esp_stock_partitions import Partition, partitions, qualify_install_layout, selected_app_slice


class InspectionError(ValueError):
    """Only fixed messages from this class may be displayed to the operator."""


def read_capture(path):
    try:
        data = esp_usb.private_files.read_regular(path, 16 * esp_usb.MIB + 8192, private=True)
    except OSError:
        raise InspectionError("Could not read the owner-private Hub backup.") from None

    try:
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            entries = archive.infolist()
            if (sorted(i.filename for i in entries) != ["flash.bin", "identity.json"]
                    or any(i.compress_type != zipfile.ZIP_STORED or i.flag_bits & 1 for i in entries)
                    or archive.getinfo("identity.json").file_size > 4096):
                raise ValueError
            metadata = json.loads(archive.read("identity.json"))
            identity = esp_usb.Identity(**metadata["hardware"])
            if type(identity.size) is not int or type(identity.jedec) is not int:
                raise ValueError
            identity.check("z-series")
            if archive.getinfo("flash.bin").file_size != identity.size:
                raise ValueError
            flash = archive.read("flash.bin")
        # Use the USB restorer's validation of the family, device identity, full
        # digest, selected application and every occupied application slot.
        if len(flash) != identity.size or metadata != esp_usb.backup_metadata(flash, identity, "z-series"):
            raise ValueError
        return flash, metadata["oem_version"]
    except (zipfile.BadZipFile, ValueError, TypeError, KeyError, RuntimeError, OverflowError, struct.error):
        # An invalid label, archive member, filesystem name or path may be private.
        raise InspectionError("The archive did not verify as a complete stock Z-series Hub backup.") from None


def partition_inventory(flash, table):
    entries = json.loads((FIRMWARE / "upstream-manifest.json").read_bytes())["files"]
    originals = {esp_usb.z_profile.VERSIONS[e["source_path"]]: e
                 for e in entries if e["source_path"] in esp_usb.z_profile.VERSIONS}
    result = []
    for p in sorted(table, key=lambda p: p.offset):
        row = {"type": p.kind, "subtype": p.subtype, "offset": p.offset, "bytes": p.size}
        if p.kind == 0:
            start = p.offset
            row["stock_application"] = None
            for version, entry in originals.items():
                size = entry["size"]
                if size <= p.size and esp_usb.sha(memoryview(flash)[start:start + size]) == entry["sha256"]:
                    row["stock_application"] = version
                    start += size
                    break
            # Stock identity checks cover an image prefix. Other bytes in the same
            # partition may be stale or private and must remain unclassified.
            row["unused_bytes_erased"] = flash.count(0xff, start, p.end) == p.end - start
            if 0x10 <= p.subtype < 0x20:
                row["fits_oem_119_image"] = p.size >= originals["0.0.119"]["size"]
        result.append(row)
    return result


def inspect_backup(path):
    flash, oem_version = read_capture(path)
    try:
        version, release = esp_usb.reference("z-series")
    except (OSError, ValueError, zipfile.BadZipFile, KeyError):
        raise InspectionError("The local standalone Z release package did not verify.") from None
    if "recovery.bin" not in release:
        raise InspectionError("The local Z release does not contain a protected recovery image.")

    table = partitions(flash)
    inventory = partition_inventory(flash, table)
    table_offset = esp_usb.esp_stock_partitions.TABLE
    reference_table = release["partitions.bin"]
    same_table = flash[table_offset:table_offset + len(reference_table)] == reference_table
    reference_loader = release["bootloader.bin"]
    loader = flash[0x1000:0x1000 + len(reference_loader)]
    # The installer's loader comparison permits the chip-specific flash parameters
    # and associated trailing image digest, or a bootloader already using the table.
    end = len(reference_loader) - (32 if reference_loader[23] else 0)
    same_code = (loader[:2] == reference_loader[:2] and loader[4:end] == reference_loader[4:end])
    try:
        qualify_install_layout(flash, preserve_z_eeprom=True)
        preserved_regions = True
    except ValueError:
        preserved_regions = False

    eeprom = Partition("eeprom", 1, 0x99, 0x290000, esp_usb.SECTOR)
    filesystems = [p for p in table if (p.kind, p.subtype) == (1, 0x82)]
    known_data = all(p.kind == 0 or p == eeprom or (p.kind, p.subtype) in ((1, 0), (1, 2), (1, 0x82))
                     for p in table)
    selector = next((p for p in table if (p.kind, p.subtype) == (1, 0)), None)
    selector_available = ((selector.offset, selector.size) == (0xe000, 0x2000) if selector
                          else not flash[0xe000:0x10000].strip(b"\xff"))
    files_fit = None
    if known_data and len(filesystems) <= 1:
        source = flash[filesystems[0].offset:filesystems[0].end] if filesystems else b""
        seed = flash[eeprom.offset:eeprom.offset + 120] if eeprom in table else None
        try:
            # Include the space needed for a pairing key without using or saving a
            # real key. The USB migration routine verifies logical files and metadata.
            esp_usb.esp_provisioning.migrate_z_files(
                source, release["spiffs.bin"], secrets.token_hex(32), paired=False, board_seed=seed)
            files_fit = True
        except (ValueError, KeyError, IndexError, struct.error):
            files_fit = False
    return {
        "schema_version": 1,
        "scope": "saved ESP32 storage only",
        "stock_version": oem_version,
        "reference_version": version,
        "flash_bytes": len(flash),
        "selected_app_offset": selected_app_slice(flash).start,
        "partitions": inventory,
        "partition_table_change_required": not same_table,
        "storage_checks": {
            "reference_bootloader_compatible": loader[2] == reference_loader[2] and (same_code or same_table),
            "reference_layout_accepts_data_regions": preserved_regions and known_data,
            "unused_application_tails_erased": all(row.get("unused_bytes_erased", True) for row in inventory),
            "boot_selection_area_available": selector_available,
            "one_or_fewer_filesystems": len(filesystems) <= 1,
            "filesystem_and_board_settings_migrate": files_fit,
        },
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("backup", type=Path, help="local owner-private original.zip from the Hub")
    args = parser.parse_args()
    try:
        report = inspect_backup(args.backup)
    except InspectionError as exc:
        parser.exit(1, f"{exc}\n")
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
