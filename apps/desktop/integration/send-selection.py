#!/usr/bin/python3
"""Optional local file-manager handoff; copy this script and edit APP first."""
import os
import sys

# Explicit absolute path to the trusted installed desktop executable.
APP = "/absolute/path/to/device-share"
STATE = None  # Optional absolute daemon state path; otherwise use app default.


def command(app, state, selected):
    if not os.path.isabs(app) or not selected or len(selected) > 256:
        raise ValueError("configure an absolute desktop executable and select files")
    args = [app]
    if state is not None:
        if not os.path.isabs(state):
            raise ValueError("state must be an absolute path")
        args += ["--state", state]
    # File-manager script argv may be relative to the selected directory.
    # Do not parse environment-provided newline-separated paths or shell text.
    paths = [os.path.abspath(path) for path in selected]
    return args + ["--share-selection", "--"] + paths


if __name__ == "__main__":
    try:
        args = command(APP, STATE, sys.argv[1:])
        os.execv(APP, args)
    except (ValueError, OSError):
        sys.exit("Configure the installed Device Share path and choose local files.")
