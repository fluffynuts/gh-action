// Package prompt asks the user questions on the terminal.
package prompt

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// Checklist draws labels as a checkbox list on out and reads keys from in,
// which must be a terminal in raw mode (see RunChecklist). checked is the
// initial state. Up/Down (or k/j) move, space toggles, enter accepts and
// returns the checked indices, q or Ctrl-C cancels (ok is false).
func Checklist(in io.Reader, out io.Writer, labels []string, checked []bool) (selected []int, ok bool) {
	if len(labels) == 0 {
		return nil, false
	}
	marks := make([]bool, len(labels))
	copy(marks, checked)
	keys := bufio.NewReader(in)
	cursor := 0
	drawn := 0
	draw := func() {
		if drawn > 0 {
			fmt.Fprintf(out, "\x1b[%dA", drawn)
		}
		lines := checklistLines(labels, marks, cursor)
		for _, l := range lines {
			fmt.Fprintf(out, "\r\x1b[2K%s\r\n", l)
		}
		drawn = len(lines)
	}
	clear := func() {
		if drawn > 0 {
			fmt.Fprintf(out, "\x1b[%dA\r\x1b[J", drawn)
			drawn = 0
		}
	}
	draw()
	for {
		b, err := keys.ReadByte()
		if err != nil {
			clear()
			return nil, false
		}
		switch b {
		case 3, 'q', 'Q':
			clear()
			return nil, false
		case '\r', '\n':
			clear()
			for i, m := range marks {
				if m {
					selected = append(selected, i)
				}
			}
			return selected, true
		case ' ':
			marks[cursor] = !marks[cursor]
		case 'k':
			cursor = max(cursor-1, 0)
		case 'j':
			cursor = min(cursor+1, len(labels)-1)
		case 0x1b:
			next, err := keys.ReadByte()
			if err != nil {
				continue
			}
			if next != '[' {
				keys.UnreadByte()
				continue
			}
			arrow, err := keys.ReadByte()
			if err != nil {
				continue
			}
			switch arrow {
			case 'A':
				cursor = max(cursor-1, 0)
			case 'B':
				cursor = min(cursor+1, len(labels)-1)
			}
		default:
			continue
		}
		draw()
	}
}

// windowRows is how many items a long list shows at once, so that the
// frame always fits on screen and a redraw can move back up over it.
const windowRows = 10

func checklistLines(labels []string, marks []bool, cursor int) []string {
	top, bottom := 0, len(labels)
	position := ""
	if len(labels) > windowRows {
		top = min(max(cursor-windowRows/2, 0), len(labels)-windowRows)
		bottom = top + windowRows
		position = fmt.Sprintf(" [%d-%d of %d]", top+1, bottom, len(labels))
	}
	lines := make([]string, 0, windowRows+1)
	for i := top; i < bottom; i++ {
		box := "[ ] "
		if marks[i] {
			box = "[x] "
		}
		if i == cursor {
			lines = append(lines, "\x1b[36m❯ "+box+labels[i]+"\x1b[0m")
		} else {
			lines = append(lines, "  "+box+labels[i])
		}
	}
	return append(lines, "\x1b[2m(↑/↓ move, space toggle, enter upgrade checked, q quit)"+position+"\x1b[0m")
}

// IsInteractive reports whether both stdin and stdout are terminals.
func IsInteractive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// RunChecklist puts the terminal in raw mode and runs Checklist on it.
func RunChecklist(labels []string, checked []bool) (selected []int, ok bool, err error) {
	enableVT(os.Stdout)
	state, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return nil, false, err
	}
	defer term.Restore(int(os.Stdin.Fd()), state)
	selected, ok = Checklist(os.Stdin, os.Stdout, labels, checked)
	return selected, ok, nil
}

// Confirm asks a yes/no question on a line, for when there is no terminal to
// draw a checklist on. Enter alone is the default, yes. A closed input is no.
func Confirm(in io.Reader, out io.Writer, question string) bool {
	fmt.Fprintf(out, "%s [Y/n] ", question)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(out)
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true
	}
	return false
}

// EnableColor lets the Windows console act on ANSI colour codes; elsewhere it does nothing.
func EnableColor(f *os.File) { enableVT(f) }

// IsTerminal reports whether f is a terminal.
func IsTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }
