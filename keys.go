package main

import (
	"strings"

	"github.com/gdamore/tcell/v3"
)

// key is a key press reduced to what the editor matches on.
type key struct {
	name             string // full chord, e.g. "ctrl+shift+k", "shift+left", "a"
	base             string // the key without modifiers, e.g. "k", "left"
	shift, ctrl, alt bool
	text             string // what the key types, if it types anything
}

var keyNames = map[tcell.Key]string{
	tcell.KeyEnter: "enter", tcell.KeyTab: "tab", tcell.KeyBackspace: "backspace",
	tcell.KeyEsc: "esc", tcell.KeyDelete: "delete",
	tcell.KeyUp: "up", tcell.KeyDown: "down", tcell.KeyLeft: "left", tcell.KeyRight: "right",
	tcell.KeyHome: "home", tcell.KeyEnd: "end", tcell.KeyPgUp: "pgup", tcell.KeyPgDn: "pgdown",
	tcell.KeyF2: "f2", tcell.KeyF3: "f3", tcell.KeyF5: "f5", tcell.KeyF6: "f6",
}

// toKey normalizes a tcell key event. Terminals with and without the kitty
// keyboard protocol report control keys differently; both end up the same here.
func toKey(ev *tcell.EventKey) key {
	mod := ev.Modifiers()
	k := key{shift: mod&tcell.ModShift != 0, ctrl: mod&tcell.ModCtrl != 0, alt: mod&tcell.ModAlt != 0}
	switch c := ev.Key(); {
	case c == tcell.KeyRune:
		k.base = ev.Str()
		if k.ctrl || k.alt {
			k.base = strings.ToLower(k.base)
		} else {
			k.text, k.shift = k.base, false // shift is already part of the text
		}
		if k.base == " " {
			k.base = "space"
		}
	case c >= tcell.KeyCtrlA && c <= tcell.KeyCtrlZ:
		k.base, k.ctrl = string(rune('a'+c-tcell.KeyCtrlA)), true
	case c == tcell.Key(0x1f): // what ctrl+/ sends without the kitty protocol
		k.base, k.ctrl = "/", true
	case c == tcell.KeyBacktab:
		k.base, k.shift = "tab", true
	default:
		k.base = keyNames[c]
	}
	if k.base == "" {
		return k
	}
	if k.ctrl {
		k.name += "ctrl+"
	}
	if k.alt {
		k.name += "alt+"
	}
	if k.shift {
		k.name += "shift+"
	}
	k.name += k.base
	return k
}
