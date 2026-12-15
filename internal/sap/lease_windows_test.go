package sap

import (
	"fmt"
	"os"
	"testing"
)

func TestSimultaneousWindowClaims(t *testing.T) {
	for round := 0; round < 100; round++ {
		checkWindowClaims(t, fmt.Sprintf("test.%d", os.Getpid()), round)
	}
}
func checkWindowClaims(t *testing.T, key string, round int) {
	t.Helper()
	const n = 32
	start := make(chan struct{})
	results := make(chan *lease, n)
	for range n {
		go func() { <-start; l, _ := claim(key); results <- l }()
	}
	close(start)
	var owners []*lease
	for range n {
		if l := <-results; l != nil {
			owners = append(owners, l)
		}
	}
	if len(owners) != 1 || !taken(key) {
		t.Error("unexpected number of leases", len(owners), "round", round)
	}
	for _, l := range owners {
		l.close()
	}
	if taken(key) {
		t.Fatal("lease not released")
	}
	l, err := claim(key)
	if err != nil {
		t.Fatal(err)
	}
	l.close()
}
