"""Owner-approved defaults other than hidden for newly supported placement entries.

A newly supported optional placement starts hidden (policy.failures), and a control is credited as rendering a
registered placement only while that default is hidden (web_host_guard.projection_credit). The table at PATH lists the
exceptions the owner approved, one row per entry: its region, the exact scopes, the default and where it was approved.
Callers read the table from the trusted Git base, never from the change itself, so a row lands in a change of its own
before the change that relies on it (docs/architecture/core-ui-governance.md, "Approved defaults").

The table is frozen as a transitional mechanism (#36134). Rows that already exist at the freeze keep the legacy
shape (source/date/words); every row a change adds or modifies must additionally carry ``approval.url``, a verifiable
public permalink to the owner's approval. ``freeze_problems`` applies that rule against the trusted base table.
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
# A public permalink on the repository's own tracker: an issue/PR page or a specific comment. The anchor is optional so
# an approval recorded in the issue body still verifies; the host and path are fixed, so a PR cannot point at an
# internal or arbitrary page.
LINK = re.compile(r"^https://github\.com/nwverse/persona/(?:issues|pull)/[1-9][0-9]*(?:#issuecomment-[0-9]+)?$")
APPROVAL_FIELDS = {"source", "date", "words", "url"}


class Approval(NamedTuple):
    default: str
    source: str
    date: str
    url: str | None = None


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
        if not isinstance(approval, dict) or not {"source", "date", "words"} <= set(approval) \
                or not set(approval) <= APPROVAL_FIELDS:
            raise ValueError(f"{where}: approval needs source (#<PR or issue>), date (YYYY-MM-DD), the owner's words "
                             "and optionally a public url")
        if not isinstance(approval["source"], str) or not SOURCE.match(approval["source"]) \
                or not isinstance(approval["date"], str) or not DATE.match(approval["date"]) \
                or not isinstance(approval["words"], str) or not approval["words"].strip():
            raise ValueError(f"{where}: approval needs source (#<PR or issue>), date (YYYY-MM-DD) and the owner's words")
        url = approval.get("url")
        if url is not None and (not isinstance(url, str) or not LINK.match(url)):
            raise ValueError(f"{where}: approval.url must be a public nwverse/persona issue or pull permalink "
                             "(optionally an #issuecomment-<id> anchor)")
        for scope in scopes:
            host, form_factor = scope.split(":")
            key = Key(region, entry, host, form_factor)
            if key in approved:
                raise ValueError(f"{where}: {key} is approved twice")
            approved[key] = Approval(default, approval["source"], approval["date"], url)
    return approved


def freeze_problems(before, after):
    """Frozen-table rule (#36134): rows added or changed relative to the trusted base need a public approval link.

    ``before`` is the parsed base table and ``after`` the parsed candidate table. The single grandfathered row present
    at the freeze is unchanged, so it stays valid without a url. A row the change only re-labels or re-dates counts
    as changed and must carry the link; the rule is fail-closed.
    """
    problems = []
    for key in sorted(set(after) - set(before)):
        approval = after[key]
        if not approval.url:
            problems.append(
                f"{PATH}: new frozen transition row {key} needs approval.url: a verifiable public "
                "https://github.com/nwverse/persona issue/PR comment permalink to the owner's approval "
                "(a #<number> plus relayed words is not enough; see #36134)")
    for key in sorted(set(before) & set(after)):
        old, new = before[key], after[key]
        if old == new:
            continue
        # A change that only supplies the missing link is the intended upgrade and needs no new link; any other edit
        # to a grandfathered row re-opens the exemption and must cite the approval publicly.
        if new.url and old.url is None and new._replace(url=None) == old:
            continue
        if not new.url:
            problems.append(
                f"{PATH}: changed frozen transition row {key} needs approval.url: a verifiable public "
                "https://github.com/nwverse/persona issue/PR comment permalink to the owner's approval (#36134)")
    return problems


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
