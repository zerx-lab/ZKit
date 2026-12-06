import hashlib
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest

from backup import digest, restore, verified


def archive(path, filename, content):
    with tarfile.open(path, "w") as bundle:
        root = tarfile.TarInfo(".")
        root.type = tarfile.DIRTYPE
        bundle.addfile(root)
        entry = tarfile.TarInfo(f"./{filename}")
        entry.size = len(content)
        bundle.addfile(entry, io.BytesIO(content))


class BackupFormatTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.source = Path(temporary.name)
        archive(self.source / "postgres.tar", "PG_VERSION", b"17\n")
        archive(self.source / "uploads.tar", "image.png", b"file contents\n")
        self.write_manifest()

    def write_manifest(self):
        checksums = {path.name: hashlib.sha256(path.read_bytes()).hexdigest()
                     for path in self.source.glob("*.tar")}
        (self.source / "manifest.json").write_text(json.dumps({
            "version": 1,
            "project": "source",
            "postgres_image_id": "sha256:" + "1" * 64,
            "sha256": checksums,
        }), encoding="utf-8")

    def test_digest_covers_archive_after_write(self):
        with tempfile.TemporaryFile() as stream:
            content = (self.source / "postgres.tar").read_bytes()
            stream.write(content)
            self.assertEqual(digest(stream), hashlib.sha256(content).hexdigest())
            self.assertEqual(stream.read(), content)

    def test_verifies_both_archives_and_returns_their_payloads(self):
        with verified(self.source) as (_, streams):
            with tarfile.open(fileobj=streams["pgdata"]) as bundle:
                self.assertEqual(bundle.extractfile("./PG_VERSION").read(), b"17\n")
            with tarfile.open(fileobj=streams["uploads"]) as bundle:
                self.assertEqual(bundle.extractfile("./image.png").read(), b"file contents\n")

    def test_restore_rejects_a_corrupt_member_before_touching_docker(self):
        with (self.source / "uploads.tar").open("ab") as blob:
            blob.write(b"changed")
        with self.assertRaisesRegex(ValueError, "SHA-256 mismatch for uploads.tar"):
            restore("recovery", self.source)

    def test_restore_requires_the_entire_pair(self):
        (self.source / "uploads.tar").unlink()
        with self.assertRaises(FileNotFoundError):
            restore("recovery", self.source)

    def test_restore_rejects_other_postgres_major_versions(self):
        archive(self.source / "postgres.tar", "PG_VERSION", b"16\n")
        self.write_manifest()
        with self.assertRaisesRegex(ValueError, "only PostgreSQL 17"):
            restore("recovery", self.source)

    def test_restore_rejects_links_even_when_the_archive_matches_its_checksum(self):
        with tarfile.open(self.source / "uploads.tar", "a") as bundle:
            link = tarfile.TarInfo("shortcut.png")
            link.type = tarfile.SYMTYPE
            link.linkname = "image.png"
            bundle.addfile(link)
        self.write_manifest()
        with self.assertRaisesRegex(ValueError, "unsupported archive entry 'shortcut.png'"):
            restore("recovery", self.source)
