package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sap-gui-stable/internal/setup"
	"testing"
)

func TestStandaloneUpgrade(t *testing.T) {
	if _, e := payload.ReadFile("payload/index.json"); e != nil {
		if os.Getenv("SAP_TEST_BASELINE") != "" {
			t.Fatal(e)
		}
		t.Skip("run scripts/build.ps1 to stage payload")
	}
	root := t.TempDir()
	for _, name := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(name, filepath.Join(root, name))
	}
	env, e := setup.User()
	if e != nil {
		t.Fatal(e)
	}
	desktop, e := setup.Desktop()
	if e != nil {
		t.Fatal(e)
	}
	path, e := manual(root)
	if e != nil {
		t.Fatal(e)
	}
	original, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = manual(root); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(original, b) {
		t.Fatal("manual not restored")
	}
	var old string
	if baseline := os.Getenv("SAP_TEST_BASELINE"); baseline != "" {
		archive, err := os.ReadFile(baseline)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(archive)) != "7370eb3f4b362f137ae9493cb6cdc0c294bcf53d79cf6eb8b7bcaa72e37e3e5c" {
			t.Fatal("unexpected V2.0.3 baseline")
		}
		z, e := zip.OpenReader(baseline)
		if e != nil {
			t.Fatal(e)
		}
		defer z.Close()
		b, e := z.Open("bin/windows-386/sap-gui-stable.exe")
		if e != nil {
			t.Fatal(e)
		}
		defer b.Close()
		tmp := filepath.Join(root, "service.exe")
		f, e := os.Create(tmp)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.ReadFrom(b)
		if f.Close() != nil || e != nil {
			t.Fatal("baseline copy")
		}
		old, e = env.Apply("install", setup.Clients, tmp)
		if e != nil {
			t.Fatal(e)
		}
	}
	for _, arch := range []string{"386", "amd64"} {
		b, e := serviceBytes(arch)
		if e != nil {
			t.Fatal(e)
		}
		for _, group := range []setup.Environment{env, desktop} {
			names := setup.Clients
			if group.Root == desktop.Root {
				names = []string{setup.DesktopClient}
			}
			if _, e = group.Maintain("install", names, b); e != nil {
				t.Fatal(e)
			}
			if e = group.Status(names); e != nil {
				t.Fatal(e)
			}
			if len(group.Detected()) != len(names) {
				t.Fatal("discovery")
			}
			if _, e = group.Maintain("install", names, b); e != nil {
				t.Fatal(e)
			}
		}
	}
	if old != "" {
		if _, e = os.Stat(old); !os.IsNotExist(e) {
			t.Fatal("baseline not cleaned")
		}
	}
	if _, e = desktop.Maintain("uninstall", []string{setup.DesktopClient}, nil); e != nil {
		t.Fatal(e)
	}
	if e = env.Status(setup.Clients); e != nil {
		t.Fatal(e)
	}
}
