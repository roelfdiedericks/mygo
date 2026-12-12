package mygo

import (
	"encoding/json"
	"errors"

	"github.com/egoist/mygo/internal/platform"
)

// DevTools calls a method of the Chrome DevTools Protocol on the page,
// with params marshalled as JSON (nil for none), and returns its result,
// a JSON object:
//
//	shot, err := page.DevTools("Page.captureScreenshot", map[string]any{"format": "png"})
//
// The page is Chromium's on Windows, WebView2's, which speaks the whole
// protocol (Input, Runtime, Page, Network, Emulation…), as a program
// driving it through a debugging port would, but without one: only the
// app reaches it. Elsewhere it reports errors.ErrUnsupported. A method
// the page refuses reports the protocol's message. It waits for the
// answer, and may be called from any goroutine.
func (p *Page) DevTools(method string, params any) (json.RawMessage, error) {
	if p.w.content {
		return nil, errNoPage
	}
	args := "{}"
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		args = string(b)
	}
	type result struct {
		out string
		err error
	}
	ch := make(chan result, 1)
	p.w.do(func(n platform.Window) {
		d, ok := devToolsOf(n)
		if !ok {
			deliver(ch, result{err: errors.ErrUnsupported})
			return
		}
		d.DevTools(method, args, func(out string, err error) { deliver(ch, result{out, err}) })
	})
	if p.w.IsDestroyed() {
		return nil, errDestroyed
	}
	r := await(ch)
	if r.err != nil {
		return nil, r.err
	}
	return json.RawMessage(r.out), nil
}

// OnDevToolsEvent calls fn on the main thread with the parameters of each
// Chrome DevTools Protocol event name the page raises, as
// "Page.javascriptDialogOpening", after the domain that raises it is
// enabled (Page.enable…, through DevTools). It does nothing where the
// page has no DevTools protocol (DevTools).
func (p *Page) OnDevToolsEvent(name string, fn func(params json.RawMessage)) (off func()) {
	var native func()
	p.w.do(func(n platform.Window) {
		if d, ok := devToolsOf(n); ok {
			native = d.OnDevToolsEvent(name, func(s string) { fn(json.RawMessage(s)) })
		}
	})
	return func() {
		p.w.do(func(platform.Window) {
			if native != nil {
				native()
				native = nil
			}
		})
	}
}

// devToolsOf is the DevTools protocol of a page's native window: for a
// web view in native UI, the web view's, not its host window's.
func devToolsOf(n platform.Window) (platform.DevToolsWindow, bool) {
	if v, ok := n.(*webViewNative); ok {
		d, ok := v.web.(platform.DevToolsWindow)
		return d, ok
	}
	d, ok := n.(platform.DevToolsWindow)
	return d, ok
}
