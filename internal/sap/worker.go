package sap

import (
	"encoding/json"
	"io"
	"runtime"
	"time"

	ole "github.com/go-ole/go-ole"
)

// Worker is the only owner of SAP COM pointers, including their final Release.
func Worker(input io.Reader, output io.Writer) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if e := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); e != nil && hr(e) != 1 {
		return e
	}
	defer ole.CoUninitialize()
	c := newController()
	defer c.drop()
	defer func() { c.job.close("cancelled") }()
	requests := make(chan Request)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(requests)
		decoder := json.NewDecoder(input)
		for {
			var req Request
			if decoder.Decode(&req) != nil {
				return
			}
			select {
			case requests <- req:
			case <-done:
				return
			}
		}
	}()
	enc := json.NewEncoder(output)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			pump()
			c.advance()
		case req, ok := <-requests:
			if !ok {
				return nil
			}
			response := c.secure(req)
			for _, spec := range Tools() {
				if spec.Name == req.Name {
					audit(req.Name, response)
					break
				}
			}
			if e := enc.Encode(response); e != nil {
				return e
			}
		}
	}
}
