package gumble

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every lock in gumble is released by a defer right after it is taken, so
// a panic while it is held cannot leave it locked. The exceptions are the
// reader-preferring mutex itself and the listener loops, which release the
// lock around each listener call and hold it only to step through the list.
func TestLocksAreDeferred(t *testing.T) {
	exempt := map[string]bool{
		"rpwMutex.*":           true,
		"Listeners.*":          true,
		"Client.dispatchAudio": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			recv := ""
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				recv = strings.TrimPrefix(types.ExprString(fn.Recv.List[0].Type), "*")
			}
			if exempt[recv+".*"] || exempt[recv+"."+fn.Name.Name] {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				block, ok := n.(*ast.BlockStmt)
				if !ok {
					return true
				}
				for i, stmt := range block.List {
					x, unlock, ok := lockCall(stmt)
					if !ok {
						continue
					}
					checked++
					if i+1 >= len(block.List) || !isDeferredUnlock(block.List[i+1], x, unlock) {
						t.Errorf("%s: a lock on %s is not followed by defer %s.%s()",
							fset.Position(stmt.Pos()), x, x, unlock)
					}
				}
				return true
			})
		}
	}
	if checked < 20 {
		t.Fatalf("only %d locks checked; the check no longer finds them", checked)
	}
}

// lockCall reports whether stmt is x.Lock() or x.RLock(), with the name
// of the matching unlock method.
func lockCall(stmt ast.Stmt) (x, unlock string, ok bool) {
	es, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return "", "", false
	}
	call, ok := es.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", "", false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", "", false
	}
	switch sel.Sel.Name {
	case "Lock":
		return types.ExprString(sel.X), "Unlock", true
	case "RLock":
		return types.ExprString(sel.X), "RUnlock", true
	}
	return "", "", false
}

func isDeferredUnlock(stmt ast.Stmt, x, unlock string) bool {
	d, ok := stmt.(*ast.DeferStmt)
	if !ok || len(d.Call.Args) != 0 {
		return false
	}
	sel, ok := d.Call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == unlock && types.ExprString(sel.X) == x
}
