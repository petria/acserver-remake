package acp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acserver/internal/config"
)

func TestPrepareRuntimeDirectorySharesAssetsWithoutSharingWrites(t *testing.T) {
	source := t.TempDir()
	for _, name := range []string{"content", "system"} {
		if err := os.Mkdir(filepath.Join(source, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(source, "blacklist.txt"), []byte("test-guid\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runtimeDirectory, err := PrepareRuntimeDirectory(source)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(runtimeDirectory)

	for _, name := range []string{"content", "system"} {
		info, err := os.Lstat(filepath.Join(runtimeDirectory, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s is not a symlink", name)
		}
	}
	for _, name := range []string{"logs", "results"} {
		info, err := os.Stat(filepath.Join(runtimeDirectory, name))
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() {
			t.Fatalf("%s is not a directory", name)
		}
	}
	blacklist, err := os.ReadFile(filepath.Join(runtimeDirectory, "blacklist.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(blacklist) != "test-guid\n" {
		t.Fatalf("blacklist = %q", blacklist)
	}
}

func TestApplyConfigValues(t *testing.T) {
	input := []byte("[SERVER]\nNAME=Original\nTIME=10\n[PRACTICE]\nNAME=Practice\nTIME=10\n")
	output, err := applyConfigValues(input, map[string]map[string]string{
		"server":   {"NAME": "Changed"},
		"PRACTICE": {"TIME": "0"},
		"QUALIFY":  {"NAME": "Qualify"},
	})
	if err != nil {
		t.Fatal(err)
	}
	document, err := config.ParseINI(strings.NewReader(string(output)))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		section string
		key     string
		want    string
	}{
		{section: "SERVER", key: "NAME", want: "Changed"},
		{section: "PRACTICE", key: "TIME", want: "0"},
		{section: "QUALIFY", key: "NAME", want: "Qualify"},
	} {
		if got, ok := document.Get(test.section, test.key); !ok || got != test.want {
			t.Errorf("%s.%s = %q, %t; want %q", test.section, test.key, got, ok, test.want)
		}
	}
}
