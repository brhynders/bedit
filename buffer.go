package main

import (
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
)

const tabWidth = 4

// Pos is a position in a buffer: line index and rune index within the line.
type Pos struct{ Line, Col int }

func (p Pos) before(q Pos) bool {
	return p.Line < q.Line || (p.Line == q.Line && p.Col < q.Col)
}

// edit is one undoable replacement of [from, oldEnd) by inserted, which then
// spans [from, newEnd).
type edit struct {
	id                      int
	from, oldEnd, newEnd    Pos
	removed, inserted       string
	curBefore, anchorBefore Pos
}

// Buffer is the text of one file plus cursor, selection and undo history.
// Every change goes through Replace.
type Buffer struct {
	lines       [][]rune
	cur, anchor Pos // anchor == cur means no selection
	wantCol     int // visual column to keep while moving vertically; -1 = unset
	undo, redo  []edit
	nextID      int
	savedID     int
	canMerge    bool
	version     int // bumped on every text change
}

func NewBuffer(text string) *Buffer {
	b := &Buffer{wantCol: -1, nextID: 1}
	for _, l := range strings.Split(text, "\n") {
		b.lines = append(b.lines, []rune(l))
	}
	return b
}

func (b *Buffer) String() string {
	return b.Text(Pos{}, b.end())
}

func (b *Buffer) end() Pos {
	last := len(b.lines) - 1
	return Pos{last, len(b.lines[last])}
}

func (b *Buffer) clamp(p Pos) Pos {
	p.Line = max(0, min(p.Line, len(b.lines)-1))
	p.Col = max(0, min(p.Col, len(b.lines[p.Line])))
	return p
}

// Text returns the text in [from, to).
func (b *Buffer) Text(from, to Pos) string {
	if from.Line == to.Line {
		return string(b.lines[from.Line][from.Col:to.Col])
	}
	var sb strings.Builder
	sb.WriteString(string(b.lines[from.Line][from.Col:]))
	for l := from.Line + 1; l < to.Line; l++ {
		sb.WriteByte('\n')
		sb.WriteString(string(b.lines[l]))
	}
	sb.WriteByte('\n')
	sb.WriteString(string(b.lines[to.Line][:to.Col]))
	return sb.String()
}

// rawReplace swaps [from, to) for text without touching history and returns
// the end of the inserted text.
func (b *Buffer) rawReplace(from, to Pos, text string) Pos {
	parts := strings.Split(text, "\n")
	head := b.lines[from.Line][:from.Col]
	tail := b.lines[to.Line][to.Col:]
	repl := make([][]rune, len(parts))
	for i, p := range parts {
		repl[i] = []rune(p)
	}
	end := Pos{from.Line + len(parts) - 1, len(repl[len(parts)-1])}
	if len(parts) == 1 {
		end.Col += len(head)
	}
	repl[0] = append(append([]rune{}, head...), repl[0]...)
	repl[len(parts)-1] = append(repl[len(parts)-1], tail...)

	out := make([][]rune, 0, len(b.lines)-(to.Line-from.Line+1)+len(repl))
	out = append(out, b.lines[:from.Line]...)
	out = append(out, repl...)
	out = append(out, b.lines[to.Line+1:]...)
	b.lines = out
	b.version++
	return end
}

// Replace swaps [from, to) for text, records it for undo and leaves the cursor
// after the inserted text.
func (b *Buffer) Replace(from, to Pos, text string) {
	removed := b.Text(from, to)
	if removed == "" && text == "" {
		return
	}
	curBefore, anchorBefore := b.cur, b.anchor
	end := b.rawReplace(from, to, text)

	typed := removed == "" && len([]rune(text)) == 1 && text != "\n"
	if n := len(b.undo); typed && b.canMerge && text != " " && n > 0 &&
		b.undo[n-1].removed == "" && b.undo[n-1].newEnd == from {
		b.undo[n-1].inserted += text
		b.undo[n-1].newEnd = end
	} else {
		b.undo = append(b.undo, edit{b.nextID, from, to, end, removed, text, curBefore, anchorBefore})
		b.nextID++
	}
	b.redo = nil
	b.cur, b.anchor = end, end
	b.wantCol = -1
	b.canMerge = typed
}

func (b *Buffer) Undo() {
	if len(b.undo) == 0 {
		return
	}
	e := b.undo[len(b.undo)-1]
	b.undo = b.undo[:len(b.undo)-1]
	b.rawReplace(e.from, e.newEnd, e.removed)
	b.redo = append(b.redo, e)
	b.cur, b.anchor = e.curBefore, e.anchorBefore
	b.wantCol, b.canMerge = -1, false
}

func (b *Buffer) Redo() {
	if len(b.redo) == 0 {
		return
	}
	e := b.redo[len(b.redo)-1]
	b.redo = b.redo[:len(b.redo)-1]
	end := b.rawReplace(e.from, e.oldEnd, e.inserted)
	b.undo = append(b.undo, e)
	b.cur, b.anchor = end, end
	b.wantCol, b.canMerge = -1, false
}

func (b *Buffer) Dirty() bool {
	top := 0
	if n := len(b.undo); n > 0 {
		top = b.undo[n-1].id
	}
	return top != b.savedID
}

func (b *Buffer) MarkSaved() {
	b.savedID = 0
	if n := len(b.undo); n > 0 {
		b.savedID = b.undo[n-1].id
	}
	b.canMerge = false
}

// ---- selection ----

func (b *Buffer) HasSel() bool { return b.cur != b.anchor }

// Sel returns the selection ordered start, end.
func (b *Buffer) Sel() (Pos, Pos) {
	if b.anchor.before(b.cur) {
		return b.anchor, b.cur
	}
	return b.cur, b.anchor
}

func (b *Buffer) SelText() string {
	from, to := b.Sel()
	return b.Text(from, to)
}

// selLines returns the first and last line touched by the selection. A
// selection ending at column 0 does not count that last line.
func (b *Buffer) selLines() (int, int) {
	from, to := b.Sel()
	if to.Line > from.Line && to.Col == 0 {
		to.Line--
	}
	return from.Line, to.Line
}

// ---- movement ----

func (b *Buffer) MoveTo(p Pos, extend bool) {
	b.cur = b.clamp(p)
	if !extend {
		b.anchor = b.cur
	}
	b.wantCol, b.canMerge = -1, false
}

func (b *Buffer) Left(extend bool) {
	if !extend && b.HasSel() {
		from, _ := b.Sel()
		b.MoveTo(from, false)
		return
	}
	p := b.cur
	if p.Col > 0 {
		p.Col--
	} else if p.Line > 0 {
		p.Line--
		p.Col = len(b.lines[p.Line])
	}
	b.MoveTo(p, extend)
}

func (b *Buffer) Right(extend bool) {
	if !extend && b.HasSel() {
		_, to := b.Sel()
		b.MoveTo(to, false)
		return
	}
	p := b.cur
	if p.Col < len(b.lines[p.Line]) {
		p.Col++
	} else if p.Line < len(b.lines)-1 {
		p.Line++
		p.Col = 0
	}
	b.MoveTo(p, extend)
}

// Vertical moves the cursor by delta lines, keeping its visual column.
func (b *Buffer) Vertical(delta int, extend bool) {
	want := b.wantCol
	if want < 0 {
		want = b.VisCol(b.cur)
	}
	line := b.cur.Line + delta
	p := Pos{line, 0}
	switch {
	case line < 0:
		p = Pos{}
	case line >= len(b.lines):
		p = b.end()
	default:
		p.Col = b.ColAt(line, want)
	}
	b.MoveTo(p, extend)
	b.wantCol = want
}

// Home toggles between the first non-blank column and column 0.
func (b *Buffer) Home(extend bool) {
	indent := leadingWS(b.lines[b.cur.Line])
	if b.cur.Col == indent {
		indent = 0
	}
	b.MoveTo(Pos{b.cur.Line, indent}, extend)
}

func (b *Buffer) End(extend bool) {
	b.MoveTo(Pos{b.cur.Line, len(b.lines[b.cur.Line])}, extend)
}

func charClass(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return 0
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return 1
	}
	return 2
}

func (b *Buffer) wordRight(p Pos) Pos {
	line := b.lines[p.Line]
	if p.Col >= len(line) {
		if p.Line < len(b.lines)-1 {
			return Pos{p.Line + 1, 0}
		}
		return p
	}
	for p.Col < len(line) && charClass(line[p.Col]) == 0 {
		p.Col++
	}
	if p.Col < len(line) {
		c := charClass(line[p.Col])
		for p.Col < len(line) && charClass(line[p.Col]) == c {
			p.Col++
		}
	}
	return p
}

func (b *Buffer) wordLeft(p Pos) Pos {
	line := b.lines[p.Line]
	if p.Col == 0 {
		if p.Line > 0 {
			return Pos{p.Line - 1, len(b.lines[p.Line-1])}
		}
		return p
	}
	for p.Col > 0 && charClass(line[p.Col-1]) == 0 {
		p.Col--
	}
	if p.Col > 0 {
		c := charClass(line[p.Col-1])
		for p.Col > 0 && charClass(line[p.Col-1]) == c {
			p.Col--
		}
	}
	return p
}

// wordAt returns the bounds of the word (or run of like characters) at p.
func (b *Buffer) wordAt(p Pos) (Pos, Pos) {
	line := b.lines[p.Line]
	if len(line) == 0 {
		return p, p
	}
	i := min(p.Col, len(line)-1)
	if p.Col > 0 && (p.Col == len(line) || charClass(line[p.Col]) != 1) && charClass(line[p.Col-1]) == 1 {
		i = p.Col - 1
	}
	c := charClass(line[i])
	s, e := i, i+1
	for s > 0 && charClass(line[s-1]) == c {
		s--
	}
	for e < len(line) && charClass(line[e]) == c {
		e++
	}
	return Pos{p.Line, s}, Pos{p.Line, e}
}

// ---- visual columns ----

func runeWidth(r rune, vis int) int {
	if r == '\t' {
		return tabWidth - vis%tabWidth
	}
	if r < 32 || r == 127 {
		return 1
	}
	return runewidth.RuneWidth(r)
}

// VisCol returns the screen column of p within its line.
func (b *Buffer) VisCol(p Pos) int {
	vis := 0
	for _, r := range b.lines[p.Line][:p.Col] {
		vis += runeWidth(r, vis)
	}
	return vis
}

// ColAt returns the rune index in line closest to screen column vis.
func (b *Buffer) ColAt(line, vis int) int {
	v := 0
	for i, r := range b.lines[line] {
		w := runeWidth(r, v)
		if v+w > vis {
			if vis-v >= (w+1)/2 && w > 1 {
				return i + 1
			}
			return i
		}
		v += w
	}
	return len(b.lines[line])
}

func leadingWS(line []rune) int {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i
}

// ---- editing ----

// Insert replaces the selection (if any) with text.
func (b *Buffer) Insert(text string) {
	from, to := b.Sel()
	b.Replace(from, to, text)
}

func (b *Buffer) Newline() {
	from, _ := b.Sel()
	line := b.lines[from.Line]
	indent := min(leadingWS(line), from.Col)
	b.Insert("\n" + string(line[:indent]))
}

// deleteTo deletes the selection, or else the text between the cursor and p.
func (b *Buffer) deleteTo(p Pos) {
	if !b.HasSel() {
		b.anchor = b.clamp(p)
	}
	b.Insert("")
}

func (b *Buffer) Backspace(indent string) {
	p := b.cur
	switch {
	case p.Col == 0 && p.Line > 0:
		p = Pos{p.Line - 1, len(b.lines[p.Line-1])}
	case p.Col > 0:
		// Inside space indentation, step back a whole indent level.
		n := len(indent)
		if indent != "\t" && p.Col <= leadingWS(b.lines[p.Line]) && p.Col%n == 0 &&
			strings.TrimLeft(string(b.lines[p.Line][p.Col-n:p.Col]), " ") == "" {
			p.Col -= n
		} else {
			p.Col--
		}
	}
	b.deleteTo(p)
}

func (b *Buffer) Delete() {
	p := b.cur
	if p.Col < len(b.lines[p.Line]) {
		p.Col++
	} else if p.Line < len(b.lines)-1 {
		p = Pos{p.Line + 1, 0}
	}
	b.deleteTo(p)
}

// replaceLines swaps whole lines first..last for the given lines.
func (b *Buffer) replaceLines(first, last int, lines []string) {
	b.Replace(Pos{first, 0}, Pos{last, len(b.lines[last])}, strings.Join(lines, "\n"))
}

func (b *Buffer) lineStrings(first, last int) []string {
	out := make([]string, 0, last-first+1)
	for l := first; l <= last; l++ {
		out = append(out, string(b.lines[l]))
	}
	return out
}

// mapLines rewrites every line touched by the selection, keeping the selection
// on the same lines.
func (b *Buffer) mapLines(fn func(lines []string)) {
	first, last := b.selLines()
	cur, anchor := b.cur, b.anchor
	lines := b.lineStrings(first, last)
	before := append([]string{}, lines...)
	fn(lines)
	b.replaceLines(first, last, lines)
	shift := func(p Pos) Pos {
		if p.Line >= first && p.Line <= last {
			i := p.Line - first
			p.Col += len([]rune(lines[i])) - len([]rune(before[i]))
		}
		return b.clamp(p)
	}
	b.cur, b.anchor = shift(cur), shift(anchor)
}

func (b *Buffer) Indent(indent string) {
	b.mapLines(func(lines []string) {
		for i, l := range lines {
			if l != "" {
				lines[i] = indent + l
			}
		}
	})
}

func (b *Buffer) Outdent(indent string) {
	b.mapLines(func(lines []string) {
		for i, l := range lines {
			switch {
			case strings.HasPrefix(l, "\t"):
				lines[i] = l[1:]
			default:
				n := 0
				for n < len(l) && n < max(len(indent), 2) && l[n] == ' ' {
					n++
				}
				if indent == "\t" {
					n = min(n, tabWidth)
				}
				lines[i] = l[n:]
			}
		}
	})
}

// ToggleComment adds or removes a line-comment prefix on the selected lines.
func (b *Buffer) ToggleComment(prefix string) {
	b.mapLines(func(lines []string) {
		all, minIndent := true, -1
		for _, l := range lines {
			t := strings.TrimLeft(l, " \t")
			if t == "" {
				continue
			}
			if ind := len(l) - len(t); minIndent < 0 || ind < minIndent {
				minIndent = ind
			}
			if !strings.HasPrefix(t, prefix) {
				all = false
			}
		}
		if minIndent < 0 { // only blank lines
			return
		}
		for i, l := range lines {
			t := strings.TrimLeft(l, " \t")
			if t == "" {
				continue
			}
			if all {
				ind := l[:len(l)-len(t)]
				lines[i] = ind + strings.TrimPrefix(strings.TrimPrefix(t, prefix), " ")
			} else {
				lines[i] = l[:minIndent] + prefix + " " + l[minIndent:]
			}
		}
	})
}

// MoveLines moves the selected lines up (dir -1) or down (dir 1).
func (b *Buffer) MoveLines(dir int) {
	first, last := b.selLines()
	if (dir < 0 && first == 0) || (dir > 0 && last == len(b.lines)-1) {
		return
	}
	cur, anchor := b.cur, b.anchor
	block := b.lineStrings(first, last)
	if dir < 0 {
		b.replaceLines(first-1, last, append(block, string(b.lines[first-1])))
	} else {
		b.replaceLines(first, last+1, append([]string{string(b.lines[last+1])}, block...))
	}
	cur.Line += dir
	anchor.Line += dir
	b.cur, b.anchor = cur, anchor
}

// CopyLines duplicates the selected lines above (dir -1) or below (dir 1),
// leaving the selection on the new copy for dir 1.
func (b *Buffer) CopyLines(dir int) {
	first, last := b.selLines()
	cur, anchor := b.cur, b.anchor
	block := b.lineStrings(first, last)
	b.replaceLines(first, last, append(block, block...))
	if dir > 0 {
		cur.Line += last - first + 1
		anchor.Line += last - first + 1
	}
	b.cur, b.anchor = cur, anchor
}

func (b *Buffer) DeleteLines() {
	first, last := b.selLines()
	col := b.cur.Col
	switch {
	case last < len(b.lines)-1:
		b.Replace(Pos{first, 0}, Pos{last + 1, 0}, "")
	case first > 0:
		b.Replace(Pos{first - 1, len(b.lines[first-1])}, b.end(), "")
	default:
		b.Replace(Pos{}, b.end(), "")
	}
	b.MoveTo(Pos{b.cur.Line, col}, false)
}

// SelectLine selects the cursor's line including its newline.
func (b *Buffer) SelectLine() {
	first, last := b.selLines()
	b.anchor = Pos{first, 0}
	b.cur = b.clamp(Pos{last + 1, 0})
	if last == len(b.lines)-1 {
		b.cur = b.end()
	}
}

// Find selects the next (dir 1) or previous (dir -1) match of query starting
// from the selection. It is case-insensitive unless query has upper case.
func (b *Buffer) Find(query string, dir int, from Pos) bool {
	if query == "" {
		return false
	}
	q, match := matcher(query)
	n := len(b.lines)
	for step := 0; step <= n; step++ {
		l := ((from.Line+dir*step)%n + n) % n
		line := b.lines[l]
		lo, hi := 0, len(line)-len(q)
		if step == 0 {
			if dir > 0 {
				lo = from.Col
			} else {
				hi = min(hi, from.Col-len(q))
			}
		}
		if step == n { // wrapped all the way round to the starting line
			if dir > 0 {
				hi = min(hi, from.Col-1)
			} else {
				lo = from.Col
			}
		}
		for i := lo; i <= hi; i++ {
			c := i
			if dir < 0 {
				c = hi - (i - lo)
			}
			if match(line, c) {
				b.MoveTo(Pos{l, c}, false)
				b.MoveTo(Pos{l, c + len(q)}, true)
				return true
			}
		}
	}
	return false
}

// matcher returns query as runes and a function reporting whether it occurs
// in line at a given index. Matching ignores case unless query has upper case.
func matcher(query string) ([]rune, func(line []rune, at int) bool) {
	fold := strings.ToLower(query) == query
	q := []rune(query)
	return q, func(line []rune, at int) bool {
		if at+len(q) > len(line) {
			return false
		}
		for i, r := range q {
			c := line[at+i]
			if fold {
				c = unicode.ToLower(c)
			}
			if c != r {
				return false
			}
		}
		return true
	}
}

// ReplaceAll replaces every match of query with repl as one undo step and
// returns how many it replaced.
func (b *Buffer) ReplaceAll(query, repl string) int {
	if query == "" {
		return 0
	}
	q, match := matcher(query)
	count, line := 0, b.cur.Line
	out := make([]string, len(b.lines))
	for l, src := range b.lines {
		var sb strings.Builder
		for i := 0; i < len(src); {
			if match(src, i) {
				sb.WriteString(repl)
				i += len(q)
				count++
			} else {
				sb.WriteRune(src[i])
				i++
			}
		}
		out[l] = sb.String()
	}
	if count > 0 {
		b.replaceLines(0, len(b.lines)-1, out)
		b.MoveTo(Pos{line, 0}, false)
	}
	return count
}
