package prompt

import (
	"bytes"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func run(keys string, checked []bool) ([]int, bool) {
	var out bytes.Buffer
	return Checklist(strings.NewReader(keys), &out, []string{"a", "b", "c"}, checked)
}

func TestEnterAcceptsEverythingPreChecked(t *testing.T) {
	got, ok := run("\r", []bool{true, true, true})
	if !ok || !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Fatalf("got %v %v", got, ok)
	}
}

func TestSpaceTogglesItemUnderCursor(t *testing.T) {
	got, ok := run("\x1b[B \r", []bool{true, true, true})
	if !ok || !reflect.DeepEqual(got, []int{0, 2}) {
		t.Fatalf("got %v %v", got, ok)
	}
	got, ok = run("j j \r", []bool{true, true, true})
	if !ok || !reflect.DeepEqual(got, []int{0}) {
		t.Fatalf("got %v %v", got, ok)
	}
}

func TestCursorStopsAtEnds(t *testing.T) {
	got, _ := run("kk \r", []bool{true, true, true})
	if !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("got %v", got)
	}
	got, _ = run("jjjj \r", []bool{true, true, true})
	if !reflect.DeepEqual(got, []int{0, 1}) {
		t.Fatalf("got %v", got)
	}
}

func TestQuitAndClosedInputCancel(t *testing.T) {
	if _, ok := run("q", []bool{true}); ok {
		t.Error("q should cancel")
	}
	if _, ok := run("\x03", []bool{true}); ok {
		t.Error("ctrl-c should cancel")
	}
	if _, ok := run("", []bool{true}); ok {
		t.Error("eof should cancel")
	}
}

func TestInitialStateIsHonoured(t *testing.T) {
	got, _ := run("\r", []bool{false, true, false})
	if !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("got %v", got)
	}
}

func TestConfirm(t *testing.T) {
	for in, want := range map[string]bool{"\n": true, "y\n": true, "YES\n": true, "n\n": false, "no\n": false, "": false, "maybe\n": false} {
		if got := Confirm(strings.NewReader(in), &bytes.Buffer{}, "Upgrade all?"); got != want {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
	}
}

func numbered(n int) []string {
	labels := make([]string, n)
	for i := range labels {
		labels[i] = fmt.Sprintf("item-%02d", i)
	}
	return labels
}

func allChecked(n int) []bool {
	marks := make([]bool, n)
	for i := range marks {
		marks[i] = true
	}
	return marks
}

func shown(lines []string, label string) bool {
	for _, l := range lines {
		if strings.Contains(l, label) {
			return true
		}
	}
	return false
}

func TestShortListsAreNotWindowed(t *testing.T) {
	lines := checklistLines(numbered(10), allChecked(10), 9)
	if len(lines) != 11 || !shown(lines, "item-00") || !shown(lines, "item-09") {
		t.Fatalf("got %d lines: %q", len(lines), lines)
	}
}

func TestLongListsShowTenItemsAndFollowTheCursor(t *testing.T) {
	labels, marks := numbered(25), allChecked(25)
	for cursor := 0; cursor < 25; cursor++ {
		lines := checklistLines(labels, marks, cursor)
		if len(lines) != 11 {
			t.Fatalf("cursor %d: frame is %d lines, want 10 items and the hint, whatever the cursor", cursor, len(lines))
		}
		if !shown(lines, fmt.Sprintf("item-%02d", cursor)) {
			t.Fatalf("cursor %d is not on screen: %q", cursor, lines)
		}
	}
	top := checklistLines(labels, marks, 0)
	if !shown(top, "item-09") || shown(top, "item-10") {
		t.Fatalf("top of the list: %q", top)
	}
	bottom := checklistLines(labels, marks, 24)
	if !shown(bottom, "item-24") || !shown(bottom, "item-15") || shown(bottom, "item-14") {
		t.Fatalf("bottom of the list: %q", bottom)
	}
	if !shown(top, "25") {
		t.Errorf("the hint should say how many there are: %q", top)
	}
}

func TestWindowedListStillTogglesTheItemUnderTheCursor(t *testing.T) {
	var out bytes.Buffer
	keys := strings.Repeat("j", 17) + " \r"
	got, ok := Checklist(strings.NewReader(keys), &out, numbered(25), allChecked(25))
	if !ok || len(got) != 24 {
		t.Fatalf("got %v %v", got, ok)
	}
	for _, i := range got {
		if i == 17 {
			t.Fatal("item 17 should have been unchecked")
		}
	}
}

func TestEveryRedrawOfALongListIsTheSameHeight(t *testing.T) {
	var out bytes.Buffer
	Checklist(strings.NewReader(strings.Repeat("j", 15)+"\r"), &out, numbered(40), allChecked(40))
	// Each redraw first moves up by the height of the last frame; they must all be 11.
	for _, move := range regexp.MustCompile(`\x1b\[(\d+)A`).FindAllStringSubmatch(out.String(), -1) {
		if move[1] != "11" {
			t.Fatalf("redraw moved up %s lines, want 11", move[1])
		}
	}
}

func TestAnEscapeThatIsNotAnArrowDoesNotSwallowTheNextKey(t *testing.T) {
	got, ok := run("\x1b \r", []bool{true, true, true})
	if !ok || !reflect.DeepEqual(got, []int{1, 2}) {
		t.Fatalf("space after a bare Esc should still toggle: got %v %v", got, ok)
	}
	got, ok = run("\x1bj \r", []bool{true, true, true})
	if !ok || !reflect.DeepEqual(got, []int{0, 2}) {
		t.Fatalf("j after a bare Esc should still move: got %v %v", got, ok)
	}
}

func TestTheHintFitsAnEightyColumnTerminal(t *testing.T) {
	lines := checklistLines(numbered(200), allChecked(200), 100)
	hint := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(lines[len(lines)-1], "")
	if n := len([]rune(hint)); n > 80 {
		t.Fatalf("the hint is %d columns wide and would wrap, breaking the redraw: %q", n, hint)
	}
}
