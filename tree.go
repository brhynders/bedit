package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type node struct {
	name, path string
	dir, open  bool
	depth      int
	children   []*node
}

// Tree is the file explorer: a lazily loaded directory tree flattened into
// the rows currently visible.
type Tree struct {
	root     string
	nodes    []*node // top-level entries
	rows     []*node // visible rows, in display order
	sel, top int
}

func NewTree(root string) *Tree {
	t := &Tree{root: root}
	t.nodes = readDir(root, 0)
	t.flatten()
	return t
}

func readDir(dir string, depth int) []*node {
	entries, _ := os.ReadDir(dir)
	var out []*node
	for _, e := range entries {
		if e.Name() == ".git" {
			continue
		}
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				isDir = st.IsDir()
			}
		}
		out = append(out, &node{name: e.Name(), path: filepath.Join(dir, e.Name()), dir: isDir, depth: depth})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].dir != out[j].dir {
			return out[i].dir
		}
		return strings.ToLower(out[i].name) < strings.ToLower(out[j].name)
	})
	return out
}

func (t *Tree) flatten() {
	t.rows = t.rows[:0]
	var walk func([]*node)
	walk = func(ns []*node) {
		for _, n := range ns {
			t.rows = append(t.rows, n)
			if n.open {
				walk(n.children)
			}
		}
	}
	walk(t.nodes)
	t.sel = max(0, min(t.sel, len(t.rows)-1))
}

func (t *Tree) Selected() *node {
	if t.sel < len(t.rows) {
		return t.rows[t.sel]
	}
	return nil
}

func (t *Tree) Toggle(n *node) {
	n.open = !n.open
	if n.open {
		n.children = readDir(n.path, n.depth+1)
	}
	t.flatten()
}

func (t *Tree) Move(delta int) {
	t.sel = max(0, min(t.sel+delta, len(t.rows)-1))
}

// Parent moves the selection to the directory containing the selected row.
func (t *Tree) Parent() {
	n := t.Selected()
	if n == nil {
		return
	}
	for i := t.sel - 1; i >= 0; i-- {
		if t.rows[i].depth < n.depth {
			t.sel = i
			return
		}
	}
}

// Reload re-reads the tree from disk, keeping open directories open.
func (t *Tree) Reload() {
	open := map[string]bool{}
	for _, n := range t.rows {
		if n.dir && n.open {
			open[n.path] = true
		}
	}
	var load func(dir string, depth int) []*node
	load = func(dir string, depth int) []*node {
		ns := readDir(dir, depth)
		for _, n := range ns {
			if n.dir && open[n.path] {
				n.open = true
				n.children = load(n.path, depth+1)
			}
		}
		return ns
	}
	t.nodes = load(t.root, 0)
	t.flatten()
}

// Reveal opens the directories leading to path and selects it.
func (t *Tree) Reveal(path string) {
	rel, err := filepath.Rel(t.root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	ns := t.nodes
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		var found *node
		for _, n := range ns {
			if n.name == part {
				found = n
				break
			}
		}
		if found == nil {
			break
		}
		if i < len(parts)-1 && found.dir {
			if !found.open {
				found.open = true
				found.children = readDir(found.path, found.depth+1)
			}
			ns = found.children
		}
	}
	t.flatten()
	for i, n := range t.rows {
		if n.path == path {
			t.sel = i
		}
	}
}

// listFiles returns every file under root, relative to it, for quick open.
func listFiles(root string) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "target", "vendor", ".venv", "__pycache__":
				return filepath.SkipDir
			}
			return nil
		}
		if rel, err := filepath.Rel(root, p); err == nil {
			out = append(out, rel)
		}
		if len(out) >= 50000 {
			return filepath.SkipAll
		}
		return nil
	})
	return out
}

// fuzzyScore reports whether query is a subsequence of path and how good the
// match is (higher is better).
func fuzzyScore(query, path string) (int, bool) {
	q, p := []rune(strings.ToLower(query)), []rune(strings.ToLower(path))
	base := strings.LastIndexByte(path, filepath.Separator) + 1
	score, qi, prev := 0, 0, -2
	for i := 0; i < len(p) && qi < len(q); i++ {
		if p[i] != q[qi] {
			continue
		}
		score++
		if i == prev+1 {
			score += 4
		}
		if i >= base {
			score += 2
		}
		if i == base || (i > 0 && strings.ContainsRune("/_-. ", p[i-1])) {
			score += 3
		}
		prev = i
		qi++
	}
	return score*4 - len(p)/8, qi == len(q)
}

func fuzzyFilter(query string, files []string, limit int) []string {
	type hit struct {
		path  string
		score int
	}
	var hits []hit
	for _, f := range files {
		if s, ok := fuzzyScore(query, f); ok {
			hits = append(hits, hit{f, s})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]string, 0, limit)
	for _, h := range hits[:min(len(hits), limit)] {
		out = append(out, h.path)
	}
	return out
}
