package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// alertQuestion is the buttons of one alert dialog in the source: for each
// response the labels it can have.
type alertQuestion struct {
	where  string
	labels map[string][]string
}

// trText is the text of an i18n.Tr("…") call.
func trText(e ast.Expr) (string, bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return "", false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Tr" {
		return "", false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// questions finds the alert dialogs of a file: the AddResponse calls of
// each dialog variable. A label in a variable counts with every text the
// function assigns to it, or, for the parameter of confirm, with every
// text the file calls confirm with.
func questions(fset *token.FileSet, file *ast.File) []alertQuestion {
	var out []alertQuestion
	for _, d := range file.Decls {
		texts := map[string][]string{} // of variables
		ast.Inspect(d, func(n ast.Node) bool {
			if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) == len(a.Rhs) {
				for i := range a.Lhs {
					id, isVar := a.Lhs[i].(*ast.Ident)
					if s, ok := trText(a.Rhs[i]); ok && isVar {
						texts[id.Name] = append(texts[id.Name], s)
					}
				}
			}
			return true
		})
		byDialog := map[string]*alertQuestion{}
		var order []string
		ast.Inspect(d, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "AddResponse" {
				return true
			}
			dialog, _ := sel.X.(*ast.Ident)
			lit, _ := call.Args[0].(*ast.BasicLit)
			if dialog == nil || lit == nil {
				return true
			}
			q := byDialog[dialog.Name]
			if q == nil {
				q = &alertQuestion{where: fset.Position(call.Pos()).String(), labels: map[string][]string{}}
				byDialog[dialog.Name] = q
				order = append(order, dialog.Name)
			}
			var labels []string
			if s, ok := trText(call.Args[1]); ok {
				labels = []string{s}
			} else if id, ok := call.Args[1].(*ast.Ident); ok {
				if labels = texts[id.Name]; labels == nil {
					labels = confirmTexts(file)
				}
			}
			q.labels[lit.Value] = labels
			return true
		})
		for _, name := range order {
			out = append(out, *byDialog[name])
		}
	}
	return out
}

// confirmTexts is the action labels the file gives confirm.
func confirmTexts(file *ast.File) []string {
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 6 {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "confirm" {
				if s, ok := trText(call.Args[3]); ok {
					out = append(out, s)
				}
			}
		}
		return true
	})
	return out
}

// accessKey is the letter after the one underscore of a label (0: none,
// or more than one).
func accessKey(label string) rune {
	_, after, ok := strings.Cut(label, "_")
	if !ok || strings.Contains(after, "_") {
		return 0
	}
	if r, _ := utf8.DecodeRuneInString(after); unicode.IsLetter(r) {
		return unicode.ToLower(r)
	}
	return 0
}

// Every button of a question has an access key, in every language, and
// no two buttons of one question share it.
func TestQuestionsHaveAccessKeys(t *testing.T) {
	languages := map[string]map[string]string{"en": nil}
	files, err := filepath.Glob("../../po/*.po")
	if err != nil || len(files) == 0 {
		t.Fatalf("no translations found (%v)", err)
	}
	for _, f := range files {
		entries, err := readPO(f)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, e := range entries {
			if len(e.str) > 0 && !e.fuzzy {
				m[e.id] = e.str[0]
			}
		}
		languages[strings.TrimSuffix(filepath.Base(f), ".po")] = m
	}

	fset := token.NewFileSet()
	found := 0
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, q := range questions(fset, file) {
			found++
			for lang, translated := range languages {
				keys := map[rune]string{} // key to response
				for response, labels := range q.labels {
					if len(labels) == 0 {
						t.Errorf("%s: response %s: label not found in the source", q.where, response)
					}
					for _, label := range labels {
						if s := translated[label]; s != "" {
							label = s
						}
						k := accessKey(label)
						if k == 0 {
							t.Errorf("%s, %s: %q has no access key", q.where, lang, label)
							continue
						}
						if other, taken := keys[k]; taken && other != response {
							t.Errorf("%s, %s: %q has the access key of response %s", q.where, lang, label, other)
						}
						keys[k] = response
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 20 {
		t.Errorf("only %d questions found in the source", found)
	}
}
