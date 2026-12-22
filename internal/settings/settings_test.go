package settings

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func file(t *testing.T, text string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	got, err := Load(file(t, "\ufeff# comment\r\n\nA=postgres://u:p%23@h/db?x=1#y\r\n export B = \"two words\" \nC='x'\nEMPTY=\n", 0o600))
	want := Settings{"A": "postgres://u:p%23@h/db?x=1#y", "B": "two words", "C": "x", "EMPTY": ""}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := Load(filepath.Join(t.TempDir(), ".env")); err != nil || got.Get("A") != "" {
		t.Errorf("without a file: got %q, %v", got, err)
	}
}

func TestTheEnvironmentGoesFirst(t *testing.T) {
	s := Settings{"DAM_TEST": "file"}
	if got := s.Get("DAM_TEST"); got != "file" {
		t.Errorf("got %q", got)
	}
	t.Setenv("DAM_TEST", "environment")
	if got := s.Get("DAM_TEST"); got != "environment" {
		t.Errorf("got %q", got)
	}
}

func TestProblemsDoNotShowSecrets(t *testing.T) {
	for name, path := range map[string]string{
		"readable by others": file(t, "A=secret\n", 0o644),
		"no name":            file(t, "secret\n", 0o600),
		"open quotation":     file(t, "A=\"secret\n", 0o600),
		"set twice":          file(t, "A=secret\nA=secret\n", 0o600),
	} {
		if _, err := Load(path); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
