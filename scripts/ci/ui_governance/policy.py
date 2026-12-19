"""Compare effective defaults, never the order or spelling of the declarations that produced them."""
from .parity import UNSUPPORTED, VISIBILITIES


def failures(before, after):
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
            if new.default_visibility != "hidden":
                problems.append(f"{key} is newly supported: default must be hidden, not {new.default_visibility}")
        elif VISIBILITIES.index(new.default_visibility) > VISIBILITIES.index(old.default_visibility):
            problems.append(f"{key} increases exposure: {old.default_visibility} -> {new.default_visibility}")
    return problems
