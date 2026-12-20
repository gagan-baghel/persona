"""Compare effective defaults, never the order or spelling of the declarations that produced them."""
from .parity import UNSUPPORTED, VISIBILITIES


def failures(before, after, approved=None):
    """``approved`` ({Key: approvals.Approval}, read from the trusted base) lets a newly supported entry start at the
    exact default the owner approved for that scope; it changes nothing else."""
    approved = approved or {}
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
            if new.default_visibility != "hidden" and (approval is None or approval.default != new.default_visibility):
                problems.append(f"{key} is newly supported: default must be hidden, not {new.default_visibility}"
                                + (f" (approved: {approval.default}, {approval.source})" if approval else ""))
        elif VISIBILITIES.index(new.default_visibility) > VISIBILITIES.index(old.default_visibility):
            problems.append(f"{key} increases exposure: {old.default_visibility} -> {new.default_visibility}")
    return problems
