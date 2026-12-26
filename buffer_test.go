package main

import "testing"

func TestReplaceUndoRedo(t *testing.T) {
	b := NewBuffer("hello\nworld")
	b.MoveTo(Pos{0, 5}, false)
	b.Insert(",")
	b.Insert(" ")
	b.Insert("x")
	b.Insert("y")
	if got := b.String(); got != "hello, xy\nworld" {
		t.Fatalf("insert: %q", got)
	}
	b.Undo() // " xy" typed as one group
	if got := b.String(); got != "hello,\nworld" {
		t.Fatalf("undo: %q", got)
	}
	b.Redo()
	if got := b.String(); got != "hello, xy\nworld" {
		t.Fatalf("redo: %q", got)
	}
	if b.cur != (Pos{0, 9}) {
		t.Fatalf("cursor after redo: %v", b.cur)
	}

	b.MoveTo(Pos{0, 3}, false)
	b.MoveTo(Pos{1, 2}, true)
	b.Insert("A\nB\nC")
	if got := b.String(); got != "helA\nB\nCrld" {
		t.Fatalf("multi-line replace: %q", got)
	}
	b.Undo()
	if got := b.String(); got != "hello, xy\nworld" {
		t.Fatalf("undo multi-line: %q", got)
	}
	if !b.HasSel() || b.cur != (Pos{1, 2}) {
		t.Fatalf("selection not restored: %v %v", b.anchor, b.cur)
	}
}

func TestDirty(t *testing.T) {
	b := NewBuffer("a")
	if b.Dirty() {
		t.Fatal("new buffer is dirty")
	}
	b.Insert("b")
	b.MarkSaved()
	b.Insert("c") // must not merge into the saved edit
	if !b.Dirty() {
		t.Fatal("edit after save is not dirty")
	}
	b.Undo()
	if b.Dirty() {
		t.Fatal("undo back to saved state is dirty")
	}
}

func TestLineOps(t *testing.T) {
	b := NewBuffer("one\ntwo\nthree")
	b.MoveTo(Pos{1, 1}, false)
	b.MoveLines(-1)
	if got := b.String(); got != "two\none\nthree" || b.cur != (Pos{0, 1}) {
		t.Fatalf("move up: %q %v", got, b.cur)
	}
	b.MoveLines(1)
	b.MoveLines(1)
	if got := b.String(); got != "one\nthree\ntwo" {
		t.Fatalf("move down: %q", got)
	}
	b.CopyLines(1)
	if got := b.String(); got != "one\nthree\ntwo\ntwo" || b.cur.Line != 3 {
		t.Fatalf("copy down: %q %v", got, b.cur)
	}
	b.DeleteLines()
	b.DeleteLines()
	if got := b.String(); got != "one\nthree" {
		t.Fatalf("delete lines: %q", got)
	}

	b.MoveTo(Pos{0, 0}, false)
	b.MoveTo(Pos{1, 2}, true)
	b.ToggleComment("//")
	if got := b.String(); got != "// one\n// three" {
		t.Fatalf("comment: %q", got)
	}
	b.ToggleComment("//")
	if got := b.String(); got != "one\nthree" {
		t.Fatalf("uncomment: %q", got)
	}
	b.Indent("    ")
	b.Outdent("    ")
	if got := b.String(); got != "one\nthree" {
		t.Fatalf("indent/outdent: %q", got)
	}
}

func TestFind(t *testing.T) {
	b := NewBuffer("foo bar\nFoo foo")
	hits := []Pos{{0, 3}, {1, 3}, {1, 7}, {0, 3}}
	for i, want := range hits {
		if !b.Find("foo", 1, b.cur) || b.cur != want {
			t.Fatalf("next %d: got %v want %v", i, b.cur, want)
		}
	}
	from, _ := b.Sel()
	if !b.Find("foo", -1, from) || b.cur != (Pos{1, 7}) {
		t.Fatalf("prev: %v", b.cur)
	}
	if !b.Find("Foo", 1, Pos{}) || b.cur != (Pos{1, 3}) {
		t.Fatalf("case-sensitive: %v", b.cur)
	}
	if b.Find("nope", 1, Pos{}) {
		t.Fatal("found a missing string")
	}
}

func TestWordsAndColumns(t *testing.T) {
	b := NewBuffer("\tfoo.bar  baz")
	if got := b.wordRight(Pos{0, 1}); got != (Pos{0, 4}) {
		t.Fatalf("wordRight: %v", got)
	}
	if got := b.wordLeft(Pos{0, 13}); got != (Pos{0, 10}) {
		t.Fatalf("wordLeft: %v", got)
	}
	if got := b.VisCol(Pos{0, 2}); got != 5 {
		t.Fatalf("VisCol: %d", got)
	}
	if got := b.ColAt(0, 5); got != 2 {
		t.Fatalf("ColAt: %d", got)
	}
	from, to := b.wordAt(Pos{0, 6})
	if from.Col != 5 || to.Col != 8 {
		t.Fatalf("wordAt: %v %v", from, to)
	}
}
