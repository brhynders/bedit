package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	"github.com/gdamore/tcell/v3"
)

type focus int

const (
	focusEditor focus = iota
	focusTree
)

type promptKind int

const (
	pFind promptKind = iota
	pGoto
	pSaveAs
	pOpen
	pConfirmClose
	pConfirmQuit
	pReplaceFind // find-and-replace, step 1: what to find
	pReplaceWith // step 2: what to put in its place
	pNewFile
	pNewDir
	pRename
	pConfirmDelete
)

// prompt is the single-line input shown in place of the status bar.
type prompt struct {
	kind    promptKind
	label   string
	input   []rune
	pos     int
	hint    string   // shown dimmed after the input
	origin  Pos      // pFind, pReplaceFind: where the search started
	target  string   // tree prompts: the directory or path acted on
	files   []string // pOpen: every file under the root
	results []string // pOpen: files matching input
	sel     int
}

type model struct {
	scr      tcell.Screen
	quit     bool
	w, h     int
	root     string
	tree     *Tree
	showTree bool
	focus    focus
	docs     []*Doc
	active   int
	tabStart int
	prompt   *prompt
	status   string
	lastFind string
	clip     string
	theme    *theme
	title    string

	pasting   bool // inside a bracketed paste: keys are collected, not acted on
	pasteBuf  strings.Builder
	buttons   tcell.ButtonMask // mouse buttons held at the last mouse event
	dragNode  *node            // tree row the mouse went down on
	dropDir   string           // folder a dragged tree row would move into, if any
	dragging  bool
	lastClick time.Time
	clickPos  Pos
}

func newModel(scr tcell.Screen, root, themeName string, dark bool) *model {
	m := &model{scr: scr, root: root, tree: NewTree(root), showTree: true, theme: newTheme(themeName, dark)}
	m.w, m.h = scr.Size()
	return m
}

func (m *model) doc() *Doc {
	if m.active < len(m.docs) {
		return m.docs[m.active]
	}
	return nil
}

// ---- geometry ----

func (m *model) treeW() int {
	if !m.showTree {
		return 0
	}
	return min(30, m.w/3) + 1
}

// edTop is the first screen row of editor text: below the tab bar and its rule.
const edTop = 2

func (m *model) textH() int { return max(1, m.h-1-edTop) }

func (m *model) gutterW() int {
	d := m.doc()
	if d == nil {
		return 0
	}
	return len(strconv.Itoa(len(d.lines))) + 2
}

func (m *model) textW() int { return max(1, m.w-m.treeW()-m.gutterW()) }

func (m *model) scrollToCursor() {
	d := m.doc()
	if d == nil {
		return
	}
	h, w := m.textH(), m.textW()
	if d.cur.Line < d.top {
		d.top = d.cur.Line
	} else if d.cur.Line >= d.top+h {
		d.top = d.cur.Line - h + 1
	}
	vis := d.VisCol(d.cur)
	if vis < d.left {
		d.left = max(0, vis-4)
	} else if vis >= d.left+w {
		d.left = vis - w + 1
	}
}

func (m *model) treeScrollToSel() {
	h := max(1, m.h-2)
	if m.tree.sel < m.tree.top {
		m.tree.top = m.tree.sel
	} else if m.tree.sel >= m.tree.top+h {
		m.tree.top = m.tree.sel - h + 1
	}
}

// ---- documents ----

func (m *model) open(path string) {
	path, _ = filepath.Abs(path)
	for i, d := range m.docs {
		if d.path == path {
			m.active = i
			m.focus = focusEditor
			return
		}
	}
	d, err := OpenDoc(path)
	if err != nil {
		m.status = err.Error()
		return
	}
	m.docs = append(m.docs, d)
	m.active = len(m.docs) - 1
	m.focus = focusEditor
}

func (m *model) closeDoc() {
	if m.doc() == nil {
		return
	}
	m.docs = append(m.docs[:m.active], m.docs[m.active+1:]...)
	m.active = max(0, min(m.active, len(m.docs)-1))
	if len(m.docs) == 0 && m.showTree {
		m.focus = focusTree
	}
}

func (m *model) save() {
	d := m.doc()
	if d == nil {
		return
	}
	if d.path == "" {
		m.prompt = &prompt{kind: pSaveAs, label: "Save as: "}
		return
	}
	if err := d.Save(); err != nil {
		m.status = "Save failed: " + err.Error()
		return
	}
	m.status = "Saved " + d.Name()
	m.tree.Reload()
}

func (m *model) switchTab(delta int) {
	if n := len(m.docs); n > 0 {
		m.active = ((m.active+delta)%n + n) % n
	}
}

// ---- clipboard ----

func (m *model) copy(text string) {
	m.clip = text
	go clipboard.WriteAll(text)      // runs wl-copy/xclip; do not make the keypress wait for it
	m.scr.SetClipboard([]byte(text)) // OSC 52, for terminals and ssh sessions that take it
}

func (m *model) paste() string {
	if s, err := clipboard.ReadAll(); err == nil && s != "" {
		return strings.ReplaceAll(s, "\r\n", "\n")
	}
	return m.clip
}

// ---- events ----

func (m *model) handle(ev tcell.Event) {
	switch ev := ev.(type) {
	case *tcell.EventResize:
		m.w, m.h = m.scr.Size()
		m.scr.Sync()
		m.scrollToCursor()
	case *tcell.EventPaste:
		m.pasting = ev.Start()
		if ev.End() {
			m.pasted(m.pasteBuf.String())
		}
		m.pasteBuf.Reset()
	case *tcell.EventKey:
		if !ev.Pressed() {
			return
		}
		k := toKey(ev)
		switch {
		case m.pasting && k.base == "enter":
			m.pasteBuf.WriteByte('\n')
		case m.pasting && k.base == "tab":
			m.pasteBuf.WriteByte('\t')
		case m.pasting:
			m.pasteBuf.WriteString(k.text)
		case m.prompt != nil:
			m.status = ""
			m.promptKey(k)
		default:
			m.status = ""
			m.key(k)
		}
	case *tcell.EventMouse:
		m.mouse(ev)
	}
}

func (m *model) pasted(text string) {
	if p := m.prompt; p != nil {
		p.insert(strings.ReplaceAll(text, "\n", " "))
		m.promptChanged()
	} else if d := m.doc(); d != nil && m.focus == focusEditor {
		d.Insert(text)
		m.scrollToCursor()
	}
}

func (m *model) mouse(ev *tcell.EventMouse) {
	x, y := ev.Position()
	b := ev.Buttons()
	down, was := b&tcell.Button1 != 0, m.buttons&tcell.Button1 != 0
	m.buttons = b
	switch {
	case b&tcell.WheelUp != 0:
		m.wheel(x, -3)
	case b&tcell.WheelDown != 0:
		m.wheel(x, 3)
	case down && !was:
		m.click(x, y, ev.Modifiers()&tcell.ModShift != 0)
	case down && m.dragging:
		if d := m.doc(); d != nil {
			d.MoveTo(m.mousePos(x, y), true)
			m.scrollToCursor()
		}
	case down && m.dragNode != nil:
		m.dropDir = m.dropTarget(x, y)
	case !down:
		m.dragging = false
		if was {
			m.treeRelease(x, y)
		}
	}
}

func (m *model) key(k key) {
	d := m.doc()
	s := k.name
	switch s {
	case "ctrl+r", "ctrl+h":
		if d != nil {
			from, _ := d.Sel()
			m.prompt = &prompt{kind: pReplaceFind, label: "Replace: ", origin: from}
			if d.HasSel() && d.cur.Line == d.anchor.Line {
				m.prompt.insert(d.SelText())
			} else {
				m.prompt.insert(m.lastFind)
			}
			m.promptChanged()
		}
	case "ctrl+q":
		dirty := 0
		for _, d := range m.docs {
			if d.Dirty() {
				dirty++
			}
		}
		if dirty == 0 {
			m.quit = true
			return
		}
		m.prompt = &prompt{kind: pConfirmQuit, label: fmt.Sprintf("%d unsaved file(s). Quit without saving? [y/n]", dirty)}
	case "ctrl+s":
		m.save()
	case "ctrl+shift+s":
		if d != nil {
			m.prompt = &prompt{kind: pSaveAs, label: "Save as: "}
			m.prompt.insert(m.rel(d.path))
		}
	case "ctrl+w":
		if d != nil && d.Dirty() {
			m.prompt = &prompt{kind: pConfirmClose, label: "Save changes to " + d.Name() + "? [y]es / [n]o / [esc] cancel"}
		} else {
			m.closeDoc()
		}
	case "ctrl+n":
		m.docs = append(m.docs, NewDoc(""))
		m.active = len(m.docs) - 1
		m.focus = focusEditor
	case "ctrl+p", "ctrl+o":
		m.prompt = &prompt{kind: pOpen, label: "Go to file: ", files: listFiles(m.root)}
		m.promptChanged()
	case "ctrl+b":
		m.showTree = !m.showTree
		if !m.showTree {
			m.focus = focusEditor
		}
		m.scrollToCursor()
	case "ctrl+shift+e", "ctrl+0":
		m.showTree, m.focus = true, focusTree
	case "ctrl+1":
		m.focus = focusEditor
	case "f6":
		if m.focus == focusEditor {
			m.showTree, m.focus = true, focusTree
		} else {
			m.focus = focusEditor
		}
	case "f5":
		m.tree.Reload()
	case "ctrl+pgdown", "ctrl+tab":
		m.switchTab(1)
	case "ctrl+pgup", "ctrl+shift+tab":
		m.switchTab(-1)
	case "alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7", "alt+8", "alt+9":
		if i := int(s[4] - '1'); i < len(m.docs) {
			m.active = i
		}
	case "ctrl+f":
		if d != nil {
			from, _ := d.Sel()
			m.prompt = &prompt{kind: pFind, label: "Find: ", origin: from}
			if d.HasSel() && d.cur.Line == d.anchor.Line {
				m.prompt.insert(d.SelText())
			} else {
				m.prompt.insert(m.lastFind)
			}
		}
	case "f3", "shift+f3":
		if d != nil {
			m.findNext(map[string]int{"f3": 1, "shift+f3": -1}[s])
		}
	case "ctrl+g":
		if d != nil {
			m.prompt = &prompt{kind: pGoto, label: "Go to line[:col]: "}
		}
	default:
		if m.focus == focusTree {
			m.treeKey(k)
		} else if d != nil {
			m.editorKey(d, k)
			m.scrollToCursor()
		}
	}
}

func (m *model) rel(path string) string {
	if r, err := filepath.Rel(m.root, path); err == nil && path != "" && !strings.HasPrefix(r, "..") {
		return r
	}
	return path
}

func (m *model) findNext(dir int) {
	d := m.doc()
	from, to := d.Sel()
	if dir > 0 {
		from = to
	}
	if !d.Find(m.lastFind, dir, from) {
		m.status = "No results for " + strconv.Quote(m.lastFind)
	}
	m.scrollToCursor()
}

func (m *model) treeKey(k key) {
	t := m.tree
	n := t.Selected()
	switch k.name {
	case "up":
		t.Move(-1)
	case "down":
		t.Move(1)
	case "pgup":
		t.Move(-m.textH())
	case "pgdown":
		t.Move(m.textH())
	case "home":
		t.Move(-len(t.rows))
	case "end":
		t.Move(len(t.rows))
	case "enter", "space":
		if n != nil && n.dir {
			t.Toggle(n)
		} else if n != nil {
			m.open(n.path)
			m.focus = focusTree
		}
	case "right":
		if n != nil && n.dir && !n.open {
			t.Toggle(n)
		} else if n != nil && n.dir {
			t.Move(1)
		}
	case "left":
		if n != nil && n.dir && n.open {
			t.Toggle(n)
		} else {
			t.Parent()
		}
	case "esc":
		if m.doc() != nil {
			m.focus = focusEditor
		}
	case "f", "F":
		dir := m.root
		if n != nil && n.dir {
			dir = n.path
		} else if n != nil {
			dir = filepath.Dir(n.path)
		}
		if k.name == "f" {
			m.promptNew(pNewFile, dir)
		} else {
			m.promptNew(pNewDir, dir)
		}
	case "f2", "r":
		if n != nil {
			m.prompt = &prompt{kind: pRename, label: "Rename to: ", target: n.path}
			m.prompt.insert(n.name)
		}
	case "delete", "d":
		if n != nil {
			label := "Permanently delete " + n.name
			if canTrash() {
				label = "Move " + n.name + " to trash"
			}
			if n.dir {
				label += " and everything in it"
			}
			m.prompt = &prompt{kind: pConfirmDelete, label: label + "? [y/n]", target: n.path}
		}
	}
	m.treeScrollToSel()
}

func (m *model) editorKey(d *Doc, k key) {
	shift, ctrl, alt := k.shift, k.ctrl, k.alt
	page := m.textH() - 1

	switch k.base {
	case "left":
		if ctrl {
			d.MoveTo(d.wordLeft(d.cur), shift)
		} else {
			d.Left(shift)
		}
	case "right":
		if ctrl {
			d.MoveTo(d.wordRight(d.cur), shift)
		} else {
			d.Right(shift)
		}
	case "up", "down":
		dir := 1
		if k.base == "up" {
			dir = -1
		}
		switch {
		case alt && shift:
			d.CopyLines(dir)
		case alt:
			d.MoveLines(dir)
		case ctrl:
			d.top = max(0, min(d.top+dir, len(d.lines)-1))
		default:
			d.Vertical(dir, shift)
		}
	case "pgup":
		d.Vertical(-page, shift)
	case "pgdown":
		d.Vertical(page, shift)
	case "home":
		if ctrl {
			d.MoveTo(Pos{}, shift)
		} else {
			d.Home(shift)
		}
	case "end":
		if ctrl {
			d.MoveTo(d.end(), shift)
		} else {
			d.End(shift)
		}
	case "backspace":
		if ctrl || alt {
			d.deleteTo(d.wordLeft(d.cur))
		} else {
			d.Backspace(d.indent)
		}
	case "delete":
		if ctrl {
			d.deleteTo(d.wordRight(d.cur))
		} else {
			d.Delete()
		}
	case "enter":
		if ctrl {
			d.End(false)
		}
		d.Newline()
	case "tab":
		first, last := d.selLines()
		switch {
		case shift:
			d.Outdent(d.indent)
		case d.HasSel() && first != last:
			d.Indent(d.indent)
		case d.indent == "\t":
			d.Insert("\t")
		default:
			from, _ := d.Sel()
			n := len(d.indent)
			d.Insert(strings.Repeat(" ", n-d.VisCol(from)%n))
		}
	case "esc":
		d.MoveTo(d.cur, false)
	default:
		switch k.name {
		case "ctrl+a":
			d.MoveTo(Pos{}, false)
			d.MoveTo(d.end(), true)
		case "ctrl+c", "ctrl+x":
			if !d.HasSel() { // no selection: act on the whole line
				d.SelectLine()
			}
			m.copy(d.SelText())
			if k.name == "ctrl+x" {
				d.Insert("")
			}
		case "ctrl+v":
			d.Insert(m.paste())
		case "ctrl+z":
			d.Undo()
		case "ctrl+y", "ctrl+shift+z":
			d.Redo()
		case "ctrl+/", "ctrl+_":
			d.ToggleComment(d.CommentPrefix())
		case "ctrl+shift+k":
			d.DeleteLines()
		case "ctrl+l":
			d.SelectLine()
		case "ctrl+d":
			if d.HasSel() {
				m.lastFind = d.SelText()
				m.findNext(1)
			} else {
				from, to := d.wordAt(d.cur)
				d.MoveTo(from, false)
				d.MoveTo(to, true)
			}
		default:
			if k.text != "" {
				d.Insert(k.text)
			}
		}
	}
}

// ---- prompt ----

func (p *prompt) insert(s string) {
	r := []rune(s)
	p.input = append(p.input[:p.pos], append(r, p.input[p.pos:]...)...)
	p.pos += len(r)
}

func (p *prompt) text() string { return string(p.input) }

// promptChanged reacts to the prompt's input being edited.
func (m *model) promptChanged() {
	p := m.prompt
	switch p.kind {
	case pFind, pReplaceFind:
		m.lastFind = p.text()
		if d := m.doc(); d != nil && !d.Find(m.lastFind, 1, p.origin) {
			d.MoveTo(p.origin, false)
			if m.lastFind != "" {
				m.status = "No results"
			}
		}
		m.scrollToCursor()
	case pOpen:
		p.results = fuzzyFilter(p.text(), p.files, 200)
		p.sel = 0
	}
}

func (m *model) promptKey(k key) {
	p := m.prompt
	s := k.name
	if s == "esc" {
		m.prompt = nil
		return
	}
	switch p.kind {
	case pConfirmQuit:
		m.prompt = nil
		m.quit = s == "y"
		return
	case pConfirmDelete:
		m.prompt = nil
		if s == "y" {
			m.deletePath(p.target)
		}
		return
	case pConfirmClose:
		m.prompt = nil
		switch s {
		case "y", "enter":
			m.save()
			if d := m.doc(); d != nil && !d.Dirty() {
				m.closeDoc()
			}
		case "n":
			m.closeDoc()
		}
		return
	}

	switch s {
	case "enter", "shift+enter", "alt+enter", "f3", "shift+f3", "up", "down":
		m.promptNav(s)
	case "left":
		p.pos = max(0, p.pos-1)
	case "right":
		p.pos = min(len(p.input), p.pos+1)
	case "home":
		p.pos = 0
	case "end":
		p.pos = len(p.input)
	case "backspace":
		if p.pos > 0 {
			p.input = append(p.input[:p.pos-1], p.input[p.pos:]...)
			p.pos--
			m.promptChanged()
		}
	case "delete":
		if p.pos < len(p.input) {
			p.input = append(p.input[:p.pos], p.input[p.pos+1:]...)
			m.promptChanged()
		}
	case "ctrl+backspace", "alt+backspace", "ctrl+u":
		p.input, p.pos = p.input[p.pos:], 0
		m.promptChanged()
	case "ctrl+v":
		p.insert(strings.ReplaceAll(m.paste(), "\n", " "))
		m.promptChanged()
	default:
		if k.text != "" {
			p.insert(k.text)
			m.promptChanged()
		}
	}
}

// promptNav handles enter and the up/down style keys in a prompt.
func (m *model) promptNav(s string) {
	p := m.prompt
	back := s == "up" || s == "shift+enter" || s == "shift+f3"
	switch p.kind {
	case pFind:
		if m.doc() != nil {
			m.findNext(map[bool]int{false: 1, true: -1}[back])
		}
	case pOpen:
		if s == "enter" {
			m.prompt = nil
			if p.sel < len(p.results) {
				path := filepath.Join(m.root, p.results[p.sel])
				m.open(path)
				m.tree.Reveal(path)
				m.treeScrollToSel()
			}
		} else if back {
			p.sel = max(0, p.sel-1)
		} else {
			p.sel = min(len(p.results)-1, p.sel+1)
		}
	case pReplaceFind:
		if s != "enter" {
			m.findNext(map[bool]int{false: 1, true: -1}[back])
		} else if d := m.doc(); d != nil && d.HasSel() && m.lastFind != "" {
			m.prompt = &prompt{kind: pReplaceWith, label: "Replace " + strconv.Quote(m.lastFind) + " with: ",
				hint: "Enter: replace and go to next · Alt+Enter: replace all · Esc: done"}
		}
	case pReplaceWith:
		d := m.doc()
		switch {
		case d == nil:
		case s == "alt+enter":
			m.prompt = nil
			m.status = fmt.Sprintf("Replaced %d occurrence(s)", d.ReplaceAll(m.lastFind, p.text()))
			m.scrollToCursor()
		case s == "enter":
			if d.HasSel() {
				d.Insert(p.text())
			}
			if !d.Find(m.lastFind, 1, d.cur) {
				m.prompt = nil
				m.status = "No more matches"
			}
			m.scrollToCursor()
		default:
			m.findNext(map[bool]int{false: 1, true: -1}[back])
		}
	case pNewFile, pNewDir, pRename:
		name := strings.TrimSpace(p.text())
		if s != "enter" || name == "" {
			return
		}
		m.prompt = nil
		m.treeAction(p.kind, p.target, name)
	case pGoto:
		if s != "enter" {
			return
		}
		m.prompt = nil
		line, col, _ := strings.Cut(p.text(), ":")
		l, err := strconv.Atoi(strings.TrimSpace(line))
		c, _ := strconv.Atoi(strings.TrimSpace(col))
		if d := m.doc(); d != nil && err == nil {
			d.MoveTo(Pos{l - 1, max(0, c-1)}, false)
			m.scrollToCursor()
		}
	case pSaveAs:
		if s != "enter" || strings.TrimSpace(p.text()) == "" {
			return
		}
		m.prompt = nil
		path := strings.TrimSpace(p.text())
		if !filepath.IsAbs(path) {
			path = filepath.Join(m.root, path)
		}
		d := m.doc()
		d.path = path
		d.setLexer()
		m.save()
		m.tree.Reveal(path)
		m.treeScrollToSel()
	}
}

// ---- mouse ----

// mousePos maps a screen cell to a position in the active doc.
func (m *model) mousePos(x, y int) Pos {
	d := m.doc()
	line := max(0, min(d.top+y-edTop, len(d.lines)-1))
	return Pos{line, d.ColAt(line, max(0, x-m.treeW()-m.gutterW()+d.left))}
}

func (m *model) click(x, y int, shift bool) {
	if m.prompt != nil || y >= m.h-1 {
		return
	}
	if x < m.treeW() {
		// Only select here: the row is opened, or dropped elsewhere, on release.
		m.focus = focusTree
		if row := m.tree.top + y - 1; y >= 1 && row < len(m.tree.rows) {
			m.tree.sel = row
			m.dragNode = m.tree.rows[row]
		}
		return
	}
	if y < edTop {
		for i, t := range m.tabLayout() {
			if x := x - m.treeW(); x >= t[0] && x < t[1] {
				m.active = i
			}
		}
		return
	}
	d := m.doc()
	if d == nil {
		return
	}
	m.focus = focusEditor
	p := m.mousePos(x, y)
	if p == m.clickPos && time.Since(m.lastClick) < 400*time.Millisecond {
		from, to := d.wordAt(p)
		d.MoveTo(from, false)
		d.MoveTo(to, true)
	} else {
		d.MoveTo(p, shift)
		m.dragging = true
	}
	m.clickPos, m.lastClick = p, time.Now()
}

// dropTarget returns the folder a tree row dragged to (x, y) would move into,
// or "" if that is not a valid place to drop it.
func (m *model) dropTarget(x, y int) string {
	src := m.dragNode
	if src == nil || x >= m.treeW() || y >= m.h-1 {
		return ""
	}
	dir := m.root
	if row := m.tree.top + y - 1; y >= 1 && row < len(m.tree.rows) {
		n := m.tree.rows[row]
		if n == src {
			return ""
		}
		dir = n.path
		if !n.dir {
			dir = filepath.Dir(n.path)
		}
	}
	if dir == filepath.Dir(src.path) || dir == src.path || strings.HasPrefix(dir, src.path+string(filepath.Separator)) {
		return ""
	}
	return dir
}

// treeRelease finishes a mouse press that began on a tree row: released on
// the same row it opens it, released on another folder it moves it there.
func (m *model) treeRelease(x, y int) {
	src, dir := m.dragNode, m.dropTarget(x, y)
	m.dragNode, m.dropDir = nil, ""
	switch {
	case src == nil:
	case dir != "":
		// treeAction takes the new name relative to the row's current folder.
		name, _ := filepath.Rel(filepath.Dir(src.path), filepath.Join(dir, src.name))
		m.treeAction(pRename, src.path, name)
	case x < m.treeW() && m.tree.Selected() == src && m.tree.top+y-1 == m.tree.sel:
		if src.dir {
			m.tree.Toggle(src)
		} else {
			m.open(src.path)
			m.focus = focusTree
		}
	}
}

func (m *model) wheel(x, delta int) {
	if x < m.treeW() {
		m.tree.top = max(0, min(m.tree.top+delta, len(m.tree.rows)-1))
	} else if d := m.doc(); d != nil {
		d.top = max(0, min(d.top+delta, len(d.lines)-1))
	}
}

// ---- file management ----

// promptNew asks for the name of a new file or folder to create in dir.
func (m *model) promptNew(kind promptKind, dir string) {
	label := "New file"
	if kind == pNewDir {
		label = "New folder"
	}
	m.prompt = &prompt{kind: kind, label: label + ": ", target: dir}
	if dir != m.root {
		m.prompt.label = label + " in " + m.rel(dir) + "/: "
		m.prompt.hint = "start with / to create it in the project root"
	}
}

func canTrash() bool {
	_, err := exec.LookPath("gio")
	return err == nil
}

// treeAction creates a file or folder named name inside target, or renames
// target to name.
func (m *model) treeAction(kind promptKind, target, name string) {
	dir := target
	if kind == pRename {
		dir = filepath.Dir(target)
	}
	if strings.HasPrefix(name, "/") { // a leading slash means the project root
		dir = m.root
	}
	path := filepath.Join(dir, name)
	if _, err := os.Lstat(path); err == nil {
		m.status = m.rel(path) + " already exists"
		return
	}
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil {
		switch kind {
		case pNewDir:
			err = os.Mkdir(path, 0o755)
		case pNewFile:
			var f *os.File
			if f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
				f.Close()
			}
		case pRename:
			if err = os.Rename(target, path); err == nil {
				for _, d := range m.docs {
					if d.path == target || strings.HasPrefix(d.path, target+string(filepath.Separator)) {
						d.path = path + d.path[len(target):]
						d.setLexer()
					}
				}
			}
		}
	}
	if err != nil {
		m.status = err.Error()
		return
	}
	m.tree.Reload()
	m.tree.Reveal(path)
	m.treeScrollToSel()
	if kind == pNewFile {
		m.open(path)
		m.focus = focusTree
	}
}

// deletePath trashes path (or deletes it where there is no trash) and closes
// any tabs showing it.
func (m *model) deletePath(path string) {
	var err error
	if canTrash() {
		if out, e := exec.Command("gio", "trash", "--", path).CombinedOutput(); e != nil {
			err = fmt.Errorf("trash failed: %s", strings.TrimSpace(string(out)))
		}
	} else {
		err = os.RemoveAll(path)
	}
	if err != nil {
		m.status = err.Error()
		return
	}
	for i := len(m.docs) - 1; i >= 0; i-- {
		if p := m.docs[i].path; p == path || strings.HasPrefix(p, path+string(filepath.Separator)) {
			m.active = i
			m.closeDoc()
		}
	}
	m.status = "Deleted " + filepath.Base(path)
	m.tree.Reload()
	m.treeScrollToSel()
}
