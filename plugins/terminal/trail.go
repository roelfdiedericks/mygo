package terminal

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/terminal/internal/vt"
	"github.com/egoist/mygo/ui"
)

// trailTime is how long the cursor's trail takes to catch up with it.
const trailTime = 150 * time.Millisecond

// trail is the cursor's trail (Options.CursorTrail): a shape from where
// the cursor jumped from to where it is, its tail following it there and
// fading.
type trail struct {
	// on tells that the cursor may leave a trail: the option is on and
	// the view has the focus.
	on bool
	// from is the cell the tail started from, at at, and to the cell the
	// cursor jumped to; now is the frame's time. at is zero while there
	// is no trail.
	from, to [2]float32
	at, now  time.Time
	// path, corners and hull are the drawing's, kept for the next.
	path    ui.Path
	corners [8][2]float32
	hull    [][2]float32
}

// progress is how far the tail has come, from 0 to 1.
func (tr *trail) progress() float32 {
	return min(float32(tr.now.Sub(tr.at))/float32(trailTime), 1)
}

// tail is where the tail is now, between from and to, fast at first and
// slowing as it reaches the cursor.
func (tr *trail) tail(to [2]float32) [2]float32 {
	e := 1 - tr.progress()
	e = 1 - e*e*e
	return [2]float32{tr.from[0] + (to[0]-tr.from[0])*e, tr.from[1] + (to[1]-tr.from[1])*e}
}

// trailFrame keeps the frames coming while the trail runs; on tells that
// the cursor may leave one.
func (v *view) trailFrame(c *ui.Context, on bool) {
	tr := &v.trail
	tr.now = c.Now()
	// The option is the user's own choice, as Kitty's cursor_trail is:
	// the desktop asking for less motion, as Windows does with its
	// animation effects off, leaves it on.
	tr.on = on
	if !tr.on || tr.at.IsZero() {
		tr.at = time.Time{}
		return
	}
	if tr.progress() >= 1 {
		tr.at = time.Time{}
		return
	}
	c.AnimationFrame()
}

// trailMoved starts a trail when the paint finds that the cursor jumped
// from prev: to another row, or by more than a column. A trail running
// starts again from where its tail is.
func (v *view) trailMoved(prev vt.Cursor) {
	tr := &v.trail
	cu := v.cursor
	if !tr.on || !prev.InView || !cu.InView || !prev.Visible || !cu.Visible {
		tr.at = time.Time{}
		return
	}
	dx, dy := cu.X-prev.X, cu.Y-prev.Y
	if dy == 0 && dx >= -1 && dx <= 1 {
		return
	}
	from := [2]float32{float32(prev.X), float32(prev.Y)}
	if !tr.at.IsZero() {
		from = tr.tail(tr.to)
	}
	tr.from, tr.to, tr.at = from, [2]float32{float32(cu.X), float32(cu.Y)}, tr.now
	// The next frame's build keeps the frames coming.
	v.services.Invalidate()
}

// drawTrail draws the trail: the shape that holds the cursor's shape where
// the tail is and where the cursor is, in the cursor's color, clear at
// the tail and fading as it catches up.
func (v *view) drawTrail(p *ui.Painter, ox, oy, cw, ch float32) {
	tr := &v.trail
	cu := v.cursor
	if tr.at.IsZero() || !cu.InView || !cu.Visible {
		return
	}
	x := cu.X
	if cu.WideTail && x > 0 {
		x--
	}
	head := [2]float32{float32(x), float32(cu.Y)}
	tail := tr.tail(head)
	cell := func(at [2]float32) ui.Rect {
		return v.cursorShape(cu.Style, ui.Rect{X: ox + at[0]*cw, Y: oy + at[1]*ch, W: cw, H: ch})
	}
	a, b := cell(tail), cell(head)
	if a == b {
		return
	}
	tr.corners = [8][2]float32{
		{a.X, a.Y}, {a.X + a.W, a.Y}, {a.X + a.W, a.Y + a.H}, {a.X, a.Y + a.H},
		{b.X, b.Y}, {b.X + b.W, b.Y}, {b.X + b.W, b.Y + b.H}, {b.X, b.Y + b.H},
	}
	tr.hull = convexHull(tr.corners[:], tr.hull)
	hull := tr.hull
	path := tr.path.Reset().MoveTo(hull[0][0], hull[0][1])
	for _, pt := range hull[1:] {
		path.LineTo(pt[0], pt[1])
	}
	path.Close()
	c, _ := v.cursorColors()
	// The gradient runs from the tail to the cursor: its angle is
	// clockwise from upwards.
	dx, dy := b.X-a.X, b.Y-a.Y
	angle := float32(math.Atan2(float64(dx), float64(-dy)) * 180 / math.Pi)
	p.FillPathGradient(path, ui.LinearGradient{From: c.Alpha(0), To: c.Alpha(0.5 * (1 - tr.progress())), Angle: angle})
}

// convexHull returns the convex hull of points in hull's storage,
// counterclockwise from the leftmost (Andrew's monotone chain); it sorts
// points.
func convexHull(points, hull [][2]float32) [][2]float32 {
	slices.SortFunc(points, func(p, q [2]float32) int {
		if c := cmp.Compare(p[0], q[0]); c != 0 {
			return c
		}
		return cmp.Compare(p[1], q[1])
	})
	cross := func(o, a, b [2]float32) float32 {
		return (a[0]-o[0])*(b[1]-o[1]) - (a[1]-o[1])*(b[0]-o[0])
	}
	hull = hull[:0]
	for _, pt := range points {
		for len(hull) >= 2 && cross(hull[len(hull)-2], hull[len(hull)-1], pt) <= 0 {
			hull = hull[:len(hull)-1]
		}
		hull = append(hull, pt)
	}
	lower := len(hull) + 1
	for i := len(points) - 2; i >= 0; i-- {
		pt := points[i]
		for len(hull) >= lower && cross(hull[len(hull)-2], hull[len(hull)-1], pt) <= 0 {
			hull = hull[:len(hull)-1]
		}
		hull = append(hull, pt)
	}
	return hull[:len(hull)-1]
}
