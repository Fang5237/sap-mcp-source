"""Read the public version from the Go service without building it."""
import argparse
import pathlib
import re

source = pathlib.Path(__file__).resolve().parents[1] / "internal/sap/tools.go"
VERSION, = re.findall(r'^const Version = "([0-9a-zA-Z.-]+)"$', source.read_text(encoding="utf8"), re.M)


def previous_release():
    return source.parents[2] / 'build' / 'v203-baseline' / 'SAP-GUI-Stable-v2.0.2.zip'


def distribution_parser():
    parser = argparse.ArgumentParser(allow_abbrev=False)
    parser.add_argument("--dist", type=lambda path: pathlib.Path(path).resolve(strict=True),
                        default=source.parents[2] / "dist", help="Directory containing the release folder and ZIP")
    return parser


if __name__ == "__main__":
    print(VERSION)
