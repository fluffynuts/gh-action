package prompt

import (
	"bytes"
	"reflect"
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
