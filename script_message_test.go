package mygo

import "testing"

// A page's message handlers go to the backend that registers them, and
// what a page posts to them reaches OnScriptMessage, until the listener
// is taken off.
func TestWebViewScriptMessages(t *testing.T) {
	show := true
	_, v, _, fv := webViewWindowOpts(t, &show, WebViewOptions{Page: PageOptions{MessageHandlers: []string{"stencil", "stencilFrame"}}})
	if got := fv.Opts.MessageHandlers; len(got) != 2 || got[0] != "stencil" || got[1] != "stencilFrame" {
		t.Fatalf("the backend was given the handlers %q", got)
	}
	var got []ScriptMessage
	off := v.Page().OnScriptMessage(func(m *ScriptMessage) { got = append(got, *m) })
	onMain(func() { fv.H.ScriptMessage("stencilFrame", "0.1") })
	if len(got) != 1 || got[0] != (ScriptMessage{Handler: "stencilFrame", Body: "0.1"}) {
		t.Errorf("OnScriptMessage heard %+v", got)
	}
	off()
	onMain(func() { fv.H.ScriptMessage("stencil", "again") })
	if len(got) != 1 {
		t.Errorf("a listener taken off still heard %+v", got)
	}
}
