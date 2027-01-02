package retrieval

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

func TestWireFixturesAreByteIdenticalOnBothSides(t *testing.T) {
	pairs := [][2]string{{"testdata/wire", "../../server/platform/testdata/knowledge"}, {"../remote/testdata/server", "../../server/platform/testdata/remote"}}
	for _, pair := range pairs {
		left, err := os.ReadDir(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		right, err := os.ReadDir(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if len(left) != len(right) {
			t.Fatalf("fixture counts differ: %s and %s", pair[0], pair[1])
		}
		for i, entry := range left {
			if entry.IsDir() || right[i].IsDir() || entry.Name() != right[i].Name() {
				t.Fatalf("fixture names differ: %s and %s", entry.Name(), right[i].Name())
			}
			a, err := os.ReadFile(filepath.Join(pair[0], entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(pair[1], entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(a, b) {
				t.Fatalf("fixture differs: %s", entry.Name())
			}
		}
	}
}

// The server module cannot import this one, so the deny list exists twice.
func TestTheDenyListIsTheServers(t *testing.T) {
	ours := denyListSource(t, "unsafe.go", "knowledgeToken", "UnsafeText", "unsafeKnowledgePath")
	theirs := denyListSource(t, "../../server/platform/knowledge.go", "knowledgeToken", "unsafeKnowledgePattern", "unsafeKnowledgePath")
	for i := range ours {
		if ours[i] != theirs[i] {
			t.Errorf("the copies differ; here:\n%s\nin the server:\n%s", ours[i], theirs[i])
		}
	}
}

// denyListSource prints the value of the named variable and the bodies of the two named functions.
func denyListSource(t *testing.T, file, variable, text, path string) [3]string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out [3]string
	set := func(i int, node ast.Node) {
		var b bytes.Buffer
		if err := format.Node(&b, fset, node); err != nil {
			t.Fatal(err)
		}
		out[i] = b.String()
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			if n.Names[0].Name == variable {
				set(0, n.Values[0])
			}
		case *ast.FuncDecl:
			switch n.Name.Name {
			case text:
				set(1, n.Body)
			case path:
				set(2, n.Body)
			}
		}
		return true
	})
	for i, s := range out {
		if s == "" {
			t.Fatalf("%s: part %d of the deny list is missing", file, i)
		}
	}
	return out
}
