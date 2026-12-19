"""Compatibility entry point for scoped UI placement parity."""
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
from ui_governance.parity import *


if __name__ == "__main__":
    from ui_governance.ratchet import ROOT, check_parity

    try:
        problems = check_parity(ROOT)
    except (OSError, ValueError) as error:
        sys.exit(str(error))
    if problems:
        sys.exit("\n".join(problems))
    print("UI placement parity: public registrations and behavior fixtures match")
