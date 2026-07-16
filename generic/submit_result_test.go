package generic

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListDirReturnsExactPathsOnce(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(root, "first.csv")
	second := filepath.Join(nested, "second.csv")
	hidden := filepath.Join(root, ".hidden")
	for _, path := range []string{first, second, hidden} {
		if err := os.WriteFile(path, []byte("value\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	files, err := ListDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("expected two visible files, got %#v", files)
	}
	seen := map[string]int{}
	for _, file := range files {
		seen[file.Path]++
	}
	if seen[first] != 1 || seen[second] != 1 {
		t.Fatalf("expected exact file paths once, got %#v", seen)
	}
}
