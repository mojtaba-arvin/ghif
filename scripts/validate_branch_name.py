#!/usr/bin/env python3
"""Expose Ghif's canonical branch validator through the portable hook contract."""

from __future__ import annotations

from check_branch_name import is_valid_branch_name as _is_valid_branch_name


def is_valid_branch_name(name: str) -> bool:
    """Return the result from Ghif's single canonical branch-name policy."""
    return _is_valid_branch_name(name)
