package sap

import (
	"os"
	"runtime"
	"testing"

	ole "github.com/go-ole/go-ole"
)

// Reads only the SAP session's built-in key descriptions, never sends keys.
func TestSAPVKeyDescriptions(t *testing.T) {
	if os.Getenv("SAP_READ_VKEY_METADATA") != "1" {
		t.Skip("requires SAP GUI Scripting")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if e := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); e != nil && hr(e) != 1 {
		t.Fatal(e)
	}
	defer ole.CoUninitialize()
	apps, e := applications()
	if e != nil {
		t.Fatal(e)
	}
	defer releaseAll(apps)
	conn, e := at(apps[0], "Connections", 0)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.release()
	session, e := at(conn, "Sessions", 0)
	if e != nil {
		t.Fatal(e)
	}
	defer session.release()
	for key := 0; key <= 94; key++ {
		if key > 48 && key != 94 {
			continue
		}
		val, e := scalar(session, call, "GetVKeyDescription", key)
		if e != nil {
			t.Fatal(e)
		}
		if n, e := keyCode(val.(string)); e != nil || n != key {
			t.Fatalf("expected %v to map to %d", val, key)
		}
		t.Logf("%d %v", key, val)
	}
}
