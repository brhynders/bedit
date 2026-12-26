package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"
)

// term is the mock terminal behind the model made by newTestModel.
var term vt.MockTerm

// press builds a key event from a rune or a tcell.Key.
func press(k any, mod tcell.ModMask) *tcell.EventKey {
	if r, ok := k.(rune); ok {
		return tcell.NewEventKey(tcell.KeyRune, string(r), mod)
	}
	return tcell.NewEventKey(k.(tcell.Key), "", mod)
}

func typeText(m *model, s string) {
	for _, r := range s {
		if r == '\n' {
			m.handle(press(tcell.KeyEnter, 0))
		} else {
			m.handle(press(r, 0))
		}
	}
}

func click(m *model, x, y int) {
	m.handle(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	m.handle(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
}

// screen draws the model and returns the text of each screen row.
func screen(m *model) []string {
	m.draw()
	rows := make([]string, m.h)
	for y := range rows {
		var sb strings.Builder
		for x := 0; x < m.w; {
			str, _, w := m.scr.Get(x, y)
			if str == "" {
				str = " "
			}
			sb.WriteString(str)
			x += max(1, w)
		}
		rows[y] = strings.TrimRight(sb.String(), " ")
	}
	return rows
}

func newTestModel(t *testing.T) (*model, string) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "pkg"), 0o755)
	os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644)
	os.WriteFile(filepath.Join(root, "pkg", "util.go"), []byte("package pkg\n"), 0o644)
	term = vt.NewMockTerm(vt.MockOptSize{X: 100, Y: 20})
	scr, err := tcell.NewTerminfoScreenFromTty(term)
	if err != nil {
		t.Fatal(err)
	}
	if err := scr.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(scr.Fini)
	return newModel(scr, root, "", true), root
}

func TestTreeOpenEditSave(t *testing.T) {
	m, root := newTestModel(t)
	m.focus = focusTree

	// Tree lists the directory first, then the file.
	s := screen(m)
	if !strings.Contains(s[1], "▸ pkg") || !strings.Contains(s[2], "main.go") {
		t.Fatalf("tree rows:\n%s", strings.Join(s[:4], "\n"))
	}
	m.handle(press(tcell.KeyEnter, 0)) // expand pkg
	if !strings.Contains(screen(m)[2], "util.go") {
		t.Fatalf("pkg did not expand:\n%s", strings.Join(screen(m)[:4], "\n"))
	}
	m.handle(press(tcell.KeyDown, 0))
	m.handle(press(tcell.KeyDown, 0))
	m.handle(press(tcell.KeyEnter, 0)) // open main.go
	d := m.doc()
	if d == nil || d.Name() != "main.go" || m.focus != focusTree {
		t.Fatalf("main.go did not open with focus left on the tree: %+v", d)
	}
	m.handle(press(tcell.KeyEscape, 0)) // over to the editor
	if d.Language() != "Go" || d.indent != "\t" {
		t.Fatalf("language %q indent %q", d.Language(), d.indent)
	}
	s = screen(m)
	if !strings.Contains(s[0], "main.go") || !strings.Contains(s[2], " 1 package main") ||
		!strings.Contains(s[5], `     println("hi")`) || !strings.Contains(s[1], "├──────────────") {
		t.Fatalf("editor rows:\n%s", strings.Join(s, "\n"))
	}
	if _, st, _ := m.scr.Get(35, 2); st.GetForeground() == tcell.ColorDefault {
		t.Fatal("keyword is not highlighted")
	}

	// Edit: new line below with auto-indent, then save.
	m.handle(press(tcell.KeyDown, 0))
	m.handle(press(tcell.KeyDown, 0))
	m.handle(press(tcell.KeyDown, 0))
	m.handle(press(tcell.KeyEnter, tcell.ModCtrl))
	typeText(m, "return")
	if !d.Dirty() || !strings.Contains(screen(m)[0], "●") {
		t.Fatal("edit did not mark the tab dirty")
	}
	m.handle(press('s', tcell.ModCtrl))
	got, _ := os.ReadFile(filepath.Join(root, "main.go"))
	want := "package main\n\nfunc main() {\n\tprintln(\"hi\")\n\treturn\n}\n"
	if string(got) != want || d.Dirty() {
		t.Fatalf("saved %q", got)
	}
	m.draw()
	if c := term.Pos(); int(c.X) != 31+3+4+6 || int(c.Y) != 6 {
		t.Fatalf("cursor at %+v", c)
	}

	// Shift+arrows select, typing replaces, ctrl+z restores.
	m.handle(press(tcell.KeyLeft, tcell.ModCtrl|tcell.ModShift))
	if d.SelText() != "return" {
		t.Fatalf("selection %q", d.SelText())
	}
	typeText(m, "x")
	m.handle(press('z', tcell.ModCtrl))
	if d.String() != want {
		t.Fatalf("after undo %q", d.String())
	}
}

func TestPromptsAndTabs(t *testing.T) {
	m, root := newTestModel(t)

	// Quick open by fuzzy name.
	m.handle(press('p', tcell.ModCtrl))
	typeText(m, "util")
	if s := screen(m); !strings.Contains(s[2], "pkg/util.go") || !strings.HasPrefix(s[19], "Go to file: util") {
		t.Fatalf("palette:\n%s", strings.Join(s, "\n"))
	}
	m.handle(press(tcell.KeyEnter, 0))
	if d := m.doc(); d == nil || d.Name() != "util.go" {
		t.Fatal("quick open did not open util.go")
	}
	m.open(filepath.Join(root, "main.go"))
	if len(m.docs) != 2 || m.active != 1 {
		t.Fatalf("tabs: %d active %d", len(m.docs), m.active)
	}

	// Find, then go to line.
	m.handle(press('f', tcell.ModCtrl))
	typeText(m, "println")
	m.handle(press(tcell.KeyEscape, 0))
	if d := m.doc(); d.SelText() != "println" || d.cur != (Pos{3, 8}) {
		t.Fatalf("find: %q %v", d.SelText(), d.cur)
	}
	m.handle(press('g', tcell.ModCtrl))
	typeText(m, "3")
	m.handle(press(tcell.KeyEnter, 0))
	if m.doc().cur != (Pos{2, 0}) {
		t.Fatalf("goto: %v", m.doc().cur)
	}

	// Closing a dirty tab asks first; a new file saves through "save as".
	typeText(m, "x")
	m.handle(press('w', tcell.ModCtrl))
	if m.prompt == nil || m.prompt.kind != pConfirmClose {
		t.Fatal("no confirmation for dirty close")
	}
	m.handle(press('n', 0))
	if len(m.docs) != 1 {
		t.Fatalf("tab not closed: %d", len(m.docs))
	}
	m.handle(press('n', tcell.ModCtrl))
	typeText(m, "hello")
	m.handle(press('s', tcell.ModCtrl))
	typeText(m, "notes/new.txt")
	m.handle(press(tcell.KeyEnter, 0))
	if got, _ := os.ReadFile(filepath.Join(root, "notes", "new.txt")); string(got) != "hello" {
		t.Fatalf("save as wrote %q", got)
	}
	if n := m.tree.Selected(); n == nil || n.name != "new.txt" {
		t.Fatalf("tree did not reveal the new file: %+v", n)
	}

	// Mouse: click a tab, then click into the text.
	click(m, 33, 0)
	if m.doc().Name() != "util.go" {
		t.Fatalf("tab click opened %s", m.doc().Name())
	}
	click(m, 31+3+4, 2)
	if m.doc().cur != (Pos{0, 4}) {
		t.Fatalf("click put the cursor at %v", m.doc().cur)
	}
}

func TestReplace(t *testing.T) {
	m, root := newTestModel(t)
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("foo bar foo\nbaz foo"), 0o644)
	m.open(filepath.Join(root, "a.txt"))
	d := m.doc()

	m.handle(press('r', tcell.ModCtrl))
	typeText(m, "foo")
	m.handle(press(tcell.KeyEnter, 0))
	typeText(m, "x")
	m.handle(press(tcell.KeyEnter, 0)) // replace the first match only
	if d.String() != "x bar foo\nbaz foo" || d.SelText() != "foo" {
		t.Fatalf("replace one: %q sel %q", d.String(), d.SelText())
	}
	m.handle(press(tcell.KeyEnter, tcell.ModAlt)) // replace the rest
	if d.String() != "x bar x\nbaz x" || m.prompt != nil {
		t.Fatalf("replace all: %q", d.String())
	}
	m.handle(press('z', tcell.ModCtrl))
	if d.String() != "x bar foo\nbaz foo" {
		t.Fatalf("undo replace all: %q", d.String())
	}
}

func TestTreeFileManagement(t *testing.T) {
	t.Setenv("PATH", "") // no gio: delete for real instead of trashing
	m, root := newTestModel(t)
	m.focus = focusTree
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(root, rel))
		return err == nil
	}

	// Selection starts on the pkg folder: new file lands inside it and opens.
	m.handle(press('f', 0))
	typeText(m, "new.go")
	m.handle(press(tcell.KeyEnter, 0))
	if !exists("pkg/new.go") || m.doc() == nil || m.doc().Name() != "new.go" {
		t.Fatal("new file not created and opened")
	}

	// Rename it; the open tab follows.
	m.focus = focusTree
	m.handle(press(tcell.KeyF2, 0))
	for range "new.go" {
		m.handle(press(tcell.KeyBackspace, 0))
	}
	typeText(m, "renamed.py")
	m.handle(press(tcell.KeyEnter, 0))
	if exists("pkg/new.go") || !exists("pkg/renamed.py") {
		t.Fatal("rename did not happen")
	}
	if d := m.doc(); d.path != filepath.Join(root, "pkg", "renamed.py") || d.Language() != "Python" {
		t.Fatalf("tab did not follow rename: %s %s", d.path, d.Language())
	}
	if n := m.tree.Selected(); n == nil || n.name != "renamed.py" {
		t.Fatalf("tree selection after rename: %+v", n)
	}

	// Renaming onto an existing file is refused.
	m.handle(press(tcell.KeyF2, 0))
	for range "renamed.py" {
		m.handle(press(tcell.KeyBackspace, 0))
	}
	typeText(m, "util.go")
	m.handle(press(tcell.KeyEnter, 0))
	if !exists("pkg/renamed.py") || !strings.Contains(m.status, "already exists") {
		t.Fatalf("rename over existing file: %q", m.status)
	}

	// New folder, then delete the whole pkg folder; its tab closes.
	m.handle(press('F', tcell.ModShift))
	typeText(m, "sub")
	m.handle(press(tcell.KeyEnter, 0))
	if !exists("pkg/sub") {
		t.Fatal("new folder not created")
	}
	m.tree.Reveal(filepath.Join(root, "pkg"))
	m.handle(press(tcell.KeyDelete, 0))
	m.handle(press('n', 0)) // "no" keeps it
	if !exists("pkg") {
		t.Fatal("delete went ahead without confirmation")
	}
	m.handle(press(tcell.KeyDelete, 0))
	m.handle(press('y', 0))
	if exists("pkg") || len(m.docs) != 0 {
		t.Fatalf("delete: exists=%v docs=%d status=%q", exists("pkg"), len(m.docs), m.status)
	}
}

func TestNewFileInRoot(t *testing.T) {
	m, root := newTestModel(t)
	m.focus = focusTree // selection is on the pkg folder
	m.handle(press('f', 0))
	typeText(m, "/top.txt")
	m.handle(press(tcell.KeyEnter, 0))
	if _, err := os.Stat(filepath.Join(root, "top.txt")); err != nil {
		t.Fatalf("file not created in root: %v (%s)", err, m.status)
	}
}

func TestTreeDragAndDrop(t *testing.T) {
	m, root := newTestModel(t)
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(root, rel))
		return err == nil
	}
	drag := func(fromY, toY int) {
		m.handle(tcell.NewEventMouse(3, fromY, tcell.Button1, 0))
		m.handle(tcell.NewEventMouse(3, toY, tcell.Button1, 0))
		m.handle(tcell.NewEventMouse(3, toY, tcell.ButtonNone, 0))
	}

	// Rows: 1 = pkg/, 2 = main.go. A plain click opens the file, focus stays.
	click(m, 3, 2)
	if d := m.doc(); d == nil || d.Name() != "main.go" || m.focus != focusTree {
		t.Fatal("click did not open main.go with focus left on the tree")
	}
	drag(2, 1) // main.go onto pkg/
	if exists("main.go") || !exists("pkg/main.go") {
		t.Fatalf("drag into folder did not move the file (%s)", m.status)
	}
	if d := m.doc(); d.path != filepath.Join(root, "pkg", "main.go") {
		t.Fatalf("open tab did not follow the move: %s", d.path)
	}
	// pkg/ is now open: 1 = pkg/, 2 = main.go, 3 = util.go. Drag back to the root.
	drag(3, 0)
	if !exists("util.go") || exists("pkg/util.go") {
		t.Fatalf("drag onto the header did not move the file to the root (%s)", m.status)
	}
	drag(1, 2) // a folder cannot be dropped into itself
	if !exists("pkg/main.go") || !exists("pkg") {
		t.Fatal("dropping a folder on its own child moved something")
	}
}
