from __future__ import annotations

import os
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import MagicMock, patch

from scripts import product_dev


API_IMAGE = (
    "ghcr.io/mojtaba-arvin/ghif-api@sha256:"
    + "a" * 64
)
WORKER_IMAGE = (
    "ghcr.io/mojtaba-arvin/ghif-worker@sha256:"
    + "b" * 64
)


class PinnedGhifImageTests(unittest.TestCase):
    def test_pre_otp_snapshot_tolerates_mocked_compose_result(self) -> None:
        mocked_result = SimpleNamespace(
            returncode=MagicMock(),
            stdout=MagicMock(),
            stderr=MagicMock(),
        )
        with patch.object(
            product_dev.subprocess,
            "run",
            return_value=SimpleNamespace(returncode=0, stdout="docker-ready\\n", stderr=""),
        ), patch.object(product_dev, "compose", return_value=mocked_result):
            product_dev.record_pre_otp_runtime_state()

    def test_default_local_build_path_is_preserved(self) -> None:
        self.assertFalse(product_dev.pinned_ghif_images_enabled({}))

    def test_both_immutable_digests_enable_published_images(self) -> None:
        self.assertTrue(
            product_dev.pinned_ghif_images_enabled(
                {
                    "GHIF_API_IMAGE": API_IMAGE,
                    "GHIF_WORKER_IMAGE": WORKER_IMAGE,
                }
            )
        )

    def test_partial_image_configuration_fails_closed(self) -> None:
        with self.assertRaisesRegex(RuntimeError, "must be supplied together"):
            product_dev.pinned_ghif_images_enabled(
                {"GHIF_API_IMAGE": API_IMAGE}
            )

    def test_moving_tags_are_rejected(self) -> None:
        with self.assertRaisesRegex(RuntimeError, "immutable OCI sha256"):
            product_dev.pinned_ghif_images_enabled(
                {
                    "GHIF_API_IMAGE": "ghcr.io/mojtaba-arvin/ghif-api:main",
                    "GHIF_WORKER_IMAGE": WORKER_IMAGE,
                }
            )

    def test_pinned_images_select_no_build(self) -> None:
        with patch.dict(
            os.environ,
            {"GHIF_API_IMAGE": API_IMAGE, "GHIF_WORKER_IMAGE": WORKER_IMAGE},
        ), patch.object(
            product_dev, "write_environment_file", return_value={"VOXPIPE_TENANT_ID": "tenant"}
        ), patch.object(product_dev, "ensure_minio_image"), patch.object(
            product_dev, "compose"
        ) as compose, patch.object(product_dev, "wait_for_api"), patch.object(
            product_dev, "provision_test_identity", return_value=("account", "device", "token")
        ):
            product_dev.up()
        calls = [call.args for call in compose.call_args_list]
        self.assertIn(("build", *product_dev.VOXPIPE_BUILD_SERVICES), calls)
        self.assertIn(("up", "--no-build", "--detach"), calls)
        self.assertIn(("ps", "--all", "--format", "json"), calls)

    def test_default_source_build_selects_build(self) -> None:
        with patch.dict(os.environ, {"GHIF_API_IMAGE": "", "GHIF_WORKER_IMAGE": ""}), patch.object(
            product_dev, "write_environment_file", return_value={"VOXPIPE_TENANT_ID": "tenant"}
        ), patch.object(product_dev, "ensure_minio_image"), patch.object(
            product_dev, "compose"
        ) as compose, patch.object(product_dev, "wait_for_api"), patch.object(
            product_dev, "provision_test_identity", return_value=("account", "device", "token")
        ):
            product_dev.up()
        calls = [call.args for call in compose.call_args_list]
        self.assertIn(("up", "--build", "--detach"), calls)
        self.assertIn(("ps", "--all", "--format", "json"), calls)

    def test_partial_configuration_fails_before_environment_file_creation(self) -> None:
        with patch.dict(os.environ, {"GHIF_API_IMAGE": API_IMAGE, "GHIF_WORKER_IMAGE": ""}):
            with patch.object(product_dev, "write_environment_file") as write_environment:
                with self.assertRaisesRegex(RuntimeError, "must be supplied together"):
                    product_dev.up()
                write_environment.assert_not_called()

    def test_published_image_overlay_is_added_only_for_two_digests(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            env_file = Path(directory) / ".env.product.local"
            env_file.write_text("TEST=value\n", encoding="utf-8")
            with patch.dict(
                os.environ,
                {"GHIF_API_IMAGE": API_IMAGE, "GHIF_WORKER_IMAGE": WORKER_IMAGE},
            ), patch.object(product_dev.subprocess, "run") as run:
                product_dev.compose("config", env_file=env_file)
            command = run.call_args.args[0]
            self.assertIn(str(product_dev.PUBLISHED_GHIF_IMAGES_COMPOSE_FILE), command)

    def test_default_compose_path_does_not_add_published_image_overlay(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            env_file = Path(directory) / ".env.product.local"
            env_file.write_text("TEST=value\n", encoding="utf-8")
            with patch.dict(
                os.environ,
                {"GHIF_API_IMAGE": "", "GHIF_WORKER_IMAGE": ""},
            ), patch.object(product_dev.subprocess, "run") as run:
                product_dev.compose("config", env_file=env_file)
            command = run.call_args.args[0]
            self.assertNotIn(str(product_dev.PUBLISHED_GHIF_IMAGES_COMPOSE_FILE), command)


    def test_publish_workflow_exposes_gateway_correlation_for_main_dispatch(self) -> None:
        workflow = (
            Path(__file__).resolve().parents[1]
            / ".github"
            / "workflows"
            / "publish-containers.yml"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "run-name: Publish container images / ${{ github.event.inputs.gateway_request_id || github.sha }}",
            workflow,
        )
        self.assertIn("gateway_request_id:", workflow)
        self.assertIn("type: string", workflow)
        self.assertIn(
            "if: github.event_name != 'workflow_dispatch' || github.ref == 'refs/heads/main'",
            workflow,
        )


if __name__ == "__main__":
    unittest.main()
