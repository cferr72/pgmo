import importlib.util
import os
import pathlib
import stat
import subprocess
import tempfile
import unittest
from unittest import mock

ROOT = pathlib.Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("lab", ROOT / "scripts/lab.py")
lab = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(lab)


def set_lab_root(path):
    previous = (lab.ROOT, lab.ENV_FILE, lab.PGPASS_FILE, lab.SERVICE_FILE)
    lab.ROOT = path
    lab.ENV_FILE = path / ".pgmo-replication-lab.env"
    lab.PGPASS_FILE = path / ".pgmo-replication-lab.pgpass"
    lab.SERVICE_FILE = path / ".pgmo-replication-lab.pg_service.conf"
    return previous


def restore_lab_root(previous):
    lab.ROOT, lab.ENV_FILE, lab.PGPASS_FILE, lab.SERVICE_FILE = previous


class LabTests(unittest.TestCase):
    def test_supported_versions_and_data_directories(self):
        self.assertEqual(lab.version_metadata("15.20")["LAB_PGDATA"], "/var/lib/postgresql/data")
        self.assertEqual(lab.version_metadata("18.7")["LAB_PGDATA"], "/var/lib/postgresql/18/docker")
        for version in lab.VERSIONS:
            self.assertEqual(lab.version_metadata(version)["LAB_VERSION"], version)
        with self.assertRaises(ValueError):
            lab.version_metadata("14.17")

    def test_runner_invokes_real_api_scenarios(self):
        source = (ROOT / "scripts/lab.py").read_text()
        for token in (
            "TestPrimaryReplicationAPIs", "TestStandbyReplicationAPIs",
            "TestLiveLogicalReplication", "TestAsynchronousReplicationAPI",
            "TestWALSenderLagValidityForMonitor",
            "TestSynchronousReplicationAPI", "TestCascadeReplicationAPI",
            "TestDisconnectedStandby", "TestPromotedServerAPIs",
        ):
            with self.subTest(token=token):
                self.assertIn(token, source)
        self.assertFalse((ROOT / "queries").exists())

    def test_compose_is_local_and_project_scoped(self):
        compose = (ROOT / "compose.yaml").read_text()
        self.assertIn("postgres:${LAB_VERSION:-18.7}", compose)
        self.assertIn('"127.0.0.1:${PRIMARY_PORT:-55418}:5432"', compose)
        self.assertIn('"127.0.0.1:${STANDBY_PORT:-55419}:5432"', compose)
        self.assertIn('"127.0.0.1:${CASCADE_PORT:-55420}:5432"', compose)
        self.assertIn("pgmo-replication-lab_net", compose)
        self.assertNotIn("internal: true", compose)
        self.assertIn('PROJECT = "pgmo-replication-lab"', (ROOT / "scripts/lab.py").read_text())
        self.assertIn("project_lock()", (ROOT / "scripts/lab.py").read_text())

    def test_generated_credentials_are_ignored_and_cleanup_is_scoped(self):
        ignore = (ROOT / ".gitignore").read_text()
        for item in (".pgmo-replication-lab.env", ".pgmo-replication-lab.pgpass",
                     ".pgmo-replication-lab.pg_service.conf"):
            self.assertIn(item, ignore)
        source = (ROOT / "scripts/lab.py").read_text()
        self.assertIn('"--volumes", "--remove-orphans"', source)
        self.assertIn('f"{PROJECT}_{tier}{major}"', source)
        self.assertIn('path.unlink()', source)

    def test_generated_credential_files_are_private(self):
        with tempfile.TemporaryDirectory() as tmp:
            previous = set_lab_root(pathlib.Path(tmp))
            try:
                env_file = lab.ENV_FILE
                env_file.write_text(lab.GENERATED + "LAB_SUPERUSER_PASSWORD=previous\n")
                env_file.chmod(0o644)
                lab.ensure_env("15.20")
                for path in (lab.ENV_FILE, lab.PGPASS_FILE, lab.SERVICE_FILE):
                    mode = stat.S_IMODE(path.stat().st_mode)
                    name = path.name
                    self.assertEqual(mode, 0o600, name)
            finally:
                restore_lab_root(previous)

    def test_unowned_files_are_never_overwritten(self):
        with tempfile.TemporaryDirectory() as tmp:
            previous = set_lab_root(pathlib.Path(tmp))
            try:
                unrelated = lab.ROOT / ".env"
                unrelated.write_text("keep me\n")
                lab.ENV_FILE.write_text("user-managed settings\n")
                with self.assertRaisesRegex(RuntimeError, "refusing to overwrite"):
                    lab.ensure_env("15.20")
                self.assertEqual(unrelated.read_text(), "keep me\n")
                self.assertEqual(lab.ENV_FILE.read_text(), "user-managed settings\n")
            finally:
                restore_lab_root(previous)

    def test_configured_ports_match_client_dsns(self):
        with tempfile.TemporaryDirectory() as tmp:
            previous = set_lab_root(pathlib.Path(tmp))
            try:
                with mock.patch.dict(os.environ, {
                    "PRIMARY_PORT": "56418", "STANDBY_PORT": "56419", "CASCADE_PORT": "56420",
                }):
                    lab.ensure_env("15.20")
                    env = lab.client_env()
                self.assertIn("port=56418", env["PGMO_PRIMARY_DSN"])
                self.assertIn("port=56419", env["PGMO_STANDBY_DSN"])
                self.assertIn("port=56420", env["PGMO_CASCADE_DSN"])
                self.assertIn("user=lab_monitor", env["PGMO_MONITOR_DSN"])
                self.assertIn("port=56418", env["PGMO_MONITOR_DSN"])
                self.assertIn("56418", lab.PGPASS_FILE.read_text())
                self.assertIn("lab_monitor", lab.PGPASS_FILE.read_text())
            finally:
                restore_lab_root(previous)

    def test_validate_cleans_up_even_when_a_check_fails(self):
        with mock.patch.object(lab, "down") as down, \
             mock.patch.object(lab, "up"), \
             mock.patch.object(lab, "validate", side_effect=RuntimeError("expected failure")):
            with self.assertRaisesRegex(RuntimeError, "expected failure"):
                lab.validate_run("15.20")
        self.assertEqual(down.call_count, 2)

    def test_concurrent_project_run_is_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            lock = pathlib.Path(tmp) / "lab.lock"
            with lab.project_lock(lock):
                with self.assertRaisesRegex(RuntimeError, "another .* run is active"):
                    with lab.project_lock(lock):
                        self.fail("second run acquired the project lock")

    def test_bootstrap_and_launcher_shell_syntax(self):
        for path in (ROOT / "lab.sh", ROOT / "scripts/bootstrap-standby.sh",
                     ROOT / "scripts/bootstrap-cascade.sh", ROOT / "init/primary/00-lab.sh"):
            subprocess.run(["bash", "-n", str(path)], check=True)
        standby = (ROOT / "scripts/bootstrap-standby.sh").read_text()
        cascade = (ROOT / "scripts/bootstrap-cascade.sh").read_text()
        self.assertIn("pg_basebackup", standby)
        self.assertIn("pg_basebackup -h standby", cascade)


if __name__ == "__main__":
    unittest.main()
