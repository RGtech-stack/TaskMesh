package security

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The application must never build SQL with string formatting, and must never start processes.
func TestSourceRules(t *testing.T) {
	root := filepath.Join("..", "..", "internal")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(data)
		if strings.Contains(src, `"os/exec"`) {
			t.Errorf("%s imports os/exec: the application must not start processes", path)
		}
		for i, line := range strings.Split(src, "\n") {
			if strings.Contains(line, "fmt.Sprintf") && containsSQLKeyword(line) {
				t.Errorf("%s:%d builds SQL with fmt.Sprintf", path, i+1)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func containsSQLKeyword(s string) bool {
	for _, k := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}
