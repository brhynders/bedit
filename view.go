package main

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/gdamore/tcell/v3"
	"github.com/mattn/go-runewidth"
)

type styleKey struct {
	tt  chroma.TokenType
	sel bool
}

// theme holds the chroma style and the cell styles derived from it.
type theme struct {
	chroma *chroma.Style
	tokens map[styleKey]tcell.Style

	plain, sel, faint, bold, accent, status, drop tcell.Style
}

func newTheme(name string, dark bool) *theme {
	selBg := int32(0x264F78)
	if !dark {
		selBg = 0xADD6FF
	}
	if name == "" {
		name = "github-dark"
		if !dark {
			name = "github"
		}
	}
	plain := tcell.StyleDefault
	return &theme{
		chroma: styles.Get(name),
		tokens: map[styleKey]tcell.Style{},
		plain:  plain,
		sel:    plain.Background(tcell.NewHexColor(selBg)),
		faint:  plain.Dim(true),
		bold:   plain.Bold(true),
		accent: plain.Foreground(tcell.NewHexColor(0x007ACC)),
		status: plain.Background(tcell.NewHexColor(0x007ACC)).Foreground(tcell.NewHexColor(0xFFFFFF)),
		drop:   plain.Reverse(true).Dim(true), // folder a dragged tree row would land in
	}
}

func (t *theme) token(tt chroma.TokenType, sel bool) tcell.Style {
	k := styleKey{tt, sel}
	if s, ok := t.tokens[k]; ok {
		return s
	}
	e := t.chroma.Get(tt)
	s := t.plain
	if sel {
		s = t.sel
	}
	if c := e.Colour; c.IsSet() {
		s = s.Foreground(tcell.NewRGBColor(int32(c.Red()), int32(c.Green()), int32(c.Blue())))
	}
	s = s.Bold(e.Bold == chroma.Yes).Italic(e.Italic == chroma.Yes).Underline(e.Underline == chroma.Yes)
	t.tokens[k] = s
	return s
}

// text draws s at (x, y), clipped to w cells, and returns the column after it.
func (m *model) text(x, y, w int, s string, st tcell.Style) int {
	end := x + w
	for _, r := range s {
		cw := runewidth.RuneWidth(r)
		if cw == 0 {
			continue
		}
		if x+cw > end {
			break
		}
		m.scr.SetContent(x, y, r, nil, st)
		x += cw
	}
	return x
}

// row draws s over a w-cell strip filled with st, ending s with "…" if cut.
func (m *model) row(x, y, w int, s string, st tcell.Style) {
	for i := range w {
		m.scr.SetContent(x+i, y, ' ', nil, st)
	}
	m.text(x, y, w, runewidth.Truncate(s, w, "…"), st)
}

func (m *model) draw() {
	s := m.scr
	m.w, m.h = s.Size()
	s.Clear()
	s.HideCursor()
	d := m.doc()
	title := "bedit"
	if d != nil {
		title = d.Name() + " - bedit"
	}
	if title != m.title {
		m.title = title
		s.SetTitle(title)
	}
	if m.w < 8 || m.h < 3 {
		s.Show()
		return
	}

	tw, edW := m.treeW(), m.w-m.treeW()
	for y := 0; y < m.h-1; y++ {
		if tw > 0 {
			m.treeRow(y, tw-1)
			m.text(tw-1, y, 1, "│", m.theme.faint)
		}
		switch {
		case y == 0:
			m.tabBar(tw, edW)
		case y == 1:
			m.tabRule(tw, edW)
		case m.prompt != nil && m.prompt.kind == pOpen:
			m.paletteRow(tw, y, edW)
		case d == nil:
			m.welcomeRow(tw, y, edW)
		case d.top+y-edTop < len(d.lines):
			m.editorRow(d, d.top+y-edTop, tw, y, edW)
		}
	}

	if p := m.prompt; p != nil {
		x := m.text(0, m.h-1, m.w, p.label, m.theme.bold)
		cur := x + runewidth.StringWidth(string(p.input[:p.pos]))
		x = m.text(x, m.h-1, m.w-x, string(p.input), m.theme.plain)
		if note := strings.TrimSpace(m.status + "   " + p.hint); note != "" {
			m.text(x, m.h-1, m.w-x, runewidth.Truncate("   "+note, max(0, m.w-x), "…"), m.theme.faint)
		}
		s.ShowCursor(min(cur, m.w-1), m.h-1)
	} else {
		m.statusBar(d)
		if d != nil && m.focus == focusEditor {
			x, y := d.VisCol(d.cur)-d.left, d.cur.Line-d.top
			if x >= 0 && x < m.textW() && y >= 0 && y < m.textH() {
				s.ShowCursor(tw+m.gutterW()+x, y+edTop)
			}
		}
	}
	s.Show()
}

func (m *model) treeRow(y, w int) {
	if y == 0 {
		st := m.theme.bold
		if m.dropDir == m.root {
			st = m.theme.drop
		}
		m.row(0, y, w, " "+strings.ToUpper(filepath.Base(m.root)), st)
		return
	}
	i := m.tree.top + y - 1
	if i >= len(m.tree.rows) {
		return
	}
	n := m.tree.rows[i]
	icon := "  "
	if n.dir && n.open {
		icon = "▾ "
	} else if n.dir {
		icon = "▸ "
	}
	st := m.theme.plain
	d := m.doc()
	switch {
	case n.path == m.dropDir:
		st = m.theme.drop
	case i == m.tree.sel:
		st = m.theme.sel
	case d != nil && d.path == n.path:
		st = m.theme.bold
	}
	m.row(0, y, w, " "+strings.Repeat("  ", n.depth)+icon+n.name, st)
}

func (m *model) tabLabel(d *Doc) string {
	mark := " "
	if d.Dirty() {
		mark = "●"
	}
	return " " + d.Name() + " " + mark + " "
}

// tabLayout returns each tab's [start, end) columns within the tab bar,
// scrolling the bar so the active tab is visible. Hidden tabs get {-1, -1}.
func (m *model) tabLayout() [][2]int {
	w := m.w - m.treeW()
	m.tabStart = max(0, min(m.tabStart, m.active))
	for {
		out := make([][2]int, len(m.docs))
		x := 0
		for i, d := range m.docs {
			if i < m.tabStart {
				out[i] = [2]int{-1, -1}
				continue
			}
			out[i] = [2]int{x, x + runewidth.StringWidth(m.tabLabel(d))}
			x = out[i][1]
		}
		if m.active >= len(m.docs) || out[m.active][1] <= w || m.tabStart >= m.active {
			return out
		}
		m.tabStart++
	}
}

func (m *model) tabBar(x, w int) {
	for i, t := range m.tabLayout() {
		if t[0] < 0 || t[0] >= w {
			continue
		}
		st := m.theme.faint
		if i == m.active {
			st = m.theme.bold
		}
		m.text(x+t[0], 0, w-t[0], m.tabLabel(m.docs[i]), st)
	}
}

// tabRule draws the line under the tab bar: thin and dim, with an
// accent-coloured stretch under the active tab.
func (m *model) tabRule(x, w int) {
	if x > 0 {
		m.text(x-1, 1, 1, "├", m.theme.faint)
	}
	for i := range w {
		m.scr.SetContent(x+i, 1, '─', nil, m.theme.faint)
	}
	if t := m.tabLayout(); m.active < len(t) {
		for i := t[m.active][0]; i < min(t[m.active][1], w); i++ {
			m.scr.SetContent(x+i, 1, '─', nil, m.theme.accent)
		}
	}
}

func (m *model) welcomeRow(x, y, w int) {
	lines := []string{
		"", "  bedit", "",
		"  Ctrl+P        Go to file",
		"  Ctrl+N        New file",
		"  Ctrl+B        Toggle file tree",
		"  F6 / Esc      Switch between tree and editor",
		"  Ctrl+F / R    Find / replace",
		"  Ctrl+Q        Quit",
		"",
		"  In the tree:  f new file · F new folder · r rename · d delete",
	}
	if y-edTop < len(lines) {
		m.text(x, y, w, lines[y-edTop], m.theme.faint)
	}
}

func (m *model) paletteRow(x, y, w int) {
	p := m.prompt
	i := y - edTop + max(0, p.sel-m.textH()+1)
	if i >= len(p.results) {
		return
	}
	st := m.theme.plain
	if i == p.sel {
		st = m.theme.sel
	}
	m.row(x, y, w, " "+p.results[i], st)
}

func (m *model) statusBar(d *Doc) {
	left, right := " "+m.status, ""
	if d != nil {
		if m.status == "" {
			left = " " + m.rel(d.path)
		}
		indent := "Tab Size: " + strconv.Itoa(tabWidth)
		if d.indent != "\t" {
			indent = "Spaces: " + strconv.Itoa(len(d.indent))
		}
		eol := "LF"
		if d.crlf {
			eol = "CRLF"
		}
		right = fmt.Sprintf("Ln %d, Col %d   %s   %s   %s ", d.cur.Line+1, d.cur.Col+1, indent, eol, d.Language())
	}
	rw := runewidth.StringWidth(right)
	if runewidth.StringWidth(left)+rw > m.w {
		rw = 0
	}
	m.row(0, m.h-1, m.w-rw, left, m.theme.status)
	m.text(m.w-rw, m.h-1, rw, right, m.theme.status)
}

// editorRow draws one line of the doc at screen row y: gutter, then
// highlighted text clipped to the horizontal scroll window.
func (m *model) editorRow(d *Doc, l, x, y, w int) {
	st := m.theme.faint
	if l == d.cur.Line {
		st = m.theme.plain
	}
	x = m.text(x, y, w, fmt.Sprintf(" %*d ", m.gutterW()-2, l+1), st)
	w -= m.gutterW()

	line := d.lines[l]
	selFrom, selTo := -1, -1
	if from, to := d.Sel(); d.HasSel() && l >= from.Line && l <= to.Line {
		selFrom, selTo = 0, len(line)+1 // +1: the newline shows as a selected cell
		if l == from.Line {
			selFrom = from.Col
		}
		if l == to.Line {
			selTo = to.Col
		}
	}

	spans := d.Spans(l)
	si, used := 0, 0
	vis, right := 0, d.left+w
	lastX, lastR, comb := -1, rune(0), []rune(nil) // last drawn cell, for combining marks
	for i, r := range line {
		for si < len(spans) && used >= spans[si].n {
			si, used = si+1, 0
		}
		tt := chroma.Text
		if si < len(spans) {
			tt = spans[si].tt
			used++
		}
		st := m.theme.token(tt, i >= selFrom && i < selTo)
		cw := runeWidth(r, vis)
		start := vis
		vis += cw
		if cw == 0 {
			if lastX >= 0 {
				comb = append(comb, r)
				m.scr.SetContent(lastX, y, lastR, comb, st)
			}
			continue
		}
		lastX = -1
		if vis <= d.left {
			continue
		}
		if start >= right {
			break
		}
		cx := x + max(start, d.left) - d.left
		switch {
		case r == '\t' || start < d.left || vis > right:
			// Tabs, and wide runes cut by the window edge, show as blanks.
			for j := range min(vis, right) - max(start, d.left) {
				m.scr.SetContent(cx+j, y, ' ', nil, st)
			}
		case r < 32 || r == 127:
			m.scr.SetContent(cx, y, '·', nil, st)
		default:
			m.scr.SetContent(cx, y, r, nil, st)
			lastX, lastR, comb = cx, r, nil
		}
	}
	if selTo > len(line) && vis >= d.left && vis < right {
		m.scr.SetContent(x+vis-d.left, y, ' ', nil, m.theme.sel)
	}
}
