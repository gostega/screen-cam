package edit

import "github.com/gostega/screen-cam/internal/config"

// X keysyms with no character of their own.
const (
	symBackspace = 0xff08
	symReturn    = 0xff0d
	symEscape    = 0xff1b
	symKPEnter   = 0xff8d
	symDelete    = 0xffff
)

// Key is a key press: its keysym, the character it types if any, and the
// modifiers held, as config.Ctrl and so on. On a layout that isn't Latin, Sym
// is the key's Latin letter, so that the tool keys still work.
type Key struct {
	Sym  uint32
	Rune rune
	Mods uint16
}

// letters choose a tool.
var letters = map[rune]Command{
	'v': ToolSelect, 'a': ToolArrow, 'b': ToolBox, 'c': ToolCircle, 't': ToolText,
	'n': ToolNumber, 'p': ToolPixelate, 'h': ToolHighlight,
}

// Key handles a key press: typing while text is being added, a command
// otherwise.
func (e *Editor) Key(k Key) {
	lower := k.Rune
	if (lower == 0 || lower > 0x7e) && k.Sym >= 'a' && k.Sym <= 'z' {
		lower = rune(k.Sym)
	}
	if lower >= 'A' && lower <= 'Z' {
		lower += 'a' - 'A'
	}
	if k.Mods&config.Ctrl != 0 {
		if k.Mods&(config.Alt|config.Super) != 0 {
			return // Ctrl+Alt+… are shortcuts, not ours
		}
		switch lower {
		case 'c':
			e.Do(Copy)
		case 's':
			if k.Mods&config.Shift != 0 {
				e.Do(SaveAs)
			} else {
				e.Do(Save)
			}
		case 'z':
			if k.Mods&config.Shift != 0 {
				e.Do(Redo)
			} else {
				e.Do(Undo)
			}
		case 'y':
			e.Do(Redo)
		case 'o':
			e.Do(Open)
		case 'v':
			e.Do(OpenClipboard)
		case '=', '+':
			e.Do(ZoomIn)
		case '-':
			e.Do(ZoomOut)
		case '0':
			e.Do(ZoomActual)
		case '9':
			e.Do(ZoomFit)
		}
		return
	}
	if k.Mods&(config.Alt|config.Super) != 0 {
		return
	}
	if t := e.typing; t != nil {
		switch {
		case k.Sym == symReturn || k.Sym == symKPEnter:
			e.endTyping(true)
		case k.Sym == symEscape:
			e.endTyping(false)
		case k.Sym == symBackspace:
			if n := len(t.text); n > 0 {
				t.text = t.text[:n-1]
			}
		case k.Rune >= ' ' && len(t.text) < 200:
			t.text = append(t.text, k.Rune)
		}
		return
	}
	switch k.Sym {
	case symReturn, symKPEnter:
		e.Do(CopyClose)
	case symEscape:
		e.Do(Close)
	case symDelete, symBackspace:
		e.Do(Delete)
	default:
		e.Do(letters[lower])
	}
}

// keysymRune is the character a keysym types, or 0.
func keysymRune(sym uint32) rune {
	switch {
	case sym >= 0x20 && sym <= 0x7e, sym >= 0xa0 && sym <= 0xff:
		return rune(sym) // Latin-1 keysyms are the characters themselves
	case sym&0xff000000 == 0x01000000:
		return rune(sym & 0xffffff) // Unicode keysyms
	case sym >= 0xffaa && sym <= 0xffaf: // keypad * + , - . /
		return rune(sym - 0xff80)
	case sym >= 0xffb0 && sym <= 0xffb9: // keypad digits
		return rune(sym - 0xff80)
	case sym == 0x20ac:
		return '€'
	}
	return 0
}

// keyboard is the server's keyboard mapping.
type keyboard struct {
	min  byte
	per  int
	syms []uint32
}

const (
	stateCaps = 1 << 1
	stateNum  = 1 << 4 // Mod2
	stateAlt3 = 1 << 7 // Mod5: AltGr
)

// key is what pressing a key code does with state held. The mapping has two
// columns for each of two layouts, then two for AltGr.
func (kb keyboard) key(code byte, state uint16) Key {
	row := int(code-kb.min) * kb.per
	at := func(i int) uint32 {
		if i >= kb.per || row < 0 || row+i >= len(kb.syms) {
			return 0
		}
		return kb.syms[row+i]
	}
	shift := 0
	if state&config.Shift != 0 {
		shift = 1
	}
	col := 0
	if state>>13&3 == 1 && at(2) != 0 {
		col = 2
	}
	if state&stateAlt3 != 0 && at(4) != 0 {
		col = 4
	}
	if n := at(1); n >= 0xffaa && n <= 0xffb9 && state&stateNum != 0 {
		shift ^= 1 // the keypad types digits
	}
	sym := at(col + shift)
	if sym == 0 {
		sym = at(col)
	}
	r := keysymRune(sym)
	if state&stateCaps != 0 && shift == 0 && (r >= 'a' && r <= 'z' || r >= 0xe0 && r <= 0xfe && r != 0xf7) {
		r -= 'a' - 'A'
	}
	if first := at(0); (r == 0 || r > 0x7e) && first >= 'a' && first <= 'z' {
		sym = first
	}
	return Key{Sym: sym, Rune: r, Mods: state & (config.Shift | config.Ctrl | config.Alt | config.Super)}
}
