#!/usr/bin/env python3
"""Validate the default and immutable-image local product Compose models."""
from __future__ import annotations

import json
import os
import tempfile
from pathlib import Path

import product_dev


API_IMAGE = (
    "ghcr.io/mojtaba-arvin/ghif-api@sha256:"
    + "a" * 64
)
WORKER_IMAGE = (
    "ghcr.io/mojtaba-arvin/ghif-worker@sha256:"
    + "b" * 64
)


def compose_config(env_file: Path) -> dict:
    result = product_dev.compose(
        "config",
        "--format",
        "json",
        capture_output=True,
        env_file=env_file,
    )
    return json.loads(result.stdout)


def main() -> int:
    keys = ("GHIF_API_IMAGE", "GHIF_WORKER_IMAGE", "GHIF_PRODUCT_E2E")
    original = {key: os.environ.get(key) for key in keys}
    try:
        with tempfile.TemporaryDirectory(prefix="ghif-product-compose-") as directory:
            env_file = Path(directory) / ".env.product.local"
            product_dev.write_environment_file(env_file)

            os.environ["GHIF_API_IMAGE"] = ""
            os.environ["GHIF_WORKER_IMAGE"] = ""
            os.environ.pop("GHIF_PRODUCT_E2E", None)
            default_services = compose_config(env_file)["services"]
            assert default_services["ghif-api"]["image"] == "ghif-api:local"
            assert default_services["ghif-worker"]["image"] == "ghif-worker:local"
            assert default_services["ghif-api"].get("build")
            assert default_services["ghif-worker"].get("build")

            os.environ["GHIF_API_IMAGE"] = API_IMAGE
            os.environ["GHIF_WORKER_IMAGE"] = WORKER_IMAGE
            pinned_services = compose_config(env_file)["services"]
            assert pinned_services["ghif-api"]["image"] == API_IMAGE
            assert pinned_services["ghif-worker"]["image"] == WORKER_IMAGE
            assert not pinned_services["ghif-api"].get("build")
            assert not pinned_services["ghif-worker"].get("build")
            for service in product_dev.VOXPIPE_BUILD_SERVICES:
                assert pinned_services[service].get("build"), (
                    f"{service} must retain its VoxPipe source build"
                )

        print("Default GHif source builds and immutable GHif image override both validated.")
        print("VoxPipe source builds remain enabled when GHif images are pinned.")
        return 0
    finally:
        for key, value in original.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value


if __name__ == "__main__":
    raise SystemExit(main())
