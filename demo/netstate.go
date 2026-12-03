package main

import (
	"context"
	"net/http"
	"time"

	"github.com/egoist/mygo"
)

// netState is what the network section of 我的 shows: what the system says
// about the connection, and the results of the last test.
type netState struct {
	known, online, metered bool
	running                bool
	results                []probeResult
	at                     time.Time
}

// setNetwork records the system's status, as the platform reports it.
func (a *app) setNetwork(st mygo.NetworkStatus) {
	a.net.known, a.net.online, a.net.metered = true, st.Online, st.Metered
	if a.win != nil {
		a.win.Update(func() {})
	}
}

// testNetwork asks the three probes at once, off the main thread, and shows
// what they answered. A finger may press it again once they are done.
func (a *app) testNetwork() {
	if a.net.running {
		return
	}
	a.net.running = true
	a.tap(mygo.Haptics.Light)
	update := func(results []probeResult) {
		a.net.running = false
		a.net.results = results
		a.net.at = time.Now()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		results := runProbes(ctx, &http.Client{Timeout: 10 * time.Second}, defaultProbes)
		if a.win != nil {
			a.win.Update(func() { update(results) })
			return
		}
		update(results)
	}()
}
