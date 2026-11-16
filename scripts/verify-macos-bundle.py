#!/usr/bin/env python3
"""Check the downloaded .app's launch metadata against app/asuka.json.

Binary headers and executable permissions are checked by verify-release.sh.
This validates packaging; it does not start the app or test code signing.
"""

import argparse
import json
from pathlib import Path
import plistlib
import sys
from xml.parsers.expat import ExpatError


def verify_info(bundle, config):
    path = bundle / "Contents/Info.plist"
    try:
        with path.open("rb") as source:
            info = plistlib.load(source)
    except FileNotFoundError as error:
        raise ValueError("Contents/Info.plist is missing") from error
    except (OSError, ValueError, plistlib.InvalidFileException, ExpatError) as error:
        raise ValueError("Contents/Info.plist cannot be parsed") from error
    if not isinstance(info, dict):
        raise ValueError("Info.plist must contain a dictionary")

    expected = {
        "CFBundleExecutable": config["name"],
        "CFBundleIdentifier": config["id"],
        "CFBundlePackageType": "APPL",
        "CFBundleShortVersionString": config["version"],
        "CFBundleVersion": str(config["build"]),
    }
    for key, value in expected.items():
        if info.get(key) != value:
            raise ValueError(f"Info.plist {key}: expected {value!r}, got {info.get(key)!r}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bundle", type=Path)
    args = parser.parse_args()
    config_path = Path(__file__).resolve().parent.parent / "app/asuka.json"
    try:
        config = json.loads(config_path.read_text())
        verify_info(args.bundle, config)
    except (OSError, ValueError, KeyError) as error:
        print(f"mac bundle: {error}", file=sys.stderr)
        return 1
    print("the mac Info.plist names the shipped executable, app identity and release version")
    return 0


if __name__ == "__main__":
    sys.exit(main())
