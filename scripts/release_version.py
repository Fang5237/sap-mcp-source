"""Read the public version from the Go service without building it."""
import pathlib
import re

source = pathlib.Path(__file__).resolve().parents[1] / "internal/sap/tools.go"
VERSION, = re.findall(r'^const Version = "([0-9a-zA-Z.-]+)"$', source.read_text(encoding="utf8"), re.M)
if __name__ == "__main__":
    print(VERSION)
