//go:build windows && (amd64 || arm64)

package windows

import (
	"log"
	"slices"
	"unsafe"
)

// The Chrome DevTools Protocol of a web view's page, which WebView2
// speaks (platform.DevToolsWindow): calls through devtools, and events
// through one receiver of each event name, which the listeners share.

// cdpEvent is the receiver of an event name and its listeners.
type cdpEvent struct {
	subscribed bool
	listeners  []*func(string)
}

// DevTools calls method once the web view exists.
func (w *window) DevTools(method, params string, cb func(string, error)) {
	if params == "" {
		params = "{}"
	}
	w.withWebViewOr(func() {
		w.devtools(method, params, func(answer string, err error) {
			if err != nil {
				cb("", devtoolsFailure(method, answer, err))
				return
			}
			cb(answer, nil)
		})
	}, func(err error) { cb("", err) })
}

// OnDevToolsEvent adds fn to the listeners of name, subscribing to it
// the first time, once the web view exists. Removing fn leaves the
// subscription, which ends with the web view.
func (w *window) OnDevToolsEvent(name string, fn func(string)) (off func()) {
	if w.cdpEvents == nil {
		w.cdpEvents = map[string]*cdpEvent{}
	}
	e := w.cdpEvents[name]
	if e == nil {
		e = &cdpEvent{}
		w.cdpEvents[name] = e
	}
	l := &fn
	e.listeners = append(e.listeners, l)
	if !e.subscribed {
		e.subscribed = true
		w.withWebView(func() { w.subscribeDevTools(name, e) })
	}
	return func() {
		e.listeners = slices.DeleteFunc(e.listeners, func(x *func(string)) bool { return x == l })
	}
}

// subscribeDevTools has the web view raise name to e's listeners.
func (w *window) subscribeDevTools(name string, e *cdpEvent) {
	var receiver uintptr
	if hr := comCall(w.webview, wvGetDevToolsProtocolEventReceiver, uintptr(unsafe.Pointer(u16(name))), uintptr(unsafe.Pointer(&receiver))); failed(hr) || receiver == 0 {
		log.Print(hresultError("subscribing to "+name, hr))
		return
	}
	var tok int64
	withHandler(func(_, args uintptr) {
		var p uintptr
		if failed(comCall(args, cdpEventArgsGetParameterObjectAsJSON, uintptr(unsafe.Pointer(&p)))) {
			return
		}
		params := takeWstr(p)
		for _, l := range slices.Clone(e.listeners) {
			(*l)(params)
		}
	}, func(h uintptr) uintptr {
		return comCall(receiver, cdpReceiverAddEventReceived, h, uintptr(unsafe.Pointer(&tok)))
	})
	release(receiver) // the web view keeps the handler
}
