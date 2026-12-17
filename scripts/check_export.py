"""Independent readback of simulated Go export tests (SAP_TEST_OPENPYXL=1)."""

import json
import os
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


def check_excel(path, expected):
    from win32com.client import DispatchEx

    app = DispatchEx("Excel.Application")
    try:
        app.DisplayAlerts = False
        app.EnableEvents = False
        app.AutomationSecurity = 3
        book = app.Workbooks.Open(os.path.abspath(path), UpdateLinks=0, ReadOnly=True,
                                  AddToMru=False, CorruptLoad=0)
        try:
            if not book.ReadOnly:
                raise ValueError("expected normal read-only open")
            if isinstance(expected, int):
                checks = [(1, "XFD1", "COL16384"), (1, "XFD2", "000000")]
            elif isinstance(expected, dict):
                title, expected = expected["header"], expected["values"]
                checks = [(1, "A1048575", expected["1048573"]),
                          (1, "A1048576", expected["1048574"]),
                          (2, "A1", title), (2, "A2", expected["1048575"]),
                          (2, "A3", expected["1048576"])]
            else:
                checks = [(1, f"A{i}", v) for i, v in enumerate(expected, 2)]
            for index, address, value in checks:
                cell = book.Worksheets(index).Range(address)
                actual = cell.Value2
                if cell.HasFormula or (actual != value and not (actual is None and value == "")):
                    raise ValueError(f"Excel Sheet{index}!{address} value or formula mismatch")
                if len(value) <= 32 and cell.Text != value:
                    raise ValueError(f"Excel Sheet{index}!{address} display text mismatch")
            print(f"{app.Name} {app.Version} build {app.Build} checked {len(checks)} cells")
        finally:
            book.Close(SaveChanges=False)
    finally:
        app.Quit()


def main():
    expected = json.load(sys.stdin.buffer)
    book = load_workbook(sys.argv[1], read_only=True, data_only=False)
    try:
        if isinstance(expected, dict) and "rows" in expected:
            sheet = book["Sheet1"]
            sheet.reset_dimensions()
            rows = list(sheet.iter_rows())
            if [[cell.value for cell in row] for row in rows] != expected["rows"]:
                raise ValueError("header or data mismatch")
            if any(cell.data_type != "s" for row in rows for cell in row):
                raise ValueError("expected literal strings, including formula-like headers")
            return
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
            title, expected = expected["header"], expected["values"]
            check(book["Sheet1"], 1048575, [expected[str(i)] for i in (1048573, 1048574)])
            check(book["Sheet2"], 1, [title, expected["1048575"], expected["1048576"]])
        else:
            check(book["Sheet1"], 2, expected)
    finally:
        book.close()
    if os.getenv("SAP_TEST_DESKTOP_EXCEL") == "1":
        check_excel(sys.argv[1], expected)


if __name__ == "__main__":
    main()
