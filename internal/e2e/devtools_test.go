//go:build !js

package e2e

import (
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Page.DevTools calls the DevTools protocol of WebView2's page: a method
// answers its result, a refused one the protocol's message, and
// OnDevToolsEvent hears the events of an enabled domain. Elsewhere it
// reports errors.ErrUnsupported.
func TestPageDevTools(t *testing.T) {
	w := newWindow(t, mygo.WindowOptions{Title: "DevTools", Width: 300, Height: 200})
	p := w.Page()
	p.LoadHTML(`<p id=x>hello</p>`, "")
	waitFor(t, w, `document.getElementById("x") !== null`)
	if runtime.GOOS != "windows" {
		if _, err := p.DevTools("Runtime.evaluate", map[string]any{"expression": "1"}); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("DevTools on %s = %v, want ErrUnsupported", runtime.GOOS, err)
		}
		return
	}

	out, err := p.DevTools("Runtime.evaluate", map[string]any{"expression": `document.getElementById("x").textContent`, "returnByValue": true})
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &r); err != nil || r.Result.Value != "hello" {
		t.Fatalf("Runtime.evaluate = %s, %v; want the text hello", out, err)
	}

	if _, err := p.DevTools("No.suchMethod", nil); err == nil || !strings.Contains(err.Error(), "wasn't found") {
		t.Errorf("an unknown method = %v, want the protocol's message", err)
	}

	logged := make(chan string, 4)
	off := p.OnDevToolsEvent("Runtime.consoleAPICalled", func(params json.RawMessage) {
		var e struct {
			Args []struct {
				Value string `json:"value"`
			} `json:"args"`
		}
		if json.Unmarshal(params, &e) == nil && len(e.Args) > 0 {
			logged <- e.Args[0].Value
		}
	})
	defer off()
	if _, err := p.DevTools("Runtime.enable", nil); err != nil {
		t.Fatal(err)
	}
	mustEval(t, w, `console.log("from the page"), 1`)
	select {
	case s := <-logged:
		if s != "from the page" {
			t.Errorf("console event = %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Error("no Runtime.consoleAPICalled event")
	}
}

// A web view in native UI answers for its own page, not its window's.
func TestWebViewDevTools(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("DevTools is WebView2's")
	}
	var view *mygo.WebView
	w := newWindow(t, mygo.WindowOptions{Width: 300, Height: 200, Content: ui.View(func(c *ui.Context) {
		if view != nil {
			ui.WebView(c, view).Fill()
		}
	})})
	v, err := w.NewWebView(mygo.WebViewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w.Update(func() { view = v })
	p := v.Page()
	p.LoadHTML(`<p id=x>in the web view</p>`, "")
	waitForPage(t, p, `document.getElementById("x") !== null`)
	out, err := p.DevTools("Runtime.evaluate", map[string]any{"expression": `document.getElementById("x").textContent`, "returnByValue": true})
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &r); err != nil || r.Result.Value != "in the web view" {
		t.Fatalf("Runtime.evaluate = %s, %v; want the web view's text", out, err)
	}
}
