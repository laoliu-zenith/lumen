package render

import (
	"encoding/hex"
	"os/exec"
	"testing"
)

func runCmd(a []string) error {
	return exec.Command(a[0], a[1:]...).Run()
}

func TestReadXauthLocalFile(t *testing.T) {
	path := t.TempDir() + "/Xauthority"
	cmd := []string{"sh", "-c", "xauth -f " + path + " add jetson/unix:0 . ce52fc0aa292a2082b84d9932b44876f && xauth -f " + path + " add jetson/unix:11 . b6b9750b394a679f88a716ea66f3d3aa && xauth -f " + path + " add jetson/unix:12 . 13b52a1c691c20c1e1105f8b37ccebc1 && xauth -f " + path + " add jetson/unix:10 . 5301fbf47a33eb1747031c6f4f60e505"}
	if err := runCmd(cmd); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XAUTHORITY", path)
	got := readXauth("localhost:10.0")
	t.Logf("candidates=%d", len(got))
	if len(got) == 0 {
		t.Fatal("no cookies")
	}
	if hex.EncodeToString(got[0].data) != "5301fbf47a33eb1747031c6f4f60e505" {
		t.Fatalf("cookie = %x", got[0].data)
	}
}
