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
	const server = "../../server/platform/knowledge.go"
	ours := declarations(t, "unsafe.go", "knowledgeToken", "UnsafeText", "unsafeKnowledgePath")
	theirs := declarations(t, server, "knowledgeToken", "unsafeKnowledgePattern", "unsafeKnowledgePath")
	for i := range ours {
		if ours[i] != theirs[i] {
			t.Errorf("the copies differ; here:\n%s\nin the server:\n%s", ours[i], theirs[i])
		}
	}
	// Callers of UnsafeText choose paths or prose per field as this map does.
	want := `map[string]bool{"content": true, "evidence": true, "review_evidence": true}`
	if got := declarations(t, server, "knowledgeProseFields")[0]; got != want {
		t.Errorf("the server screens these fields as prose: %s, want %s", got, want)
	}
}

// declarations prints the value of each named variable and the body of each named function.
func declarations(t *testing.T, file string, names ...string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]ast.Node{}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			found[d.Name.Name] = d.Body
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok && len(v.Values) == 1 {
					found[v.Names[0].Name] = v.Values[0]
				}
			}
		}
	}
	var out []string
	for _, name := range names {
		if found[name] == nil {
			t.Fatalf("%s has no %s", file, name)
		}
		var b bytes.Buffer
		if err := format.Node(&b, fset, found[name]); err != nil {
			t.Fatal(err)
		}
		out = append(out, b.String())
	}
	return out
}
