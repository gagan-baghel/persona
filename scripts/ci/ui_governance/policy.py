"""Compare effective defaults, never the order or spelling of the declarations that produced them."""
from .parity import UNSUPPORTED, VISIBILITIES


def failures(before, after, approved=None, gated=None):
    """``approved`` ({Key: approvals.Approval}, read from the trusted base) lets a newly supported entry start at the
    exact default the owner approved for that scope; it changes nothing else.

    ``gated`` is a ``gates.Evaluation`` (or any object with ``regions`` and ``entries`` sets) describing region/entry
    bindings whose parent gate is objectively off by default in the trusted base. A newly supported entry under such a
    gate may start at any non-hidden value the catalog declares; the graduation transition is checked separately.
    """
    approved = approved or {}
    gated_regions = getattr(gated, "regions", frozenset()) or frozenset()
    gated_entries = getattr(gated, "entries", frozenset()) or frozenset()
    problems = []
    for key in sorted(before.keys() | after.keys()):
        old, new = before.get(key, UNSUPPORTED), after.get(key, UNSUPPORTED)
        if old == new:
            continue
        if old.protected:
            if not new.supported or not new.protected:
                problems.append(f"{key} loses a protected entry or its protection")
            elif old.default_visibility != new.default_visibility:
                problems.append(f"{key} changes a protected default: {old.default_visibility} -> {new.default_visibility}")
        elif not new.supported or new.default_visibility is None:
            continue
        elif not old.supported:
            approval = approved.get(key)
            gate_ok = key.region in gated_regions or (key.region, key.entry_id) in gated_entries
            if new.default_visibility != "hidden" and not (
                    (approval is not None and approval.default == new.default_visibility) or gate_ok):
                problems.append(f"{key} is newly supported: default must be hidden, not {new.default_visibility}"
                                + (f" (approved: {approval.default}, {approval.source})" if approval else ""))
        elif VISIBILITIES.index(new.default_visibility) > VISIBILITIES.index(old.default_visibility):
            problems.append(f"{key} increases exposure: {old.default_visibility} -> {new.default_visibility}")
    return problems
