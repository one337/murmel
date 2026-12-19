// Package devicelist asks the sound system for its devices without holding
// up the main loop: a sound system that does not answer blocks the
// question for half a minute.
package devicelist

import (
	"context"
	"log/slog"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
)

const (
	// Patience is how long the sound system may take to answer before the
	// user is told that it does not.
	Patience = 2 * time.Second
	// Retry is the pause before a sound system that failed is asked again.
	Retry = 5 * time.Second
)

// Follow is Ask, repeated whenever b announces that devices came or went,
// until ctx is done. Call it on the main loop and cancel ctx there, too.
func Follow(ctx context.Context, b *bus.Bus, audio device.Opener, show func(*device.List)) {
	asking, stop := context.WithCancel(ctx)
	Ask(asking, audio, show)
	bus.SubscribeCtx(ctx, b, func(bus.SoundDevicesChanged) {
		stop() // an answer still under way may be older than the change
		asking, stop = context.WithCancel(ctx)
		Ask(asking, audio, show)
	})
}

// Ask asks audio for its devices and calls show on the main loop with the
// answer. When there is none within Patience, or the question fails, show
// gets nil once; the list follows as soon as the sound system answers.
// After ctx is done show is not called any more. Call it on the main loop
// and cancel ctx there, too.
func Ask(ctx context.Context, audio device.Opener, show func(*device.List)) {
	go ask(ctx, audio, Patience, Retry, func(list *device.List) {
		glib.IdleAdd(func() {
			if ctx.Err() == nil {
				show(list)
			}
		})
	})
}

// ask is Ask with its times; show is called on ask's goroutine.
func ask(ctx context.Context, audio device.Opener, patience, retry time.Duration, show func(*device.List)) {
	silent := false // told that there is no answer
	noAnswer := func() {
		if !silent {
			silent = true
			show(nil)
		}
	}
	for {
		// The question may outlast ctx; it then holds nothing but the
		// channel.
		answer := make(chan *device.List, 1)
		go func() {
			list, err := audio.Devices()
			if err != nil {
				slog.Info("listing the sound devices failed", "err", err)
				list = nil
			}
			answer <- list
		}()
		late := time.NewTimer(patience)
		var list *device.List
		select {
		case <-ctx.Done():
			late.Stop()
			return
		case list = <-answer:
			late.Stop()
		case <-late.C:
			noAnswer()
			select {
			case <-ctx.Done():
				return
			case list = <-answer:
			}
		}
		if list != nil {
			show(list)
			return
		}
		noAnswer()
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
	}
}
