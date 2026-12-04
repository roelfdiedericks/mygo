package terminal

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func trailTerm(t *testing.T, on, focus bool) (*Terminal, *ui.Tester) {
	t.Helper()
	loadLib(t)
	term, err := New(Options{Conn: newPipe(), Theme: LightTheme(), CursorTrail: on})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	tt := ui.NewTester(func(c *ui.Context) {
		e := View(c, term).Fill()
		if focus {
			e.AutoFocus()
		}
	}, 400, 200)
	tt.Frame()
	term.Feed([]byte("\x1b[1;3H"))
	tt.Frame()
	return term, tt
}

// A jump of the cursor leaves a trail between where it was and where it
// went, which is gone once it caught up, whether or not the desktop asks
// for less motion: the option is the user's choice. Moving one column, as
// typing does, leaves none.
func TestCursorTrail(t *testing.T) {
	for _, still := range []bool{false, true} {
		term, tt := trailTerm(t, true, true)
		if still {
			tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
			tt.Frame()
		}
		bg := LightTheme().Background
		term.Feed([]byte("\x1b[5;31H")) // from column 2 of row 0 to 30 of row 4
		tt.Frame()
		if c := pixel(tt, term, 16, 2); c == bg {
			t.Fatalf("less motion %v: no trail between the cursor's cells after a jump", still)
		}
		tt.Advance(300 * time.Millisecond)
		if c := pixel(tt, term, 16, 2); c != bg {
			t.Errorf("less motion %v: the trail is still there once it caught up: %v", still, c)
		}
		term.Feed([]byte("\x1b[C")) // one column right
		tt.Frame()
		if c := pixel(tt, term, 30, 4); c != bg {
			t.Errorf("less motion %v: a move of one column left a trail at the cell it left: %v", still, c)
		}
	}
}

// The cursor leaves no trail with the option off, or in a view without
// the focus.
func TestCursorTrailOff(t *testing.T) {
	for _, c := range []struct {
		name      string
		on, focus bool
	}{
		{"off", false, true},
		{"unfocused", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			term, tt := trailTerm(t, c.on, c.focus)
			term.Feed([]byte("\x1b[5;31H"))
			tt.Frame()
			if got := pixel(tt, term, 16, 2); got != LightTheme().Background {
				t.Errorf("a trail shows: %v", got)
			}
		})
	}
}
