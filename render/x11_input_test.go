package render

import (
	"os/exec"
	"testing"
	"time"

	"lumen/core"
)

func TestX11InputEvents(t *testing.T) {
	r, err := newX11()
	if err != nil {
		t.Skipf("no X server: %v", err)
	}
	xr := r.(*x11Renderer)
	defer r.Close()
	if err := exec.Command("xdotool", "mousemove", "300", "260").Run(); err != nil {
		t.Skip(err)
	}
	if err := exec.Command("xdotool", "click", "1").Run(); err != nil {
		t.Skip(err)
	}
	deadline := time.After(2 * time.Second)
	var kinds []core.EventKind
	for len(kinds) < 2 {
		select {
		case e := <-xr.Events():
			kinds = append(kinds, e.Kind)
			t.Logf("event kind=%d pointer=(%d,%d) button=%x state=%d", e.Kind, e.Pointer.X, e.Pointer.Y, e.Pointer.Button, e.Pointer.State)
		case <-deadline:
			t.Fatalf("only got %d events", len(kinds))
		}
	}
}
