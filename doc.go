package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

const (
	maxFileSize      = 32 << 20
	maxHighlightSize = 512 << 10
)

// span is a run of n runes sharing one token type.
type span struct {
	n  int
	tt chroma.TokenType
}

// Doc is an open file: a buffer plus where it lives and how it is shown.
type Doc struct {
	*Buffer
	path      string // "" for an untitled file
	crlf      bool
	indent    string // one indent level: "\t" or spaces
	lexer     chroma.Lexer
	top, left int // scroll offsets

	spans     [][]span // highlight cache, one slice per line
	spansVer  int
	spansFull bool
}

func NewDoc(path string) *Doc {
	d := &Doc{Buffer: NewBuffer(""), path: path, indent: "    ", spansVer: -1}
	d.setLexer()
	return d
}

// OpenDoc loads path. A path that does not exist yet opens as an empty doc.
func OpenDoc(path string) (*Doc, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return NewDoc(path), nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("%s is too large to open", filepath.Base(path))
	}
	if bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 || !utf8.Valid(data) {
		return nil, fmt.Errorf("%s is not a UTF-8 text file", filepath.Base(path))
	}
	text := string(data)
	d := NewDoc(path)
	if strings.Contains(text, "\r\n") {
		d.crlf = true
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	d.Buffer = NewBuffer(text)
	d.indent = detectIndent(d.lines, d.indent)
	if filepath.Ext(path) == ".go" || filepath.Base(path) == "Makefile" {
		d.indent = "\t"
	}
	d.setLexer()
	return d, nil
}

func detectIndent(lines [][]rune, def string) string {
	for _, l := range lines[:min(len(lines), 2000)] {
		if len(l) == 0 {
			continue
		}
		if l[0] == '\t' {
			return "\t"
		}
		if n := leadingWS(l); n >= 2 && n < len(l) && l[n] != '*' {
			return strings.Repeat(" ", min(n, 8))
		}
	}
	return def
}

func (d *Doc) Save() error {
	text := d.String()
	if d.crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(d.path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(d.path, []byte(text), mode); err != nil {
		return err
	}
	d.MarkSaved()
	return nil
}

func (d *Doc) Name() string {
	if d.path == "" {
		return "Untitled"
	}
	return filepath.Base(d.path)
}

func (d *Doc) setLexer() {
	d.lexer, d.spansVer = nil, -1
	if l := lexers.Match(d.Name()); l != nil {
		d.lexer = chroma.Coalesce(l)
	}
}

func (d *Doc) Language() string {
	if d.lexer == nil {
		return "Plain Text"
	}
	return d.lexer.Config().Name
}

// Spans returns the highlight spans for line, re-lexing the file if it has
// changed since the last call.
func (d *Doc) Spans(line int) []span {
	if d.spansVer != d.version {
		d.spansVer = d.version
		d.spans = d.highlight()
	}
	if line < len(d.spans) {
		return d.spans[line]
	}
	return nil
}

func (d *Doc) highlight() [][]span {
	if d.lexer == nil {
		return nil
	}
	text := d.String()
	if len(text) > maxHighlightSize {
		return nil
	}
	it, err := d.lexer.Tokenise(nil, text)
	if err != nil {
		return nil
	}
	out := make([][]span, 1, len(d.lines))
	for tok := it(); tok != chroma.EOF; tok = it() {
		for i, part := range strings.Split(tok.Value, "\n") {
			if i > 0 {
				out = append(out, nil)
			}
			if n := utf8.RuneCountInString(part); n > 0 {
				out[len(out)-1] = append(out[len(out)-1], span{n, tok.Type})
			}
		}
	}
	return out
}

var commentPrefixes = map[string]string{
	".py": "#", ".sh": "#", ".bash": "#", ".zsh": "#", ".fish": "#", ".rb": "#",
	".yaml": "#", ".yml": "#", ".toml": "#", ".conf": "#", ".ini": ";", ".pl": "#",
	".r": "#", ".nix": "#", ".tf": "#", ".mk": "#", ".dockerfile": "#", ".ex": "#",
	".lua": "--", ".sql": "--", ".hs": "--", ".elm": "--", ".ada": "--",
	".vim": "\"", ".el": ";;", ".lisp": ";;", ".clj": ";;", ".scm": ";;",
	".tex": "%", ".erl": "%", ".m": "%",
}

func (d *Doc) CommentPrefix() string {
	switch d.Name() {
	case "Makefile", "Dockerfile", ".gitignore", ".env", "PKGBUILD":
		return "#"
	}
	if p, ok := commentPrefixes[strings.ToLower(filepath.Ext(d.path))]; ok {
		return p
	}
	return "//"
}
