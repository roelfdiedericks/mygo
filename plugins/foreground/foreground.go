// Package foreground keeps an Android app running, and online, while the user
// is in other apps: a foreground service, which shows a notification for as
// long as it runs. Android 15 and later otherwise block an app's network a few
// seconds after it leaves the screen, which ends its connections, as an ssh
// client's. Elsewhere Start reports errors.ErrUnsupported.
//
//	foreground.OnAction(disconnect)
//	err := foreground.Start(ctx, foreground.Options{
//		Title: "Connected to 2 hosts", Action: "Disconnect",
//	})
//
// Start it while the app shows: Android refuses one that starts in the
// background. Starting it again changes its notification. The app's manifest
// declares the service of special use, which Google Play asks apps to explain.
package foreground

import (
	"context"
	"errors"
	"runtime"

	"github.com/egoist/mygo"
)

const pluginID = "foreground"

// Options are what the notification shows.
type Options struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	// Action is the label of the notification's button, which calls the
	// OnAction handlers; none when "".
	Action string `json:"action"`
}

func plugin() (*mygo.NativePlugin, error) {
	p := mygo.Native(pluginID)
	if runtime.GOOS != "android" || !p.Available() {
		return nil, errors.ErrUnsupported
	}
	return p, nil
}

// Start starts the foreground service, or changes its notification. On
// Android 13 and later it asks the user, the first time, to allow
// notifications: without them the service still runs.
func Start(ctx context.Context, o Options) error {
	p, err := plugin()
	if err != nil {
		return err
	}
	return p.Call(ctx, "start", o, nil)
}

// Stop stops the foreground service, and its notification goes.
func Stop(ctx context.Context) error {
	p, err := plugin()
	if err != nil {
		return err
	}
	return p.Call(ctx, "stop", nil, nil)
}

// OnAction calls fn on the main thread when the user presses the
// notification's button.
func OnAction(fn func()) (off func()) {
	return mygo.Native(pluginID).On("action", func([]byte) { fn() })
}
