// bedit is a small terminal text editor with a file tree, syntax
// highlighting and VS Code style key bindings.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v3"
)

func main() {
	themeName := flag.String("theme", "", "chroma style name (default: github-dark, or github on a light terminal)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: bedit [-theme name] [file or directory]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(flag.Arg(0), *themeName); err != nil {
		fmt.Fprintln(os.Stderr, "bedit:", err)
		os.Exit(1)
	}
}

func run(arg, themeName string) error {
	root, file := ".", ""
	if st, err := os.Stat(arg); err == nil && st.IsDir() {
		root = arg
	} else {
		file = arg
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	var doc *Doc
	if file != "" {
		if doc, err = OpenDoc(file); err != nil {
			return err
		}
	}

	scr, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err := scr.Init(); err != nil {
		return err
	}
	defer scr.Fini()
	scr.EnableMouse(tcell.MouseDragEvents)
	scr.EnablePaste()
	scr.SetCursorStyle(tcell.CursorStyleSteadyBar)

	m := newModel(scr, root, themeName, darkTerminal())
	m.focus = focusTree
	if doc != nil {
		m.open(file)
		m.tree.Reveal(m.doc().path)
	}
	for !m.quit {
		m.draw()
		m.handle(<-scr.EventQ())
	}
	return nil
}

// darkTerminal guesses the terminal background from COLORFGBG ("fg;bg"),
// which some terminals set. Without it, dark is assumed.
func darkTerminal() bool {
	parts := strings.Split(os.Getenv("COLORFGBG"), ";")
	bg := parts[len(parts)-1]
	return bg != "7" && bg != "15"
}
