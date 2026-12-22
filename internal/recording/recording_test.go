package recording

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordAndReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.cast")
	r, err := Create(path, "test", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	// The é is split across two writes, and must survive.
	for _, p := range []string{"caf\xc3", "\xa9\r\n", "done"} {
		if n, err := r.Write([]byte(p)); err != nil || n != len(p) {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if err := r.Resize(100, 40); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out bytes.Buffer
	if err := Replay(f, &out, 0); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "café\r\ndone" {
		t.Errorf("replayed %q", got)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v, want 0600", info.Mode().Perm())
	}
	if _, err := Create(path, "again", 80, 24); err == nil {
		t.Error("an existing recording was overwritten")
	}
}
