package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sap-gui-stable/internal/sap"
	"testing"
	"time"
)

func TestChild(t *testing.T) {
	if os.Getenv("SAPGUI_TEST_WORKER") != "1" {
		return
	}
	dec := json.NewDecoder(os.Stdin)
	for {
		var req sap.Request
		if dec.Decode(&req) != nil {
			os.Exit(0)
		}
		switch req.Name {
		case "slow":
			os.WriteFile(os.Getenv("STARTED"), []byte("ready"), 0600)
			time.Sleep(2 * time.Second)
			os.WriteFile(os.Getenv("SIDE_EFFECT"), []byte("bad"), 0600)
		case "crash":
			os.Exit(2)
		case "queued":
			os.WriteFile(os.Getenv("SIDE_EFFECT"), []byte("bad"), 0600)
		}
		json.NewEncoder(os.Stdout).Encode(sap.Success(nil))
	}
}
func TestIsolationAndQueue(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "started")
	effect := filepath.Join(dir, "effect")
	h := New()
	defer h.Close()
	h.start = func() (*child, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChild$")
		cmd.Env = append(os.Environ(), "SAPGUI_TEST_WORKER=1", "STARTED="+ready, "SIDE_EFFECT="+effect)
		return launch(cmd)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan sap.Result, 1)
	go func() { finished <- h.Run(ctx, sap.Request{Name: "slow"}) }()
	for n := 0; ; n++ {
		if _, e := os.Stat(ready); e == nil {
			break
		}
		if n > 400 {
			t.Fatal("worker never started")
		}
		time.Sleep(15 * time.Millisecond)
	}
	q, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if v := h.Run(q, sap.Request{Name: "queued"}); v["code"] != "QUEUE_TIMEOUT" {
		t.Fatal(v)
	}
	cancel()
	if v := <-finished; v["code"] != "EXECUTION_TIMEOUT" || v["outcome_unknown"] != true {
		t.Fatal(v)
	}
	if v := h.Run(context.Background(), sap.Request{Name: "crash"}); v["code"] != "WORKER_EXIT" {
		t.Fatal(v)
	}
	if v := h.Run(context.Background(), sap.Request{Name: "new"}); v["ok"] != true {
		t.Fatal(v)
	}
	if _, e := os.Stat(effect); !os.IsNotExist(e) {
		t.Fatal("operation escaped isolation")
	}
}
