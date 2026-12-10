package terminal

import (
	"iter"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/internal/l10n"
	"github.com/egoist/mygo/plugins/terminal/internal/vt"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// View shows the terminal in a window of native UI, and takes its keyboard
// input once it has the focus, which a click gives it. Size it like any
// element, as with Fill or Grow; its size sets the terminal's, in cells of
// the font. A terminal shows in one view at a time.
//
// A key goes, in order, to a shortcut of the window or an element around
// the view (and on macOS to the menus' key equivalents), to
// Options.OnKey, to the terminal's keybinds (Options.Keybinds, over
// DefaultKeybinds: Command+C and Command+V copy and paste on macOS, as do
// Control+Shift+C and Control+Shift+V elsewhere), and to the program.
// Other Command keys on macOS never reach the program, and go to the
// app's shortcuts. The Edit menu's roles copy, paste and select all too.
// The wheel scrolls the scrollback unless the program takes the mouse,
// and zooms with Control held (Command on macOS; Options.OnZoom). A
// sideways wheel goes to a program that takes the mouse, and otherwise
// on to the handlers and scroll containers around the view, as the
// terminal has nothing to scroll sideways. Hold
// Shift to select while a program takes the mouse, and Command (Control
// elsewhere) to underline a link and open it on click: a hyperlink (OSC 8),
// a URL printed as text, or a file path with Options.OpenLink. Alt+click
// (Option+click on macOS) on the input of a shell's prompt moves the
// shell's cursor there, when the shell marks its prompt (OSC 133).
func View(c *ui.Context, t *Terminal) ui.Element {
	v := t.viewOf(c)
	// A terminal's grid is left to right in a right-to-left interface too.
	e := ui.Box(c).Direction(ui.LeftToRight).Focusable().FocusRing(false).Clip().Label("Terminal")
	v.build(c, e)
	cursor := v.pointerAt
	if v.hover.on() {
		cursor = ui.CursorPointer
	}
	e.Cursor(cursor)
	e.HandleInput(v.input)
	e.TextCaret(v.caret())
	e.Draw(v.paint)
	e.ContextMenu(v.menu)
	return e
}

// pointerShape is the pointer over the grid, as Ghostty shows it: the
// shape the program asked for (OSC 22), the I-beam until it asks; the
// arrow once it takes the mouse, and the I-beam again once it leaves it,
// until it asks for another; and the I-beam while Shift is held over a
// program that takes the mouse, as Shift selects then.
func (v *view) pointerShape(term *vt.Terminal, mods ui.Modifiers) ui.Cursor {
	asked := term.MouseShape()
	if tracking := term.MouseTracking(); tracking != v.tracking {
		v.tracking, v.modeOSC, v.modeShape = tracking, asked, shapeText
		if tracking {
			v.modeShape = shapeDefault
		}
	}
	if v.tracking && mods&ui.Shift != 0 {
		return ui.CursorText
	}
	shape := asked
	if asked == v.modeOSC {
		shape = v.modeShape
	}
	return cursorOf(shape)
}

// Ghostty's pointer shapes (GhosttyMouseShape), as OSC 22 names them.
const (
	shapeDefault = 0
	shapeText    = 8
)

// cursorOf returns the pointer for a Ghostty pointer shape: the nearest
// one the platform has, or the arrow.
func cursorOf(shape int) ui.Cursor {
	shapes := [...]ui.Cursor{
		ui.CursorDefault,      // default
		ui.CursorContextMenu,  // context-menu
		ui.CursorHelp,         // help
		ui.CursorPointer,      // pointer
		ui.CursorProgress,     // progress
		ui.CursorWait,         // wait
		ui.CursorCell,         // cell
		ui.CursorCrosshair,    // crosshair
		ui.CursorText,         // text
		ui.CursorVerticalText, // vertical-text
		ui.CursorAlias,        // alias
		ui.CursorCopy,         // copy
		ui.CursorMove,         // move
		ui.CursorNoDrop,       // no-drop
		ui.CursorNotAllowed,   // not-allowed
		ui.CursorGrab,         // grab
		ui.CursorGrabbing,     // grabbing
		ui.CursorAllScroll,    // all-scroll
		ui.CursorResizeColumn, // col-resize
		ui.CursorResizeRow,    // row-resize
		ui.CursorResizeN,      // n-resize
		ui.CursorResizeE,      // e-resize
		ui.CursorResizeS,      // s-resize
		ui.CursorResizeW,      // w-resize
		ui.CursorResizeNESW,   // ne-resize
		ui.CursorResizeNWSE,   // nw-resize
		ui.CursorResizeNWSE,   // se-resize
		ui.CursorResizeNESW,   // sw-resize
		ui.CursorResizeEW,     // ew-resize
		ui.CursorResizeNS,     // ns-resize
		ui.CursorResizeNESW,   // nesw-resize
		ui.CursorResizeNWSE,   // nwse-resize
		ui.CursorZoomIn,       // zoom-in
		ui.CursorZoomOut,      // zoom-out
	}
	if shape < 0 || shape >= len(shapes) {
		return ui.CursorDefault
	}
	return shapes[shape]
}

// viewOf returns the terminal's view state, made on the first frame
// showing it.
func (t *Terminal) viewOf(c *ui.Context) *view {
	if t.v == nil {
		t.v = &view{t: t, blinkStart: time.Now()}
		t.v.shaped.init(4096)
	}
	v := t.v
	if v.services != c.Services() {
		v.services = c.Services()
		draw := v.services.Invalidate
		t.draw.Store(&draw)
	}
	return v
}

// view is what a frame of the terminal needs from frame to frame. Main
// thread only.
type view struct {
	t        *Terminal
	services ui.Services
	// lang is the window's language, for the menu's items.
	lang string

	theme   *Theme
	applied *Theme // the theme the emulator has
	// bgAlpha is how much of the theme's background the frame draws
	// (Options.BackgroundOpacity).
	bgAlpha float32

	// The grid, in device pixels: the cells, the baseline in a cell, and
	// the origin of the grid relative to the element; scale is device
	// pixels per DIP, and size the element's in DIPs. fitW is the width of
	// a cell at the font's own advance, which glyphs too wide for their
	// cells shrink to, whatever Font.CellWidth makes the cells.
	size                   [2]float32
	font                   fontKey
	fonts                  [4]ui.Font
	scale                  float32
	cellW, cellH, baseline int
	fitW                   int
	ox, oy                 int
	cols, rows             int

	colors    vt.Colors
	contrast  float32 // Options.MinimumContrast, as of the last paint
	cursor    vt.Cursor
	scrollbar vt.Scrollbar
	lines     []rowCache
	shaped    lru
	// spare holds the rows of the frame before, whose slices the next
	// frame's rows take (updateRows); taken marks the rows of the last
	// frame the next has taken, and key, keyStyles and graphemes hold a
	// row's key as it is written (rowKey).
	spare     []rowCache
	taken     []bool
	key       []byte
	keyStyles []uint16
	graphemes []rune
	// shapeKey holds the key of text to shape as it is written (shape).
	shapeKey []byte
	// images are the placements of images that show, and bitmaps their
	// images' (readImages).
	images  []shownImage
	bitmaps map[uint32]*cachedImage
	// virtual are the virtual placements, by their images' ids, which
	// placeholder cells show.
	virtual map[uint32][]virtualImage
	// app are the placements of the app's own images (Options.AppImages),
	// as of the last paint, for AppPlacements.
	app []vt.Placement

	keys    *vt.KeyEncoder
	mouse   *vt.MouseEncoder
	gesture *vt.Gesture

	// pending is a key that types text, until the text comes; preedit
	// is an input method's composition and its caret.
	pending      *pendingKey
	preedit      string
	preeditCaret int

	focused    bool
	blinkStart time.Time
	caretCell  [2]int // the cursor's cell, for input methods
	// selecting tells that the primary button selects; reporting that a
	// press went to the program, which gets the release too.
	selecting, reporting bool
	// extending keeps a Shift-click drag anchored to the existing selection.
	extending bool
	pointer   [2]float32
	// barHeld tells that the primary button drags the scroll bar, held
	// barGrab DIPs below the thumb's top; overBar that the pointer is over
	// the bar, as of its last move, and barHover as of the last build;
	// inView that the pointer was over the terminal's box, under what an
	// app draws over it too, which shows the bar.
	barHeld, overBar, barHover, inView bool
	// barStyle is how the scroll bar looks, the theme's as of the last
	// paint.
	barStyle ui.ScrollbarStyle
	barGrab  float32
	// hover is the link Command is held over, which a click opens and
	// which shows underlined, hoverLink what it opens and hoverPath
	// whether that is a file path (HoveredLink); linkPress: the primary
	// button pressed one, and the press is the link's until the release.
	hover     linkSpan
	hoverLink string
	hoverPath bool
	linkPress bool
	// pointerAt is the pointer over the grid (pointerShape); tracking whether
	// the program took the mouse as of the last frame, and modeShape the
	// shape that taking or leaving it showed, while the program's shape
	// (OSC 22) is still modeOSC, the one it had then.
	pointerAt ui.Cursor
	tracking  bool
	modeShape int
	modeOSC   int
	// opening is the link a click asked to open, opened once t.mu is
	// released; openingPath tells it is a file path, which the system
	// does not open.
	opening     string
	openingPath bool
	// copying is the selection a release ended with Options.CopyOnSelect,
	// and rightClick what a secondary click does, done once t.mu is
	// released, as opening is.
	copying    string
	rightClick RightClickAction
	scrolled   float32 // vertical scrolling not yet a whole row
	scrolledX  float32 // horizontal, while a program takes the mouse
	zoomed     float32 // wheel with the zoom modifier not yet a notch
	scrollZoom bool    // a touchpad scroll gesture zooms, from how it began
	ticking    bool    // an autoscroll tick is due
	glide      glide   // the wheel's smooth scrolling
	trail      trail   // the cursor's trail (Options.CursorTrail)

	// reads are the program's reads of the clipboard waiting to be
	// answered; clipPrompt is the one the terminal's own prompt asks
	// about while clipOpen, one at a time.
	reads      []*clipboardRequest
	clipPrompt *clipboardRequest
	clipOpen   bool

	// searched is the search's status OnSearch was last told; matches are
	// the cells of the matches the viewport shows, as of the last paint,
	// found in matchBuf.
	searched SearchStatus
	matches  []matchSpan
	matchBuf []vt.Selection
}

type pendingKey struct {
	key       vt.Key
	unshifted rune
	mods      ui.Modifiers
	repeat    bool
	// taken: Options.OnKey took the key, whose text and release are
	// dropped.
	taken bool
	// sent: the key went as Alt (Option as Alt on macOS), and the text
	// macOS still types or composes for it is dropped; its release goes
	// as any key's.
	sent bool
}

// build updates the view as a frame builds.
func (v *view) build(c *ui.Context, e ui.Element) {
	t := v.t
	if files := e.DroppedFiles(); len(files) > 0 {
		if on := t.opts.OnDrop; on == nil || !on(files) {
			t.dropFiles(files)
		}
	}
	v.lang = c.Locale()
	dark := c.Theme().Dark
	focused := e.Focused()
	t.mu.Lock()
	smooth := t.opts.SmoothScroll
	trailing := t.opts.CursorTrail
	theme := t.opts.Theme
	if dark && t.opts.DarkTheme != nil {
		theme = t.opts.DarkTheme
	} else if theme == nil {
		theme = defaultTheme(dark)
	}
	v.theme = theme
	if t.term == nil {
		v.release()
		v.reads, v.clipPrompt, v.clipOpen = nil, nil, false
	} else {
		if v.applied != theme {
			theme.apply(t.term)
			v.applied = theme
			t.themeConn(theme)
		}
		t.schemeChanged(t.curTheme, theme)
		t.curTheme = theme
		if focused != v.focused && t.term.Mode(vt.ModeFocusEvent) {
			t.in.push(vt.EncodeFocus(focused))
		}
		// The hand over a link follows Command as it is pressed and let
		// go of, with the pointer still.
		v.hover, v.hoverLink, v.hoverPath = linkSpan{}, "", false
		if e.Hovered() {
			v.hoverLink, v.hoverPath, v.hover = v.linkUnder(c.Modifiers(), v.pointer[0], v.pointer[1])
		}
		v.pointerAt = v.pointerShape(t.term, c.Modifiers())
		// Over the view's box, whatever an app draws over it
		// (AppPlacements): the scroll bar shows as over the text.
		_, _, v.inView = e.PointerPosition()
		v.barHover = v.inView && v.overScrollbar(v.pointer[0], v.pointer[1])
		if v.barHover || v.barHeld {
			v.pointerAt = ui.CursorDefault // the bar's, not the text's
		}
		// Input methods compose where the cursor is now, which the last
		// frame may not show yet.
		v.caretCell = [2]int{v.cursor.X, v.cursor.Y}
		if t.term.AtBottom() {
			x, y := t.term.Cursor()
			v.caretCell = [2]int{x, y}
		}
	}
	copied := t.clipOut
	t.clipOut = nil
	reads := t.clipReads
	t.clipReads = nil
	term := t.term
	searching := term != nil && t.find.drive(term)
	searched := t.find.status
	// A synchronized update that does not end shows a second after it
	// started (paint). Nothing else may ask for that frame: a program that
	// writes nothing more, its cursor hidden or not blinking, asks for none.
	var holdDue time.Time
	if term != nil && t.held {
		holdDue = t.heldSince.Add(time.Second)
	}
	t.mu.Unlock()
	if !holdDue.IsZero() {
		c.After(max(time.Until(holdDue), 0) + time.Millisecond)
	}
	if searched != v.searched {
		v.searched = searched
		if t.opts.OnSearch != nil {
			t.opts.OnSearch(searched)
		}
	}
	if searching {
		// The rest of the scrollback, in the frames to come.
		c.After(time.Millisecond)
	}
	for _, s := range copied {
		c.WriteClipboard(s)
		v.copied(s, CopyProgram)
	}
	if term != nil {
		v.reads = append(v.reads, reads...)
		v.answerReads(c, term)
	}
	if focused != v.focused {
		v.focused = focused
		v.blinkStart = c.Now()
		if !focused {
			// Input methods drop their composition with the focus.
			v.preedit, v.pending = "", nil
		}
	}
	// The cursor blinks, every 600 ms, while the terminal has the focus.
	if v.focused && v.cursor.Blinking && v.cursor.Visible {
		since := c.Now().Sub(v.blinkStart)
		c.After(blinkPeriod - since%blinkPeriod)
	}
	if v.ticking {
		c.After(40 * time.Millisecond)
	}
	v.glideFrame(c, smooth)
	v.trailFrame(c, trailing && focused)
}

const blinkPeriod = 600 * time.Millisecond

// answerReads answers the program's reads of the clipboard as the frame
// builds, in order, since an OSC 52 reply doesn't tell which read it
// answers: reads allowed are served from the clipboard, which only the
// main thread reads; a read the app is asked about, through
// Options.OnClipboardRequest or the terminal's own prompt, holds back
// those after it.
func (v *view) answerReads(c *ui.Context, term *vt.Terminal) {
	for len(v.reads) > 0 && v.answerRead(c, term, v.reads[0]) {
		if v.clipPrompt == v.reads[0] {
			v.clipPrompt, v.clipOpen = nil, false
		}
		v.reads = slices.Delete(v.reads, 0, 1)
	}
}

// answerRead answers r if it can this frame, and reports whether it did.
func (v *view) answerRead(c *ui.Context, term *vt.Terminal, r *clipboardRequest) bool {
	t := v.t
	if a := v.readAnswer(r); a != 0 {
		v.finishRead(term, r, a == 1)
		return true
	}
	if !r.ask {
		v.finishRead(term, r, true)
		return true
	}
	if on := t.opts.OnClipboardRequest; on != nil {
		if !r.asked {
			r.text, r.asked = v.services.ReadClipboard(), true
			on(ClipboardRequest{
				Mimes:   slices.Clone(r.mimes),
				List:    r.list,
				Primary: r.primary,
				Text:    r.text,
				req:     r,
			})
			if a := v.readAnswer(r); a != 0 {
				v.finishRead(term, r, a == 1)
				return true
			}
		}
		return false
	}
	// The terminal's own prompt, modal across the frames until it is
	// answered.
	if v.clipPrompt != r {
		r.text = v.services.ReadClipboard()
		v.clipPrompt, v.clipOpen = r, true
	}
	tx := l10n.In(v.lang)
	switch ui.AlertDialog(c, &v.clipOpen, tx.ClipboardRead(), v.readMessage(r), tx.ClipboardReadDeny(), tx.ClipboardReadAllow()) {
	case -1:
		return false
	case 0, ui.AlertDismissed:
		v.finishRead(term, r, false)
	default:
		v.finishRead(term, r, true)
	}
	return true
}

// readAnswer returns 1 when the app allowed the read, 2 when it denied
// it, and 0 while the read waits; Allow and Deny may run on any
// goroutine, so t.mu guards it.
func (v *view) readAnswer(r *clipboardRequest) int8 {
	v.t.mu.Lock()
	defer v.t.mu.Unlock()
	return r.answer
}

// finishRead answers a read with what the clipboard holds of what the
// program asked for, read here on the main thread, or with its refusal.
func (v *view) finishRead(term *vt.Terminal, r *clipboardRequest, allow bool) {
	if term == nil {
		return
	}
	if !allow {
		v.answer(term, r, false, nil, nil)
		return
	}
	formats := []transfer.Format{transfer.Text}
	for _, mime := range r.mimes {
		if f := transfer.Format(mime); !slices.Contains(formats, f) {
			formats = append(formats, f)
		}
	}
	d := v.services.ReadClipboardData(formats...)
	contents := make(map[string][]byte, len(r.mimes)+1)
	for _, mime := range r.mimes {
		if b := readFormat(d, mime); len(b) > 0 {
			contents[mime] = b
		}
	}
	// The text too, whatever was asked for: an OSC 52 read asks for
	// text/plain alone, and the binding serves the protocol it came by.
	if b := readFormat(d, string(transfer.Text)); len(b) > 0 {
		if _, ok := contents["text/plain"]; !ok {
			contents["text/plain"] = b
		}
	}
	var available []string
	for _, f := range v.services.ClipboardFormats() {
		if m := offerMIME(f); m != "" && !slices.Contains(available, m) {
			available = append(available, m)
		}
	}
	v.answer(term, r, true, contents, available)
}

// answer writes the answer of a read under t.mu, as the reader goroutine
// writes what the program's output answers, so that the answer doesn't
// come between a paste's reply and the flag that says it is one
// (Terminal.replying). A terminal closed since says nothing.
func (v *view) answer(term *vt.Terminal, r *clipboardRequest, allow bool, contents map[string][]byte, available []string) {
	t := v.t
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term == term && !t.closed {
		term.AnswerClipboard(r.deferred, allow, contents, available)
	}
}

// readMessage is what the terminal's prompt says a read asks for: the
// text it would read as one line, the types it asked for when the
// clipboard holds no text, or that the clipboard is empty.
func (v *view) readMessage(r *clipboardRequest) string {
	if r.text != "" {
		return previewText(r.text)
	}
	if len(r.mimes) > 0 {
		return strings.Join(r.mimes, " ")
	}
	return l10n.In(v.lang).ClipboardReadEmpty()
}

// previewText is text as one line of at most 200 runes.
func previewText(text string) string {
	one := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t':
			return ' '
		}
		return r
	}, text)
	if r := []rune(one); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return one
}

// release frees what the view made of the library, once the terminal is
// closed.
func (v *view) release() {
	if v.keys != nil {
		v.keys.Free()
		v.keys = nil
	}
	if v.mouse != nil {
		v.mouse.Free()
		v.mouse = nil
	}
	if v.gesture != nil {
		v.gesture.Free(nil)
		v.gesture = nil
	}
}

// caret returns where input methods compose: the cursor's cell.
func (v *view) caret() ui.Rect {
	if v.scale == 0 {
		return ui.Rect{}
	}
	cw, ch := float32(v.cellW)/v.scale, float32(v.cellH)/v.scale
	x := float32(v.ox)/v.scale + float32(v.caretCell[0])*cw
	y := float32(v.oy)/v.scale + v.shift() + float32(v.caretCell[1])*ch
	return ui.Rect{X: x, Y: y, W: cw, H: ch}
}

// menu is the terminal's context menu.
func (v *view) menu(m *ui.Menu) {
	t := v.t
	t.mu.Lock()
	text, selected, alt := "", false, false
	if t.term != nil {
		text, selected = t.term.SelectionText()
		alt = t.term.AltScreen()
	}
	t.mu.Unlock()
	tx := l10n.In(v.lang)
	if v.menuItem(m, tx.Copy(), ActionCopy).Disabled(!selected || text == "").Chosen() {
		v.services.WriteClipboard(text)
		v.copied(text, CopyUser)
	}
	if v.menuItem(m, tx.Paste(), ActionPaste).Chosen() {
		v.paste()
	}
	if v.menuItem(m, tx.SelectAll(), ActionSelectAll).Chosen() {
		v.selectAll()
	}
	m.Separator()
	// Clear clears as ⌘K does, as Ghostty's: clearing the scrollback
	// alone would change nothing on the screen.
	if v.menuItem(m, tx.ClearTerminal(), ActionClearScreen).Disabled(alt).Chosen() {
		v.clearScreen()
	}
}

// menuItem adds an item of the menu, showing the key bound to its action.
func (v *view) menuItem(m *ui.Menu, label string, a Action) *ui.MenuItem {
	it := m.Item(label)
	if b, ok := v.t.shortcut(a); ok {
		it.Shortcut(b.Mods, b.Key)
	}
	return it
}

// input handles the input of the view as it comes.
func (v *view) input(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputKeyDown:
		return v.keyDown(ev)
	case ui.InputKeyUp:
		return v.keyUp(ev)
	case ui.InputText:
		v.typed(ev.Text)
		return true
	case ui.InputCompose:
		if p := v.pending; p != nil && p.sent {
			// A dead key's, as ´ of Option-E: refused, so that macOS
			// gives it up rather than compose the next key with it.
			return false
		}
		v.preedit, v.preeditCaret, v.pending = ev.Text, ev.Caret, nil
		return true
	case ui.InputCommand:
		switch ev.Text {
		case "copy":
			v.copy(false)
		case "paste":
			v.paste()
		case "selectAll":
			v.selectAll()
		default:
			return false
		}
		return true
	case ui.InputPointerDown, ui.InputPointerUp, ui.InputPointerMove:
		took := v.pointerEvent(ev)
		if link := v.opening; link != "" {
			v.opening = ""
			if open := v.t.opts.OpenLink; (open == nil || !open(link)) && !v.openingPath {
				v.services.OpenURL(link)
			}
		}
		if text := v.copying; text != "" {
			// Outside pointerEvent's lock, which the clipboard may hold
			// up while another program has it.
			v.copying = ""
			v.services.WriteClipboard(text)
			v.copied(text, CopySelect)
		}
		if a := v.rightClick; a != RightClickContextMenu {
			// Outside pointerEvent's lock, which copying and pasting take.
			v.rightClick = RightClickContextMenu
			switch a {
			case RightClickCopy:
				v.copy(true)
			case RightClickCopyOrPaste:
				if !v.copy(true) {
					v.paste()
				}
			case RightClickPaste:
				v.clearSelection()
				v.paste()
			}
		}
		return took
	case ui.InputScroll:
		return v.scroll(ev)
	}
	return false
}

// goos is the system whose keys keyDown reads; tests read macOS's.
var goos = runtime.GOOS

func (v *view) keyDown(ev ui.InputEvent) bool {
	if ev.Key == ui.KeyUnknown {
		return false // a modifier on its own, or a key of no name
	}
	t := v.t
	if on := t.opts.OnKey; on != nil && on(ev.Mods, ev.Key) {
		k, _ := vtKey(ev.Key)
		v.pending = &pendingKey{key: k, taken: true}
		return true
	}
	mac := goos == "darwin"
	mods, key := ev.Mods, ev.Key
	if b, ok := t.binding(mods, key); ok {
		if v.perform(b.Action, b.Performable) || !b.Performable {
			// Its text and release are the binding's too.
			k, _ := vtKey(key)
			v.pending = &pendingKey{key: k, taken: true}
			return true
		}
	}
	if mods&ui.Super != 0 {
		return false // the app's shortcuts
	}
	k, unshifted := vtKey(key)
	if k == vt.KeyUnidentified {
		return false
	}
	altMeta := mods&ui.Alt != 0 && (!mac || t.opts.OptionAsAlt)
	// AltGr types text on Windows, where it is Control and Alt.
	altGr := goos == "windows" && mods&(ui.Ctrl|ui.Alt) == ui.Ctrl|ui.Alt
	if typesText(key) && (mods&(ui.Ctrl|ui.Alt) == 0 || mods&ui.Alt != 0 && !altMeta && mods&ui.Ctrl == 0 || altGr) {
		// The text it types comes next.
		v.pending = &pendingKey{key: k, unshifted: unshifted, mods: mods, repeat: ev.Repeat}
		return true
	}
	v.pending = nil
	text := ""
	if altMeta && typesText(key) && mods&ui.Ctrl == 0 {
		// Alt as Meta: the character, which the encoder prefixes with Esc.
		text = string(unshifted)
		if mods&ui.Shift != 0 {
			text = shiftedText(key, unshifted)
		}
		if mac {
			// interpretKeyEvents still types the key's text, or
			// composes it, after this.
			v.pending = &pendingKey{key: k, sent: true}
		}
	}
	action := vt.KeyPress
	if ev.Repeat {
		action = vt.KeyRepeat
	}
	v.sendKey(vt.KeyEvent{Action: action, Key: k, Mods: vtMods(mods), Text: text, Unshifted: unshifted})
	return true
}

// perform does what a key bound to an action does, and reports whether
// it did something (Keybind.Performable). A performable copy lets go of
// the selection, so that the key's next press reaches the program.
func (v *view) perform(a Action, performable bool) bool {
	switch a {
	case ActionIgnore:
		return true
	case ActionCopy:
		return v.copy(performable)
	case ActionPaste:
		return v.paste()
	case ActionSelectAll:
		v.selectAll()
		return true
	case ActionClearScreen:
		return v.clearScreen()
	case ActionIncreaseFontSize:
		v.zoom(Zoom{Steps: 1})
		return true
	case ActionDecreaseFontSize:
		v.zoom(Zoom{Steps: -1})
		return true
	case ActionResetFontSize:
		v.zoom(Zoom{Reset: true})
		return true
	case ActionScrollPageUp, ActionScrollPageDown, ActionScrollToTop, ActionScrollToBottom:
		return v.scrollBack(a)
	}
	return false
}

// zoom zooms, as OnZoom takes it or the terminal does.
func (v *view) zoom(z Zoom) {
	if on := v.t.opts.OnZoom; on != nil && on(z) {
		return
	}
	v.t.zoom(z)
}

// scrollBack scrolls the scrollback as an action does, but for
// full-screen programs, which have none, and reports whether it did.
func (v *view) scrollBack(a Action) bool {
	t := v.t
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term == nil || t.term.AltScreen() {
		return false
	}
	_, rows := t.term.Size()
	page := max(rows-1, 1)
	switch a {
	case ActionScrollPageUp:
		t.term.ScrollBy(-page)
	case ActionScrollPageDown:
		t.term.ScrollBy(page)
	case ActionScrollToTop:
		t.term.ScrollToTop()
	case ActionScrollToBottom:
		t.term.ScrollToBottom()
	}
	v.services.Invalidate()
	return true
}

// clearScreen clears as ActionClearScreen does (Terminal.ClearScreen), or
// has Options.OnClear clear, letting go of the selection and scrolling to
// the bottom; it reports whether it cleared. A full-screen program's
// screen, which this would break, is left alone, as in Ghostty, and
// OnClear is not asked.
func (v *view) clearScreen() bool {
	t := v.t
	t.mu.Lock()
	if t.term == nil || t.term.AltScreen() {
		t.mu.Unlock()
		return false
	}
	t.term.SetSelection(nil)
	t.term.ScrollToBottom()
	t.mu.Unlock()
	if on := t.opts.OnClear; on != nil && on(ClearScreen) {
		v.services.Invalidate()
		return true
	}
	return t.ClearScreen()
}

func (v *view) keyUp(ev ui.InputEvent) bool {
	if ev.Key == ui.KeyUnknown {
		return false
	}
	k, unshifted := vtKey(ev.Key)
	if p := v.pending; p != nil && p.taken && p.key == k {
		// The release of a key OnKey or a keybind took, Command held or
		// not.
		v.pending = nil
		return true
	}
	if p := v.pending; p != nil && p.sent && p.key == k {
		v.pending = nil // sent as it went down
	}
	if k == vt.KeyUnidentified || ev.Mods&ui.Super != 0 {
		return false
	}
	if p := v.pending; p != nil && p.key == k {
		v.pending = nil
		// No text came, as for Control, Alt and a letter on Windows,
		// where they may type one: the key alone.
		action := vt.KeyPress
		if p.repeat {
			action = vt.KeyRepeat
		}
		text := ""
		if p.mods&ui.Ctrl == 0 {
			text = string(p.unshifted) // what the key types on a US keyboard
			if p.mods&ui.Shift != 0 {
				text = shiftedText(ev.Key, p.unshifted)
			}
		}
		v.sendKey(vt.KeyEvent{Action: action, Key: p.key, Mods: vtMods(p.mods), Text: text, Unshifted: p.unshifted})
	}
	return v.encodeKey(vt.KeyEvent{Action: vt.KeyRelease, Key: k, Mods: vtMods(ev.Mods), Unshifted: unshifted}, false)
}

// typed sends text typed or committed by an input method.
func (v *view) typed(text string) {
	v.preedit = ""
	p := v.pending
	v.pending = nil
	if p != nil && (p.taken || p.sent) {
		return // the text of a key OnKey took, or sent as Alt
	}
	if on := v.t.opts.OnText; on != nil && on(text) {
		return
	}
	if p == nil {
		// Text without a key: of an input method, or every key typing
		// text on Linux.
		r, size := utf8.DecodeRuneInString(text)
		if size != len(text) || r == utf8.RuneError {
			v.sendText(text)
			return
		}
		k, unshifted, shift := keyOfRune(r)
		mods := ui.Modifiers(0)
		if shift {
			mods = ui.Shift
		}
		p = &pendingKey{key: k, unshifted: unshifted, mods: mods}
	}
	if utf8.RuneCountInString(text) > 1 {
		v.sendText(text)
		return
	}
	mods := p.mods
	if goos == "windows" && mods&(ui.Ctrl|ui.Alt) == ui.Ctrl|ui.Alt {
		// AltGr made the character: the encoder would make a Control
		// sequence of it with Control held, consumed or not (#1203).
		mods &^= ui.Ctrl | ui.Alt
	}
	var consumed vt.Mods
	r, _ := utf8.DecodeRuneInString(text)
	if r != p.unshifted {
		// Shift or Option made the character.
		consumed = vtMods(mods & (ui.Shift | ui.Alt))
	}
	action := vt.KeyPress
	if p.repeat {
		action = vt.KeyRepeat
	}
	v.sendKey(vt.KeyEvent{Action: action, Key: p.key, Mods: vtMods(mods), Consumed: consumed, Text: text, Unshifted: p.unshifted})
}

// sendKey sends a key, scrolling to the bottom and clearing the selection
// as Ghostty does when it sends something.
func (v *view) sendKey(k vt.KeyEvent) {
	if v.encodeKey(k, true) {
		v.blinkStart = time.Now()
	}
}

func (v *view) encodeKey(k vt.KeyEvent, press bool) bool {
	t := v.t
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term == nil {
		return false
	}
	if v.keys == nil {
		var err error
		if v.keys, err = vt.NewKeyEncoder(); err != nil {
			return false
		}
	}
	v.keys.Sync(t.term, t.opts.OptionAsAlt)
	b := v.keys.Encode(k)
	if len(b) == 0 {
		b = controlKey(k)
	}
	if len(b) == 0 {
		return false
	}
	t.in.push(append([]byte(nil), b...))
	if press {
		t.term.ScrollToBottom()
		t.term.SetSelection(nil)
	}
	return true
}

// controlKeys are the Control keys Ghostty's legacy encoding leaves to
// fixterms' CSI u, which it makes of a key's text only: these keys come
// without text, as Control keys do, and it sends nothing for them. xterm
// and most terminals send their C0 controls, which shells and editors
// read: Ctrl+I is Tab, Ctrl+M Enter and Ctrl+[ Esc.
var controlKeys = map[vt.Key]string{vt.KeyI: "\t", vt.KeyM: "\r", vt.KeyBracketLeft: "\x1b"}

// controlKey returns the C0 control of a Control key the encoder sent
// nothing for, as other Control keys send theirs (Ctrl+C is ^C). The
// Kitty keyboard protocol encodes these keys itself, so they never come
// here with it.
func controlKey(k vt.KeyEvent) []byte {
	c, ok := controlKeys[k.Key]
	if !ok || k.Action == vt.KeyRelease || k.Mods != vt.ModCtrl || k.Text != "" {
		return nil
	}
	return []byte(c)
}

// sendText sends text that is no key, as of an input method.
func (v *view) sendText(text string) {
	t := v.t
	t.mu.Lock()
	if t.term != nil {
		t.term.ScrollToBottom()
		t.term.SetSelection(nil)
	}
	t.mu.Unlock()
	t.Send([]byte(text))
	v.blinkStart = time.Now()
}

// copy copies the selection, letting go of it with clear, and reports
// whether there was one.
func (v *view) copy(clear bool) bool {
	t := v.t
	t.mu.Lock()
	text, ok := "", false
	if t.term != nil {
		if text, ok = t.term.SelectionText(); ok && text != "" && clear {
			t.term.SetSelection(nil)
		}
	}
	t.mu.Unlock()
	if !ok || text == "" {
		return false
	}
	v.services.WriteClipboard(text)
	v.copied(text, CopyUser)
	if clear {
		v.services.Invalidate()
	}
	return true
}

// copied tells Options.OnCopy of text the terminal wrote to the
// clipboard.
func (v *view) copied(text string, by CopySource) {
	if on := v.t.opts.OnCopy; on != nil {
		on(text, by)
	}
}

// paste pastes the clipboard and reports whether it held anything. It
// reads, on the main thread, as the paste starts, every format for
// Options.OnPaste, those the program can read for one that reads the
// clipboard itself (mode 5522), and else only the text, so that pasting
// into a shell converts no image for nothing. The program's read comes
// later, from the terminal's goroutine, where the clipboard cannot be
// read: it reads what was read here.
func (v *view) paste() bool {
	t := v.t
	held := v.services.ClipboardFormats()
	if len(held) == 0 {
		return false
	}
	var d transfer.Data
	switch {
	case t.opts.OnPaste != nil:
		d = v.services.ReadClipboardData()
		if t.opts.OnPaste(d) {
			return true
		}
	case t.readsClipboard():
		var formats []transfer.Format
		for _, f := range held {
			if offerMIME(f) != "" {
				formats = append(formats, f)
			}
		}
		d = v.services.ReadClipboardData(formats...)
	default:
		d = v.services.ReadClipboardData(transfer.Text)
	}
	t.pasteData(d, held)
	return true
}

// clearSelection lets go of the selection.
func (v *view) clearSelection() {
	t := v.t
	t.mu.Lock()
	if t.term != nil {
		t.term.SetSelection(nil)
	}
	t.mu.Unlock()
	v.services.Invalidate()
}

func (v *view) selectAll() {
	t := v.t
	t.mu.Lock()
	text := ""
	if t.term != nil {
		if s, ok := t.term.SelectAll(); ok {
			t.term.SetSelection(&s)
			if t.opts.CopyOnSelect == CopyOnSelectClipboard {
				text, _ = t.term.SelectionText()
			}
		}
	}
	t.mu.Unlock()
	if text != "" {
		// Outside the lock, which the clipboard may hold up while
		// another program has it.
		v.services.WriteClipboard(text)
		v.copied(text, CopySelect)
	}
	v.services.Invalidate()
}

// cellAt returns the cell under a point of the element, in DIPs, within
// the grid, where the frame draws it while the view glides.
func (v *view) cellAt(x, y float32) (col, row int) {
	if v.cellW == 0 {
		return 0, 0
	}
	col = int(math.Floor(float64((x*v.scale - float32(v.ox)) / float32(v.cellW))))
	row = int(math.Floor(float64((y*v.scale - float32(v.oy+v.lagPx())) / float32(v.cellH))))
	return max(0, min(col, v.cols-1)), max(0, min(row, v.rows-1))
}

// pointerEvent reports the pointer to the program that takes the mouse, or
// selects.
func (v *view) pointerEvent(ev ui.InputEvent) bool {
	t := v.t
	v.pointer = [2]float32{ev.X, ev.Y}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term == nil || v.cellW == 0 {
		return false
	}
	if v.linkPress {
		// The press opened a link: its moves and its release are no one
		// else's.
		v.linkPress = ev.Kind != ui.InputPointerUp
		return true
	}
	if v.scrollbarEvent(ev) {
		return true
	}
	// Command over a link: a hand, and a click opens it, before a
	// program that takes the mouse sees it.
	link, path, hover := v.linkUnder(ev.Mods, ev.X, ev.Y)
	if hover != v.hover {
		v.hover, v.hoverLink, v.hoverPath = hover, link, path
		v.services.Invalidate()
	}
	if link != "" && ev.Kind == ui.InputPointerDown && ev.Button == 0 {
		v.opening, v.openingPath, v.linkPress = link, path, true
		return true
	}
	tracking := t.term.MouseTracking() && ev.Mods&ui.Shift == 0
	if tracking && !v.selecting || v.reporting {
		return v.report(ev)
	}
	if v.gesture == nil {
		g, err := vt.NewGesture(uint64(500*time.Millisecond), 5*float64(v.scale))
		if err != nil {
			return false
		}
		v.gesture = g
	}
	col, row := v.cellAt(ev.X, ev.Y)
	px, py := float64(ev.X*v.scale), float64(ev.Y*v.scale)
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 1 && t.opts.RightClick != RightClickContextMenu {
			// input does it once the lock is released.
			v.rightClick = t.opts.RightClick
			return true
		}
		if ev.Button != 0 {
			return false // the context menu
		}
		if ev.Mods&ui.Alt != 0 && v.clickToMove(col, row) {
			return true
		}
		ref, ok := t.term.CellAt(col, row)
		if !ok {
			return false
		}
		v.selecting = true
		v.extending = ev.Mods&ui.Shift != 0 && t.term.ExtendSelection(ref)
		if v.extending {
			v.gesture.Reset(t.term)
			return true
		}
		if s, ok := v.gesture.Press(t.term, ref, px, py, uint64(time.Now().UnixNano())); ok {
			t.term.SetSelection(&s)
		} else {
			t.term.SetSelection(nil)
		}
		return true
	case ui.InputPointerMove:
		if !v.selecting {
			return false
		}
		ref, ok := t.term.CellAt(col, row)
		if !ok {
			return true
		}
		if v.extending {
			t.term.ExtendSelection(ref)
			v.ticking = v.selectionScrollDirection() != 0
			return true
		}
		if s, ok := v.gesture.Drag(t.term, ref, px, py, v.geometry(), ev.Mods&ui.Alt != 0); ok {
			t.term.SetSelection(&s)
		}
		v.ticking = v.gesture.Autoscroll(t.term) != 0
		return true
	case ui.InputPointerUp:
		if !v.selecting || ev.Button != 0 {
			return false
		}
		v.selecting, v.ticking = false, false
		ref, ok := t.term.CellAt(col, row)
		if v.extending {
			v.extending = false
		} else if ok {
			v.gesture.Release(t.term, &ref)
		} else {
			v.gesture.Release(t.term, nil)
		}
		if t.opts.CopyOnSelect == CopyOnSelectClipboard {
			if text, ok := t.term.SelectionText(); ok {
				v.copying = text
			}
		}
		return true
	}
	return false
}

// linkSpan is the cells of a link in the viewport: from column x0 of row
// up to column x1 of row last, over the rows between in full, as a link
// soft-wraps from one row onto the next; the zero span is no link.
type linkSpan struct{ row, x0, x1, last int }

func (s linkSpan) on() bool { return s.last > s.row || s.x1 > s.x0 }

// cells returns the columns of the span on row r, a up to b.
func (s linkSpan) cells(r, cols int) (a, b int) {
	a, b = 0, cols
	if r == s.row {
		a = s.x0
	}
	if r == s.last {
		b = s.x1
	}
	return a, b
}

// spanOf is the span of the cells a up to b, counted across the viewport
// row after row.
func (v *view) spanOf(a, b int) linkSpan {
	return linkSpan{row: a / v.cols, x0: a % v.cols, x1: (b-1)%v.cols + 1, last: (b - 1) / v.cols}
}

// wraps reports whether row r of the viewport soft-wraps into the next;
// t.mu is held.
func (v *view) wraps(r int) bool {
	if r < 0 || r >= v.rows-1 {
		return false
	}
	_, wrap := v.t.term.Row(r)
	return wrap
}

// HoveredLink returns the link Command (Control elsewhere) is held over
// in the view, which a click opens and which shows underlined, as
// Options.OpenLink takes it; whether it is a file path; and the rectangle
// of its cells in DIPs, relative to the view: around the rows it wraps
// over, for one that does. It returns "" over no link,
// or while no view shows the terminal. An app shows a preview of a link
// with it, over the view: read it in the view function, after View.
func (t *Terminal) HoveredLink() (link string, path bool, at ui.Rect) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.v
	if v == nil || !v.hover.on() || v.scale == 0 {
		return "", false, ui.Rect{}
	}
	cw, ch := float32(v.cellW)/v.scale, float32(v.cellH)/v.scale
	h := v.hover
	x0, x1 := h.x0, h.x1
	if h.last > h.row {
		x0, x1 = 0, v.cols // around the rows it wraps over
	}
	return v.hoverLink, v.hoverPath, ui.Rect{
		X: float32(v.ox)/v.scale + float32(x0)*cw,
		Y: float32(v.oy)/v.scale + v.shift() + float32(h.row)*ch,
		W: float32(x1-x0) * cw,
		H: float32(h.last-h.row+1) * ch,
	}
}

// CellRect returns the rectangle of the cell at column col and row row of
// the screen, in DIPs relative to the view, as HoveredLink gives a
// link's: rows count from the top of the viewport, so a row scrolled
// off above is negative. False while no view shows the terminal. An app
// draws something at a cell with it, read in the view function after
// View.
func (t *Terminal) CellRect(col, row int) (ui.Rect, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.v
	if v == nil || v.scale == 0 || v.cellW == 0 {
		return ui.Rect{}, false
	}
	cw, ch := float32(v.cellW)/v.scale, float32(v.cellH)/v.scale
	return ui.Rect{X: float32(v.ox)/v.scale + float32(col)*cw, Y: float32(v.oy)/v.scale + v.shift() + float32(row)*ch, W: cw, H: ch}, true
}

// AppPlacement is where the app placed one of its images
// (Options.AppImages): the image's id and the placement's, and the cells
// it takes, as a rectangle in DIPs relative to the view. Visible tells
// that some of it is in the viewport; Row is its first row from the
// viewport's top, negative above it, with its Cols and Rows.
type AppPlacement struct {
	Image, ID  uint32
	Rect       ui.Rect
	Visible    bool
	Col, Row   int
	Cols, Rows int
}

// AppPlacements returns the placements of the app's images, as of the
// last paint: read it in the view function after View, and draw at each
// Rect. While a notch of the wheel glides the view (Options.SmoothScroll),
// the rectangles move with the rows, frame by frame. A terminal no view
// shows, as a server's, reports where they are now, in cells, with an
// empty Rect.
func (t *Terminal) AppPlacements() []AppPlacement {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.v
	if v == nil {
		var out []AppPlacement
		if r := t.opts.AppImages; r.Last > 0 && t.term != nil {
			t.term.Placements(func(pl vt.Placement) {
				if !pl.Virtual && pl.ImageID >= r.First && pl.ImageID <= r.Last {
					out = append(out, appPlacement(pl, 0, 0, 0, 0))
				}
			})
		}
		return out
	}
	if v.scale == 0 || v.cellW == 0 {
		return nil
	}
	cw, ch := float32(v.cellW)/v.scale, float32(v.cellH)/v.scale
	out := make([]AppPlacement, 0, len(v.app))
	for _, pl := range v.app {
		out = append(out, appPlacement(pl, float32(v.ox)/v.scale, float32(v.oy)/v.scale+v.shift(), cw, ch))
	}
	return out
}

// appPlacement is pl as AppPlacements reports it, its rectangle from
// the view's origin ox, oy and its cells' size cw, ch.
func appPlacement(pl vt.Placement, ox, oy, cw, ch float32) AppPlacement {
	cols, rows := pl.ParamCols, pl.ParamRows
	if pl.Cols > 0 {
		cols, rows = pl.Cols, pl.Rows
	}
	return AppPlacement{
		Image: pl.ImageID, ID: pl.ID, Visible: pl.Visible, Col: pl.Col, Row: pl.Row, Cols: cols, Rows: rows,
		Rect: ui.Rect{X: ox + float32(pl.Col)*cw, Y: oy + float32(pl.Row)*ch, W: float32(cols) * cw, H: float32(rows) * ch},
	}
}

// Cursor returns the cell the cursor is on, its column and its row from
// the top of the screen.
func (t *Terminal) Cursor() (col, row int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term == nil {
		return 0, 0
	}
	return t.term.Cursor()
}

// Scroll takes a scroll event over something the app draws over the
// view, at a placement of its own say, as the view takes one over its
// cells: the scrollback scrolls, or the program gets the wheel, or the
// zoom modifier zooms. The event's X and Y are relative to the view. It
// reports whether the event was taken, which it is not while no view
// shows the terminal: an element's HandleInput passes it the scroll
// events it gets.
func (t *Terminal) Scroll(ev ui.InputEvent) bool {
	t.mu.Lock()
	v := t.v
	t.mu.Unlock()
	if v == nil || ev.Kind != ui.InputScroll {
		return false
	}
	return v.scroll(ev)
}

// ScrollRows scrolls the scrollback by n rows, up when negative, as
// Shift+Page Up does by a page, and ScrollToTop and ScrollToBottom to
// its ends, for an app that scrolls the terminal from code, as for keys
// of its own; unlike Scroll, a program taking the mouse does not get
// them as the wheel. They report whether they scrolled: a full-screen
// program's screen has no scrollback.
func (t *Terminal) ScrollRows(n int) bool {
	return t.scrollBack(func(term *vt.Terminal) { term.ScrollBy(n) })
}

func (t *Terminal) ScrollToTop() bool { return t.scrollBack((*vt.Terminal).ScrollToTop) }

func (t *Terminal) ScrollToBottom() bool { return t.scrollBack((*vt.Terminal).ScrollToBottom) }

// AtBottom reports whether the view shows the end of the terminal, its
// screen, rather than the scrollback above it, as of the last paint, as
// AppPlacements places the images: an app drawing at them knows whether
// what follows them is in sight. While a notch of the wheel glides the
// view (Options.SmoothScroll), it is not at the end until the glide
// comes to rest there. A terminal no view shows reports where it is now.
func (t *Terminal) AtBottom() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if v := t.v; v != nil && v.scrollbar.Len > 0 {
		return v.glide.lag == 0 && v.scrollbar.Offset+v.scrollbar.Len >= v.scrollbar.Total
	}
	return t.term == nil || t.term.AtBottom()
}

// LinesBelow returns how many rows of the terminal are below its view:
// those a scroll to the bottom brings into sight, 0 at the bottom. It
// tells where the viewport is now, not as of the last paint, so that it
// is 0 as soon as ScrollToBottom returns, while a glide may still show
// the rows above.
func (t *Terminal) LinesBelow() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term == nil {
		return 0
	}
	sb := t.term.Scrollbar()
	return int(max(int64(sb.Total)-int64(sb.Offset)-int64(sb.Len), 0))
}

// scrollBack scrolls the scrollback with fn, but for a full-screen
// program's screen, and reports whether it did.
func (t *Terminal) scrollBack(fn func(*vt.Terminal)) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term == nil || t.term.AltScreen() {
		return false
	}
	fn(t.term)
	if v := t.v; v != nil {
		v.services.Invalidate()
	}
	return true
}

// linkUnder is the link a click with mods at (x, y) opens, whether it is
// a file path, and its cells: none without Command, or while the primary
// button selects or the program has a press; t.mu is held.
func (v *view) linkUnder(mods ui.Modifiers, x, y float32) (link string, path bool, at linkSpan) {
	if mods&ui.Cmd == 0 || v.selecting || v.reporting || v.cellW == 0 || v.overScrollbar(x, y) {
		return "", false, linkSpan{}
	}
	return v.linkAt(v.cellAt(x, y))
}

// scrollbarStrip is how wide the strip at the right edge is over which the
// scroll bar takes the pointer, in DIPs, before the theme's style is known.
const scrollbarStrip = 12

// strip is how wide the strip at the right edge is over which the scroll
// bar takes the pointer, in DIPs: its style's track, as of the last paint.
func (v *view) strip() float32 {
	if w := v.barStyle.TrackWidth; w > 0 {
		return w
	}
	return scrollbarStrip
}

// ScrollbarStrip returns how wide the strip at the view's right edge is
// over which the scroll bar takes the pointer, in DIPs, by the window's
// theme as the view's last frame read it: what an app draws over the view
// leaves it clear to keep the bar in sight and in reach.
func (t *Terminal) ScrollbarStrip() float32 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.v == nil {
		return scrollbarStrip
	}
	return t.v.strip()
}

// overScrollbar reports whether the scroll bar takes the pointer at (x, y):
// over its strip while there is a scrollback, which shows the bar, or
// while it is dragged; t.mu is held.
func (v *view) overScrollbar(x, y float32) bool {
	if v.barHeld {
		return true
	}
	w, h := v.size[0], v.size[1]
	if x < w-v.strip() || x >= w || y < 0 || y >= h {
		return false
	}
	sb := v.t.term.Scrollbar()
	return sb.Total > sb.Len
}

// scrollbarEvent drags the scroll bar, and reports whether it took the
// event: a press on the thumb holds it where it is pressed, and one on the
// rest of the strip by its middle, which comes to the pointer; the moves
// until the release scroll the scrollback along. t.mu is held.
func (v *view) scrollbarEvent(ev ui.InputEvent) bool {
	if over := v.overScrollbar(ev.X, ev.Y); over != v.overBar {
		v.overBar = over
		v.services.Invalidate() // the pointer's shape
	}
	switch {
	case v.barHeld && ev.Kind == ui.InputPointerUp && ev.Button == 0:
		v.barHeld = false
		v.services.Invalidate()
	case v.barHeld:
		v.dragScrollbar(ev.Y)
	case v.overBar && ev.Kind == ui.InputPointerDown && ev.Button == 0:
		b := bar(v.t.term.Scrollbar(), ui.Rect{H: v.size[1]})
		b.Style = v.barStyle
		y, h := b.Thumb()
		v.barGrab = h / 2
		if ev.Y >= y && ev.Y < y+h {
			v.barGrab = ev.Y - y
		}
		v.barHeld = true
		v.dragScrollbar(ev.Y)
	default:
		return false
	}
	return true
}

// dragScrollbar scrolls the scrollback so that the thumb's top is barGrab
// above y; t.mu is held.
func (v *view) dragScrollbar(y float32) {
	term := v.t.term
	sb := term.Scrollbar()
	if sb.Total <= sb.Len {
		return
	}
	b := bar(sb, ui.Rect{H: v.size[1]})
	b.Style = v.barStyle
	to := int(math.Round(float64(b.OffsetAt(y - v.barGrab))))
	if d := to - int(sb.Offset); d != 0 {
		term.ScrollBy(d)
		v.services.Invalidate()
	}
}

// linkAt is the link at the cell: a hyperlink (OSC 8), a URL printed as
// text, or with Options.OpenLink a file path, or ""; one that soft-wraps
// onto the next rows, as a long URL does, is the link as a whole. t.mu is
// held.
func (v *view) linkAt(col, row int) (link string, path bool, at linkSpan) {
	t := v.t
	if v.cols == 0 {
		return "", false, linkSpan{}
	}
	if url := v.hyperlinkAt(col, row); url != "" {
		// The hyperlink's cells are those around the cell with its URL,
		// counted across the rows it wraps over.
		// A row's edge is crossed only where it wraps.
		at := func(i int) bool { return v.hyperlinkAt(i%v.cols, i/v.cols) == url }
		a, b := row*v.cols+col, row*v.cols+col+1
		for a > 0 && (a%v.cols != 0 || v.wraps(a/v.cols-1)) && at(a-1) {
			a--
		}
		for b < v.rows*v.cols && (b%v.cols != 0 || v.wraps(b/v.cols-1)) && at(b) {
			b++
		}
		return url, false, v.spanOf(a, b)
	}
	// The text of the rows the cell's row wraps with, each rune at its
	// cell counted across the viewport.
	top, bottom := row, row
	for top > 0 && v.wraps(top-1) {
		top--
	}
	for v.wraps(bottom) {
		bottom++
	}
	var text []rune
	var cols []int
	for r := top; r <= bottom; r++ {
		rt, rc := t.term.RowText(r)
		text = append(text, rt...)
		for _, c := range rc {
			cols = append(cols, r*v.cols+c)
		}
	}
	i := row*v.cols + col
	if url, a, b := urlAt(text, cols, i); url != "" {
		return url, false, v.spanOf(a, b)
	}
	if t.opts.OpenLink != nil {
		if p, a, b := pathAt(text, cols, i); p != "" {
			return p, true, v.spanOf(a, b)
		}
	}
	return "", false, linkSpan{}
}

// hyperlinkAt is the URL of the hyperlink (OSC 8) at the cell, or ""; t.mu
// is held.
func (v *view) hyperlinkAt(col, row int) string {
	if ref, ok := v.t.term.CellAt(col, row); ok {
		return v.t.term.Hyperlink(ref)
	}
	return ""
}

// geometry is the grid in pixels, for selection gestures.
func (v *view) geometry() vt.Geometry {
	return vt.Geometry{Columns: v.cols, CellWidth: v.cellW, PadLeft: v.ox, Height: v.oy + v.rows*v.cellH}
}

// autoscroll scrolls a selection dragged past the top or the bottom; t.mu
// is held.
func (v *view) autoscroll() {
	t := v.t
	dir := 0
	if v.extending {
		dir = v.selectionScrollDirection()
	} else {
		dir = v.gesture.Autoscroll(t.term)
	}
	if dir == 0 || !v.selecting {
		v.ticking = false
		return
	}
	t.term.ScrollBy(dir)
	col, row := v.cellAt(v.pointer[0], v.pointer[1])
	if v.extending {
		if ref, ok := t.term.CellAt(col, row); ok {
			t.term.ExtendSelection(ref)
		}
		return
	}
	if s, ok := v.gesture.Tick(t.term, col, row, float64(v.pointer[0]*v.scale), float64(v.pointer[1]*v.scale), v.geometry(), false); ok {
		t.term.SetSelection(&s)
	}
}

// selectionScrollDirection follows a Shift-click drag past either edge.
func (v *view) selectionScrollDirection() int {
	y := v.pointer[1] * v.scale
	if y < float32(v.oy) {
		return -1
	}
	if y >= float32(v.oy+v.rows*v.cellH) {
		return 1
	}
	return 0
}

// report reports the pointer to the program; t.mu is held.
func (v *view) report(ev ui.InputEvent) bool {
	t := v.t
	if v.mouse == nil {
		m, err := vt.NewMouseEncoder()
		if err != nil {
			return false
		}
		v.mouse = m
	}
	button := []int{vt.ButtonLeft, vt.ButtonRight, vt.ButtonMiddle}
	var action vt.MouseAction
	b := vt.ButtonNone
	switch ev.Kind {
	case ui.InputPointerDown:
		action = vt.MousePress
		v.reporting = true
	case ui.InputPointerUp:
		action = vt.MouseRelease
		v.reporting = false
	default:
		action = vt.MouseMotion
	}
	if ev.Button >= 0 && ev.Button < len(button) {
		b = button[ev.Button]
	}
	pressed := v.reporting
	v.mouse.Sync(t.term, v.ox*2+v.cols*v.cellW, v.oy*2+v.rows*v.cellH, v.cellW, v.cellH, v.ox, v.oy, pressed)
	out := v.mouse.Encode(action, b, vtMods(ev.Mods), ev.X*v.scale, ev.Y*v.scale)
	if len(out) > 0 {
		t.in.push(append([]byte(nil), out...))
	}
	return ev.Kind != ui.InputPointerMove || len(out) > 0
}

// wheelRows turns dy DIPs of a mouse wheel's notches (scrolling that is
// not Precise) on goos into the rows the terminal scrolls. A notch scrolls
// three rows on macOS and Linux, and on Windows as many as its "lines to
// scroll" setting asks, 3 unless changed, as Windows Terminal does. The
// DIPs are what the backends send: 40 a line on macOS (internal/darwin),
// 50 a step on Linux (internal/linux), and 33 a line of the setting on
// Windows (internal/windows), where a notch sends that many lines.
func wheelRows(dy float32, goos string) float32 {
	switch goos {
	case "windows":
		return dy / 33
	case "linux":
		return dy / 50 * 3
	}
	return dy / 40 * 3
}

// scroll scrolls the scrollback, or reports the wheel to the program.
func (v *view) scroll(ev ui.InputEvent) bool {
	t := v.t
	if v.cellH == 0 {
		return false
	}
	zooming := ev.Mods&ui.Cmd != 0
	if ev.Precise {
		// A touchpad gesture keeps what it began as, even if Command comes
		// down while its momentum still runs.
		if !ev.Momentum {
			v.scrollZoom = zooming
		}
		zooming = v.scrollZoom
	}
	if zooming {
		// Rolling up is a step up. DY is the scroll offset's change, so up
		// comes negative; a wheel's event is a notch, a trackpad's many
		// small moves, which add up to a step by 40.
		if !ev.Precise {
			switch {
			case ev.DY < 0:
				v.zoom(Zoom{Steps: 1})
			case ev.DY > 0:
				v.zoom(Zoom{Steps: -1})
			}
			return true
		}
		v.zoomed -= ev.DY
		if steps := int(v.zoomed / 40); steps != 0 {
			v.zoomed -= float32(steps) * 40
			v.zoom(Zoom{Steps: steps})
		}
		return true
	}
	// A terminal only scrolls vertically. A sideways wheel goes to a program
	// that asked for the mouse, as the wheel's left and right buttons, and
	// otherwise to the handlers around the view, as a trackpad swipe.
	horizontal := ev.DX != 0 && (ev.DY == 0 || (ev.Precise && math.Abs(float64(ev.DX)) > math.Abs(float64(ev.DY))))
	t.mu.Lock()
	tracked := horizontal && t.term != nil && v.wheelTracked(ev.Mods)
	m, smooth := t.opts.ScrollMultiplier, t.opts.SmoothScroll
	t.mu.Unlock()
	if horizontal && !tracked {
		return false
	}
	ch := float32(v.cellH) / v.scale
	delta := ev.DY
	acc := &v.scrolled
	if horizontal {
		delta = ev.DX
		acc = &v.scrolledX
	}
	*acc += m.rows(delta, ch, ev.Precise, runtime.GOOS) * ch
	rows := int(*acc / ch)
	*acc -= float32(rows) * ch
	if rows == 0 {
		return true
	}
	// OnScroll runs unlocked: it may call the terminal's methods, as Feed.
	// A sideways wheel is the program's, never a scroll of the scrollback.
	if on := t.opts.OnScroll; on != nil && !horizontal && v.wheelScrollsBack(ev.Mods) && on(rows) {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.term == nil {
		return false
	}
	switch {
	case v.wheelTracked(ev.Mods):
		if v.mouse == nil {
			m, err := vt.NewMouseEncoder()
			if err != nil {
				return false
			}
			v.mouse = m
		}
		v.mouse.Sync(t.term, v.ox*2+v.cols*v.cellW, v.oy*2+v.rows*v.cellH, v.cellW, v.cellH, v.ox, v.oy, false)
		button := vt.WheelDown
		switch {
		case horizontal && rows < 0:
			button = vt.WheelLeft
		case horizontal:
			button = vt.WheelRight
		case rows < 0:
			button = vt.WheelUp
		}
		for range abs(rows) {
			if out := v.mouse.Encode(vt.MousePress, button, vtMods(ev.Mods), ev.X*v.scale, ev.Y*v.scale); len(out) > 0 {
				t.in.push(append([]byte(nil), out...))
			}
		}
	case horizontal:
		// The program let go of the mouse since: arrows and the scrollback
		// are only vertical.
		return false
	case v.wheelArrows():
		// Full-screen programs scroll with the arrows (mode 1007).
		if v.keys == nil {
			var err error
			if v.keys, err = vt.NewKeyEncoder(); err != nil {
				return false
			}
		}
		v.keys.Sync(t.term, false)
		key := vt.KeyArrowDown
		if rows < 0 {
			key = vt.KeyArrowUp
		}
		for range abs(rows) {
			t.in.push(append([]byte(nil), v.keys.Encode(vt.KeyEvent{Action: vt.KeyPress, Key: key})...))
		}
	default:
		from := t.term.Scrollbar().Offset
		t.term.ScrollBy(rows)
		if smooth && !ev.Precise {
			// A notch glides there: the paint finds the viewport moved
			// as far as the notches asked, and the view lags it.
			v.glide.rows += int(int64(t.term.Scrollbar().Offset) - int64(from))
		}
	}
	return true
}

// wheelTracked reports whether the program takes the wheel as the mouse:
// Shift keeps it for the terminal. t.mu held.
func (v *view) wheelTracked(mods ui.Modifiers) bool {
	return v.t.term.MouseTracking() && mods&ui.Shift == 0
}

// wheelArrows reports whether a full-screen program takes the wheel as
// arrow keys (alternate scroll, mode 1007). t.mu held.
func (v *view) wheelArrows() bool {
	return v.t.term.AltScreen() && v.t.term.Mode(vt.ModeAltScroll)
}

// wheelScrollsBack reports whether the wheel scrolls the scrollback, no
// program taking it, as Options.OnScroll may then.
func (v *view) wheelScrollsBack(mods ui.Modifiers) bool {
	t := v.t
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.term != nil && !v.wheelTracked(mods) && !v.wheelArrows()
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// glideTime is how long a notch of the wheel glides the view.
const glideTime = 150 * time.Millisecond

// glide is how the view slides to where the wheel's notches scrolled the
// scrollback (Options.SmoothScroll): the terminal is there at once, in
// whole rows, and the frame draws the rows lag device pixels below their
// place (above it when negative), a lag that eases to nothing. The gap
// the lag opens shows the rows that just left the viewport.
type glide struct {
	// rows is how far the notches since the last paint moved the
	// viewport, which the paint turns into lag; a move of the viewport
	// other than theirs snaps the view into place.
	rows int
	// from is the lag as the glide began, at at, and lag the frame's,
	// eased from it at now, the frame's time.
	from, lag float32
	at, now   time.Time
	// still tells that the view may not glide: the option is off, or the
	// desktop asks for less motion.
	still bool
	// above and below are the rows that left the viewport by its top and
	// by its bottom, which the gap shows: the last of above is the row
	// above the viewport's first, the first of below the row below its
	// last.
	above, below []rowCache
}

// stop snaps the view into place.
func (g *glide) stop() {
	g.from, g.lag, g.above, g.below = 0, 0, nil, nil
}

// glideFrame eases the lag to the frame's time, and asks for the frames
// the glide takes, which build the view, so that an app drawing at
// AppPlacements follows the rows.
func (v *view) glideFrame(c *ui.Context, smooth bool) {
	g := &v.glide
	g.now = c.Now()
	g.still = !smooth || c.Preferences().ReduceMotion
	if g.still {
		g.stop()
		return
	}
	if g.rows != 0 {
		// This frame's paint begins the glide, which the next goes on with.
		c.AnimationFrame()
	}
	if g.from == 0 {
		return
	}
	f := float32(g.now.Sub(g.at)) / float32(glideTime)
	if f >= 1 {
		g.stop()
		return
	}
	// Fast at first, slowing into place.
	e := 1 - f
	g.lag = g.from * e * e * e
	c.AnimationFrame()
}

// glideMoved follows the viewport's move from prev to now, as the paint
// finds it before it builds the rows again for rows rows: the notches'
// move adds to the lag, up to a screen's height, and the rows that leave
// the viewport go to the edge the gap opens at; any other move, a change
// of the screen's size, or snap, puts the view in place at once. It
// reports whether rows left the viewport's cache, which then builds all
// its rows again.
func (v *view) glideMoved(prev, now vt.Scrollbar, rows int, snap bool) bool {
	g := &v.glide
	wheel := g.rows
	g.rows = 0
	d := int(int64(now.Offset) - int64(prev.Offset))
	resized := len(v.lines) != rows
	switch {
	case d == 0 && wheel == 0 && !snap && !resized:
		return false
	case d != wheel || snap || resized || g.still || v.cellH == 0:
		g.stop()
		return false
	}
	ch := v.cellH
	span := float32(rows * ch)
	lag := min(max(g.lag+float32(d*ch), -span), span)
	if lag == 0 {
		g.stop()
		return false
	}
	need := int(math.Ceil(math.Abs(float64(lag)) / float64(ch)))
	// The rows known, the viewport's and the edges', from the offset of
	// the first: the gap's are those next to the new viewport.
	strip := slices.Concat(g.above, v.lines, g.below)
	first, above := int(prev.Offset)-len(g.above), len(g.above)
	lo, hi := 0, 0
	if lag > 0 {
		hi = int(now.Offset) - first
		lo = max(hi-need, 0)
	} else {
		lo = int(now.Offset) + rows - first
		hi = min(lo+need, len(strip))
	}
	if lo < 0 || hi > len(strip) || lo > hi {
		lo, hi = 0, 0 // the rows next to the viewport are not known
	}
	keep := slices.Clone(strip[lo:hi])
	// The viewport's rows kept are the gap's now: its cache builds them
	// again.
	for i := lo; i < hi; i++ {
		if y := i - above; y >= 0 && y < len(v.lines) {
			v.lines[y] = rowCache{}
		}
	}
	g.above, g.below = nil, nil
	if lag > 0 {
		g.above = keep
	} else {
		g.below = keep
	}
	g.from, g.lag, g.at = lag, lag, g.now
	return true
}

// lagPx is how far below their place the frame draws the rows, in device
// pixels: the glide's lag, at a whole pixel.
func (v *view) lagPx() int { return int(math.Round(float64(v.glide.lag))) }

// shift is lagPx in DIPs.
func (v *view) shift() float32 {
	if v.scale == 0 {
		return 0
	}
	return float32(v.lagPx()) / v.scale
}

// shownRows yields the rows the frame draws, from the top, with their
// rows from the viewport's top: the viewport's, and those a glide shows
// beyond it.
func (v *view) shownRows() iter.Seq2[int, *rowCache] {
	return func(yield func(int, *rowCache) bool) {
		g := &v.glide
		for i := range g.above {
			if !yield(i-len(g.above), &g.above[i]) {
				return
			}
		}
		for y := range v.lines {
			if !yield(y, &v.lines[y]) {
				return
			}
		}
		for i := range g.below {
			if !yield(len(v.lines)+i, &g.below[i]) {
				return
			}
		}
	}
}

// shownRow returns the row y rows from the viewport's top that the frame
// draws, nil where it draws none.
func (v *view) shownRow(y int) *rowCache {
	g := &v.glide
	switch {
	case y < 0:
		if i := len(g.above) + y; i >= 0 {
			return &g.above[i]
		}
	case y < len(v.lines):
		return &v.lines[y]
	case y-len(v.lines) < len(g.below):
		return &g.below[y-len(v.lines)]
	}
	return nil
}

// shiftedText returns what a key types with Shift on a US keyboard.
func shiftedText(k ui.Key, unshifted rune) string {
	for r, key := range shifted {
		if key == k {
			return string(r)
		}
	}
	if 'a' <= unshifted && unshifted <= 'z' {
		return string(unshifted - 'a' + 'A')
	}
	return string(unshifted)
}
