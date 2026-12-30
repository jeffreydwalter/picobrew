import binascii
import hashlib
import json
from pathlib import Path
import struct
import subprocess
import sys
import tempfile
import unittest
import zipfile

MODIFIED = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(MODIFIED / "tools"))
import usb_profile
import inspect_usb_backup
from esp_stock_partitions import partitions, qualify_install_layout, selected_app_slice

FACTORY = (0, 0, 0x10000, 0x1f0000, b"factory")
NVS = (1, 2, 0x9000, 0x5000, b"nvs")
OTA = (1, 0, 0xe000, 0x2000, b"otadata")
FS = (1, 0x82, 0x200000, 0x200000, b"spiffs")


def put_table(flash, rows, md5=True):
    table = b"".join(struct.pack("<HBBII16sI", 0x50aa, *r, 0) for r in rows)
    if md5:
        table += b"\xeb\xeb" + b"\xff" * 14 + hashlib.md5(table).digest()
    flash[0x8000:0x9000] = table.ljust(0x1000, b"\xff")


def make_flash(rows=(NVS, OTA, FACTORY, FS), version="119"):
    flash = bytearray(b"\xff" * 0x400000)
    address = 0x40078000
    boot = struct.pack("<BBBBI16xII", 0xe9, 1, 2, 0x20, address, address, 4) + bytes(4)
    boot = boot.ljust(47, b"\x00") + b"\xef"
    flash[0x1000:0x1000 + len(boot)] = boot
    put_table(flash, rows)
    app = (MODIFIED.parent / "oem" / "upstream" / f"zseries_0_0_{version}.bin").read_bytes()
    flash[0x10000:0x10000 + len(app)] = app
    return flash


def put_selection(flash, offset, seq, state=0xffffffff):
    record = struct.pack("<I", seq)
    flash[offset:offset + 32] = record + b"\xff" * 20 + struct.pack(
        "<II", state, binascii.crc32(record, 0xffffffff))


class ZStockUSBTests(unittest.TestCase):
    def test_archived_sources_and_model_rules(self):
        for version in ("116", "119"):
            flash = make_flash(version=version)
            for model in ("z-series", "z1", "z2", "z3", "z4"):
                self.assertEqual(usb_profile.qualify_stock(flash, model), "0.0." + version)
            with self.assertRaisesRegex(ValueError, "module"):
                usb_profile.qualify_install_layout(flash, "z2")
            if version == "119":
                usb_profile.qualify_install_layout(flash, "z-series")
            else:
                with self.assertRaisesRegex(ValueError, "0.0.119"):
                    usb_profile.qualify_install_layout(flash, "z-series")

    def test_nonbootable_or_altered_input(self):
        flash = make_flash()
        for pos in (0x1000, 0x102f, 0x10100):
            with self.subTest(offset=pos):
                flash[pos] ^= 1
                with self.assertRaises(ValueError):
                    usb_profile.qualify_stock(flash, "z-series")
                flash[pos] ^= 1

    def test_legacy_table_and_corrupt_table(self):
        flash = make_flash()
        put_table(flash, (NVS, FACTORY, FS), md5=False)
        self.assertEqual(selected_app_slice(flash), slice(0x10000, 0x200000))
        put_table(flash, (NVS, FACTORY, FS))
        flash[0x8000 + 3 * 32 + 20] ^= 1
        with self.assertRaisesRegex(ValueError, "checksum"):
            partitions(flash)
        put_table(flash, (NVS, OTA, FACTORY, (0, 0x10, 0x10000, 0x10000, b"ota_0")))
        with self.assertRaisesRegex(ValueError, "Overlapping"):
            partitions(flash)

    def test_only_hash_boot_selected_slot(self):
        rows = (NVS, OTA, (0, 0x10, 0x10000, 0x1f0000, b"ota_0"),
                (0, 0x11, 0x200000, 0x200000, b"ota_1"))
        flash = make_flash(rows)
        self.assertEqual(usb_profile.qualify_stock(flash, "z-series"), "0.0.119")
        # ESP-IDF's CRC for selection 1 is 0x4743989a.
        put_selection(flash, 0xe000, 1)
        self.assertEqual(flash[0xe01c:0xe020], bytes.fromhex("9a984347"))
        put_selection(flash, 0xf000, 2)
        self.assertEqual(selected_app_slice(flash), slice(0x200000, 0x400000))
        with self.assertRaisesRegex(ValueError, "does not match"):
            usb_profile.qualify_stock(flash, "z-series")
        flash[0xf01c] ^= 1
        with self.assertRaisesRegex(ValueError, "boot selection"):
            selected_app_slice(flash)
        put_selection(flash, 0xf000, 3, state=1)
        with self.assertRaisesRegex(ValueError, "boot selection"):
            selected_app_slice(flash)

    def test_private_regions_survive_conversion(self):
        flash = make_flash()
        flash[0x9100] = 41
        qualify_install_layout(flash)
        for rows, unmatched in [
                ((FACTORY, OTA, FS), "NVS"),
                ((NVS, OTA, FACTORY, (1, 1, 0x200000, 0x1000, b"phy")), "displace"),
                ((NVS, FACTORY, (1, 0, 0x200000, 0x2000, b"ota")), "OTA")]:
            put_table(flash, rows)
            with self.assertRaisesRegex(ValueError, unmatched):
                qualify_install_layout(flash)
        put_table(flash, (NVS, OTA, FACTORY))
        for pos in (0x4000, 0x8c00, 0x201000):
            flash[pos] = 41
            with self.assertRaisesRegex(ValueError, "Unidentified"):
                qualify_install_layout(flash)
            flash[pos] = 0xff

    def test_every_occupied_app_slot_must_be_stock(self):
        rows = (NVS, OTA, (0, 0x10, 0x10000, 0x1f0000, b"ota_0"),
                (0, 0x11, 0x200000, 0x200000, b"ota_1"))
        flash = make_flash(rows)
        original = (MODIFIED.parent / "oem/upstream/zseries_0_0_116.bin").read_bytes()
        flash[0x200000:0x200000 + len(original)] = original
        self.assertEqual(usb_profile.qualify_stock(flash, "z-series"), "0.0.119")
        put_selection(flash, 0xe000, 2)
        self.assertEqual(usb_profile.qualify_stock(flash, "z-series"), "0.0.116")
        flash[0x10001] ^= 1
        with self.assertRaisesRegex(ValueError, "ota_0"):
            usb_profile.qualify_stock(flash, "z-series")


class SavedZBackupTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.identity = inspect_usb_backup.esp_usb.Identity("ESP32", "020102030405", 0x1640ef, 0x400000)
        self.original = inspect_usb_backup.esp_usb.backup_path(
            Path(directory.name).absolute() / "data", self.identity)

    def save(self, flash):
        inspect_usb_backup.esp_usb.save_original(self.original, flash, self.identity, "z1")

    def test_saved_116_storage_preflight_only(self):
        eeprom = (1, 0x99, 0x290000, 0x1000, b"eeprom")
        fs = (1, 0x82, 0x291000, 0x16f000, b"spiffs")
        flash = make_flash((NVS, OTA, FACTORY, eeprom, fs), "116")
        usb = inspect_usb_backup.esp_usb
        release, components = usb.reference("z-series")
        loader = components["bootloader.bin"]
        flash[0x1000:0x1000 + len(loader)] = loader
        flash[0x290000:0x290078] = bytes(120)
        flash[0x29000c:0x290016] = b"secretssid"
        flash[0x29002c:0x290036] = b"secretpass"
        self.save(flash)
        original_bytes = self.original.read_bytes()
        process = subprocess.run([sys.executable, str(MODIFIED / "tools/inspect_usb_backup.py"),
                                  str(self.original)], check=True, text=True, capture_output=True)
        report = json.loads(process.stdout)
        self.assertEqual(report["scope"], "saved ESP32 storage only")
        self.assertEqual(report["stock_version"], "0.0.116")
        self.assertEqual(report["reference_version"], release)
        self.assertEqual(report["flash_bytes"], len(flash))
        self.assertEqual(report["selected_app_offset"], 0x10000)
        self.assertTrue(report["partition_table_change_required"])
        self.assertTrue(all(report["storage_checks"].values()))
        for secret in (self.identity.mac, str(self.original), "secretpass", "secretssid", usb.sha(flash)):
            self.assertNotIn(secret, process.stdout + process.stderr)
        self.assertEqual(self.original.read_bytes(), original_bytes)
        self.assertEqual(list(self.original.parent.iterdir()), [self.original])
        with self.assertRaisesRegex(ValueError, "0.0.119"):
            usb.install_target(flash, "z-series")

    def test_unrecognized_data_partition_is_reported_without_its_name(self):
        flash = make_flash((NVS, OTA, FACTORY, (1, 0x88, 0x200000, 0x1000, b"private-label")), "116")
        self.save(flash)
        report = inspect_usb_backup.inspect_backup(self.original)
        self.assertFalse(report["storage_checks"]["reference_layout_accepts_data_regions"])
        self.assertFalse(report["storage_checks"]["reference_bootloader_compatible"])
        self.assertIsNone(report["storage_checks"]["filesystem_and_board_settings_migrate"])
        self.assertNotIn("private-label", json.dumps(report))

    def test_inactive_ota_capacity_and_private_application_tail(self):
        slot0 = (0, 0x10, 0x10000, 0x1a0000, b"ota_0")
        slot1 = (0, 0x11, 0x1b0000, 0x180000, b"ota_1")
        flash = make_flash((NVS, OTA, slot0, slot1), "116")
        flash[0x1afff0:0x1afff8] = b"redacted"
        self.save(flash)
        report = inspect_usb_backup.inspect_backup(self.original)
        apps = [p for p in report["partitions"] if p["type"] == 0]
        self.assertEqual([(p["stock_application"], p["unused_bytes_erased"], p["fits_oem_119_image"])
                          for p in apps], [("0.0.116", False, True), (None, True, False)])
        self.assertFalse(report["storage_checks"]["unused_application_tails_erased"])
        self.assertNotIn("redacted", json.dumps(report))

    def test_readback_rejects_mismatched_identity_or_digest(self):
        usb = inspect_usb_backup.esp_usb
        flash = make_flash(version="116")
        metadata = usb.backup_metadata(flash, self.identity, "z1")
        for change in ({"oem_version": "0.0.119"}, {"flash_sha256": "0" * 64},
                       {"hardware": {**metadata["hardware"], "size": 8 * usb.MIB}}):
            with self.subTest(change=change):
                with usb.private_files.new_private_file(self.original) as f, zipfile.ZipFile(f, "w") as z:
                    z.writestr("identity.json", json.dumps({**metadata, **change}))
                    z.writestr("flash.bin", flash)
                with self.assertRaisesRegex(inspect_usb_backup.InspectionError, "complete stock Z-series"):
                    inspect_usb_backup.inspect_backup(self.original)
                self.original.unlink()


if __name__ == "__main__":
    unittest.main()
