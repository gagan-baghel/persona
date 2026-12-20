"""Owner-approved defaults other than hidden for newly supported placement entries.

A newly supported optional placement starts hidden (policy.failures), and a control is credited as rendering a
registered placement only while that default is hidden (web_host_guard.projection_credit). The table at PATH lists the
exceptions the owner approved, one row per entry: its region, the exact scopes, the default and where it was approved.
Callers read the table from the trusted Git base, never from the change itself, so a row lands in a change of its own
before the change that relies on it (docs/architecture/core-ui-governance.md, "Approved defaults").
"""
import json
import re
from typing import NamedTuple

from .parity import Key

PATH = "spec/ui-governance/approved-defaults.json"
FIELDS = {"entry", "region", "scopes", "default", "approval"}
PLACEMENT_ID = re.compile(r"^(?:core|module)/[a-z0-9][a-z0-9./_-]*$")
SCOPE = re.compile(r"^(?:web|ios|macos|android|harmony):(?:compact|regular)$")
SOURCE = re.compile(r"^#[1-9][0-9]*$")
DATE = re.compile(r"^20[0-9]{2}-(?:0[1-9]|1[0-2])-(?:0[1-9]|[12][0-9]|3[01])$")


class Approval(NamedTuple):
    default: str
    source: str
    date: str


def parse(data):
    """{Key: Approval} for the table's rows, {} when there is no table. ValueError names the first malformed row."""
    if data is None:
        return {}
    table = json.loads(data.decode("utf-8") if isinstance(data, bytes) else data)
    rows = table.get("approved") if isinstance(table, dict) else None
    if not isinstance(rows, list):
        raise ValueError(f'{PATH}: expected an object with an "approved" list')
    approved = {}
    for number, row in enumerate(rows, 1):
        where = f"{PATH}: row {number}"
        if not isinstance(row, dict) or set(row) != FIELDS:
            raise ValueError(f"{where}: needs exactly {', '.join(sorted(FIELDS))}")
        entry, region, scopes, default, approval = (row[name] for name in ("entry", "region", "scopes", "default", "approval"))
        if not all(isinstance(value, str) and PLACEMENT_ID.match(value) for value in (entry, region)):
            raise ValueError(f"{where}: entry and region are core/ or module/ placement IDs")
        if default not in ("more", "pinned"):
            raise ValueError(f"{where}: default is more or pinned (a hidden default needs no approval)")
        if (not isinstance(scopes, list) or not scopes or len(set(scopes)) != len(scopes)
                or not all(isinstance(scope, str) and SCOPE.match(scope) for scope in scopes)):
            raise ValueError(f"{where}: scopes list each host:form factor once, such as web:regular")
        if (not isinstance(approval, dict) or set(approval) != {"source", "date", "words"}
                or not isinstance(approval["source"], str) or not SOURCE.match(approval["source"])
                or not isinstance(approval["date"], str) or not DATE.match(approval["date"])
                or not isinstance(approval["words"], str) or not approval["words"].strip()):
            raise ValueError(f"{where}: approval needs source (#<PR or issue>), date (YYYY-MM-DD) and the owner's words")
        for scope in scopes:
            host, form_factor = scope.split(":")
            key = Key(region, entry, host, form_factor)
            if key in approved:
                raise ValueError(f"{where}: {key} is approved twice")
            approved[key] = Approval(default, approval["source"], approval["date"])
    return approved


def changes(before, after):
    """One line per row a change adds to, changes in or removes from the table, for the checker to print."""
    lines = []
    for key in sorted(before.keys() | after.keys(), key=str):
        old, new = before.get(key), after.get(key)
        if old == new:
            continue
        if old is None:
            lines.append(f"approved default added: {key} = {new.default} ({new.source}, {new.date})")
        elif new is None:
            lines.append(f"approved default removed: {key} = {old.default} ({old.source}, {old.date})")
        else:
            lines.append(f"approved default changed: {key} = {old.default} -> {new.default} ({new.source}, {new.date})")
    return lines
