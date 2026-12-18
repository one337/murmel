package testguard

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// env is an environment for Problems.
func env(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

// The environment tools/verify.sh gives the tests passes, with a bus of
// the tests' own too; every way to the desktop session is named.
func TestProblems(t *testing.T) {
	safe := []string{"DBUS_SESSION_BUS_ADDRESS", "disabled:", "DISPLAY", ":99", "GDK_BACKEND", "x11", "GDK_DEBUG", "no-portals"}
	with := func(kv ...string) func(string) string {
		all := append([]string(nil), safe...)
		for i := 0; i+1 < len(kv); i += 2 {
			found := false
			for j := 0; j+1 < len(all); j += 2 {
				if all[j] == kv[i] {
					all[j+1], found = kv[i+1], true
				}
			}
			if !found {
				all = append(all, kv[i], kv[i+1])
			}
		}
		return env(all...)
	}
	for _, c := range []struct {
		name string
		env  func(string) string
		want string // a word of the one problem, "" for none
	}{
		{"verify.sh", with(), ""},
		{"no display", with("DISPLAY", ""), ""},
		{"own bus", with("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/murmel-bus-1/dbus-abc,guid=0123"), ""},
		{"several debug flags", with("GDK_DEBUG", "no-portals,gl-disable"), ""},
		{"no bus", with("DBUS_SESSION_BUS_ADDRESS", ""), "not set"},
		{"desktop bus", with("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus"), "desktop session bus"},
		{"abstract bus", with("DBUS_SESSION_BUS_ADDRESS", "unix:abstract=/tmp/dbus-x,guid=1"), "desktop session bus"},
		{"wayland", with("WAYLAND_DISPLAY", "wayland-0"), "WAYLAND_DISPLAY"},
		{"desktop X display", with("DISPLAY", ":0"), "desktop display"},
		{"desktop X screen", with("DISPLAY", ":1.0"), "desktop display"},
		{"remote X display", with("DISPLAY", "host:0"), "desktop display"},
		{"portals", with("GDK_DEBUG", ""), "no-portals"},
		{"portals among flags", with("GDK_DEBUG", "no-portals-x"), "no-portals"},
	} {
		got := Problems(c.env)
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: problems %q, want none", c.name, got)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
			t.Errorf("%s: problems %q, want one about %q", c.name, got, c.want)
		}
	}
	// The shell of a desktop session: everything at once.
	if got := Problems(env("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus", "WAYLAND_DISPLAY", "wayland-0",
		"DISPLAY", ":0")); len(got) != 4 {
		t.Errorf("a desktop shell: problems %q, want 4", got)
	}
}

const gtkPrefix = "github.com/diamondburned/gotk4"

// pkg is one directory of the module, as far as this check needs it.
type pkg struct {
	imports     []string // of the non-test files
	testImports []string
	checks      bool // a test file calls Check
	hasTests    bool
}

// Every test program that links GTK, GIO or libadwaita (gotk4, directly
// or through a package of the module, also through its tests' imports)
// calls Check.
func TestEveryTestProgramWithGTKChecks(t *testing.T) {
	root, module := moduleRoot(t)
	files, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	pkgs := map[string]*pkg{}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel == "vendor" || rel == "target" || rel == "third_party" || strings.HasPrefix(d.Name(), ".") && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := files.ReadFile(rel)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, path, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		ip := module
		if dir := filepath.Dir(rel); dir != "." {
			ip += "/" + filepath.ToSlash(dir)
		}
		p := pkgs[ip]
		if p == nil {
			p = &pkg{}
			pkgs[ip] = p
		}
		var imps []string
		for _, s := range f.Imports {
			v, _ := strconv.Unquote(s.Path.Value)
			imps = append(imps, v)
		}
		if strings.HasSuffix(path, "_test.go") {
			p.hasTests = true
			p.testImports = append(p.testImports, imps...)
			if strings.Contains(string(src), "testguard.Check()") {
				p.checks = true
			}
		} else {
			p.imports = append(p.imports, imps...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	memo := map[string]bool{}
	var links func(ip string) bool
	links = func(ip string) bool {
		if strings.HasPrefix(ip, gtkPrefix) {
			return true
		}
		if v, ok := memo[ip]; ok {
			return v
		}
		memo[ip] = false
		p := pkgs[ip]
		if p == nil {
			return false
		}
		for _, imp := range p.imports {
			if links(imp) {
				memo[ip] = true
				return true
			}
		}
		return false
	}
	checked := 0
	for ip, p := range pkgs {
		if !p.hasTests {
			continue
		}
		need := links(ip)
		for _, imp := range p.testImports {
			need = need || links(imp)
		}
		if !need {
			continue
		}
		checked++
		if !p.checks {
			t.Errorf("%s: its tests link GTK, but no TestMain calls testguard.Check()", ip)
		}
	}
	if checked == 0 {
		t.Error("found no test program that links GTK: the check looks in the wrong place")
	}
}

// Check selects GTK's own input method, also when the desktop uses another.
func TestCheckSelectsGTKsInputMethod(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "disabled:")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	t.Setenv("GDK_DEBUG", "no-portals")
	t.Setenv("GTK_IM_MODULE", "ibus")
	Check()
	if got := os.Getenv("GTK_IM_MODULE"); got != "gtk-im-context-simple" {
		t.Errorf("GTK_IM_MODULE is %q, want gtk-im-context-simple", got)
	}
}

// moduleRoot is the folder of go.mod and the module path.
func moduleRoot(t *testing.T) (string, string) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			for line := range strings.SplitSeq(string(b), "\n") {
				if m, ok := strings.CutPrefix(line, "module "); ok {
					return dir, strings.TrimSpace(m)
				}
			}
			t.Fatal("go.mod has no module line")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test")
		}
		dir = parent
	}
}
