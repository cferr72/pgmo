package pgmo

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"testing"
)

// The enumerating half of P5.6 (script_changes_test.go is the driving
// half): every exported write — a method or function that reaches a write
// chokepoint — so the external test can hold its table of Script Changes
// calls against the source, and a write added later without a scripted case
// fails go test ./... instead of a pgMS dialog's Script Changes button.

// writeChokepoints are the functions every statement that changes something
// leaves pgmo through (ARCHITECTURE.md § Script mode): exec and execIn send
// or capture, execSecret and execInSecret are the password's forms, and capture is the
// script-mode half a write reading a value back (execScan) calls itself.
var writeChokepoints = []string{"Server.exec", "Server.execIn", "Server.execSecret", "Server.execInSecret", "Server.capture"}

// ScriptableWrites is every exported method of an exported type, and every
// exported function, in pgmo's non-test source that reaches a write
// chokepoint, keyed "<type>.<method>" (a function by its name), sorted.
func ScriptableWrites(t *testing.T) []string {
	t.Helper()
	fset, files := parsePackage(t)
	return writesIn(t, fset, slices.Collect(maps.Values(files)))
}

// writesIn is ScriptableWrites over files, parsed as package pgmo.
//
// The call graph is go/types', so a method resolves to its own receiver's —
// ScriptOptions.drop, which builds text, is not ddlObject.drop, which
// writes. An edge is any use of a function or method, not only a call: a
// method value handed on (dropObject(ctx, t.ddl, …)) or a function literal
// in the body counts as the body's own. Imports are empty stubs
// (write_through_read_test.go's stubImporter); every pgmo name resolves.
func writesIn(t *testing.T, fset *token.FileSet, files []*ast.File) []string {
	t.Helper()
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: stubImporter{}, Error: func(error) {}}
	_, _ = conf.Check("github.com/radix29/pgmo", fset, files, info)

	key := func(fn *types.Func) string {
		sig, _ := fn.Type().(*types.Signature)
		if sig == nil || sig.Recv() == nil {
			return fn.Name()
		}
		rt := sig.Recv().Type()
		if p, ok := rt.(*types.Pointer); ok {
			rt = p.Elem()
		}
		if n, ok := rt.(*types.Named); ok {
			return n.Obj().Name() + "." + fn.Name()
		}
		return "" // an interface's method: no body to follow
	}

	decls := map[string]*ast.FuncDecl{}
	edges := map[string][]string{}
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			k := funcKey(fd)
			decls[k] = fd
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					if fn, ok := info.Uses[id].(*types.Func); ok && fn.Pkg() != nil && fn.Pkg().Path() == "github.com/radix29/pgmo" {
						if c := key(fn.Origin()); c != "" {
							edges[k] = append(edges[k], c)
						}
					}
				}
				return true
			})
		}
	}

	// reaches is memoised; a function on the current path counts as not
	// reaching through itself, which a recursive write's other edges decide.
	state := map[string]int{} // 1 on the path, 2 reaches, 3 does not
	var reaches func(k string) bool
	reaches = func(k string) bool {
		if slices.Contains(writeChokepoints, k) {
			return true
		}
		switch state[k] {
		case 1, 3:
			return false
		case 2:
			return true
		}
		state[k] = 1
		found := false
		for _, c := range edges[k] {
			if reaches(c) {
				found = true
				break
			}
		}
		state[k] = 3
		if found {
			state[k] = 2
		}
		return found
	}

	var out []string
	for k, fd := range decls {
		if !fd.Name.IsExported() {
			continue
		}
		if fd.Recv != nil && !token.IsExported(declTypeName(fd.Recv.List[0].Type)) {
			continue
		}
		if reaches(k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// TestScriptableWritesScan is the enumerator's self-test on planted code: a
// write through each chokepoint, through a helper, a method value and a
// function literal, a write on the receiver's other method, are found; a
// text builder named like a writing method on another type, a read, an
// unexported write and an exported method of an unexported type are not.
func TestScriptableWritesScan(t *testing.T) {
	src := `package pgmo
type Server struct{}
func (s *Server) exec(stmt string) {}
func (s *Server) execIn(name, stmt string) {}
func (s *Server) execSecret(stmt string) {}
func (s *Server) capture(stmt string) {}
func (s *Server) query(stmt string) {}

type ddlObject struct{ s *Server }
func (o ddlObject) drop() { o.s.exec("DROP") }
type ScriptOptions struct{}
func (o ScriptOptions) drop() string { return "DROP" }
func dropObject(ddl func() ddlObject) { ddl().drop() }

type Table struct{ s *Server }
func (t *Table) ddl() ddlObject { return ddlObject{t.s} }
func (t *Table) Drop() { dropObject(t.ddl) }
func (t *Table) Rename() { t.s.execIn("db", "ALTER") }
func (t *Table) SetPassword() { go func() { t.s.execSecret("ALTER ROLE") }() }
func (t *Table) Create() { t.s.capture("CREATE") }
func (t *Table) Alter() { t.Rename() }
func (t *Table) Columns() { t.s.query("SELECT") }
func (t *Table) unexported() { t.s.exec("x") }

type Scripter struct{ o ScriptOptions }
func (sc *Scripter) ScriptTable() string { return sc.o.drop() }

type hidden struct{ s *Server }
func (h hidden) Write() { h.s.exec("x") }

func CreateThing(s *Server) { s.exec("CREATE") }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "planted.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	got := writesIn(t, fset, []*ast.File{f})
	want := []string{"CreateThing", "Table.Alter", "Table.Create", "Table.Drop", "Table.Rename", "Table.SetPassword"}
	if !slices.Equal(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}
