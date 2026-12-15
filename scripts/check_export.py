"""Independent readback of simulated Go export tests (SAP_TEST_OPENPYXL=1)."""

import json
import sys

from openpyxl import load_workbook


def check(sheet, first, values):
    rows = sheet.iter_rows(min_row=first, max_col=1)
    for index, expected in enumerate(values, first):
        cell = next(rows)[0]
        if cell.data_type != "s" or cell.value != expected:
            raise ValueError(f"{sheet.title}!A{index} text or type mismatch")
    if next(rows, None) is not None:
        raise ValueError(f"{sheet.title} has extra rows")


def main():
    expected = json.load(sys.stdin.buffer)
    book = load_workbook(sys.argv[1], read_only=True, data_only=False)
    try:
        split = isinstance(expected, dict)
        if book.sheetnames != (["Sheet1", "Sheet2"] if split else ["Sheet1"]):
            raise ValueError("unexpected sheet names")
        for sheet in book:
            sheet.reset_dimensions()
        if isinstance(expected, int):
            header, data = book["Sheet1"].iter_rows()
            if len(header) != expected or len(data) != expected:
                raise ValueError("unexpected column count")
            for i, (name, cell) in enumerate(zip(header, data), 1):
                if name.value != f"COL{i}" or cell.value != "000000" or cell.data_type != "s":
                    raise ValueError(f"column {i} mismatch")
        elif split:
            check(book["Sheet1"], 1048575, [expected[str(i)] for i in (1048573, 1048574)])
            check(book["Sheet2"], 1, ["MATNR", expected["1048575"], expected["1048576"]])
        else:
            check(book["Sheet1"], 2, expected)
    finally:
        book.close()


if __name__ == "__main__":
    main()
