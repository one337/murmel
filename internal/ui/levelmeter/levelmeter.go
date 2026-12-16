// Package levelmeter is the microphone level meter with the activation
// threshold handle, shown in the status bar's threshold popover and in
// the preferences. While Murmel is connected it shows the voice engine's
// levels (bus.InputLevel); otherwise it runs a microphone test on the
// selected input device.
package levelmeter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/apm"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/audio/levelmon"
	"github.com/one337/murmel/internal/audio/pipeline"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/weakref"
)

const (
	trackHeight = 10.0
	knobRadius  = 8.0
	areaHeight  = 2*knobRadius + 8
	// clipFraction marks the red zone: −3 dBFS and louder.
	clipFraction = 0.95
	// releasePerUpdate is how far the bar falls per reading (~30 ms):
	// fast attack, smooth release.
	releasePerUpdate = 0.025
	peakHold         = 1200 * time.Millisecond
	// busQuiet is how long without engine levels before the meter starts
	// its own microphone test.
	busQuiet = 600 * time.Millisecond
	dbStep   = 1.0 / 60 // one dB on the meter scale
)

// Meter is the level meter widget. It lives as long as its root widget
// (weakref.Owned) and holds that only weakly; the closures of its widgets
// reach it through a weak pointer.
type Meter struct {
	self  weak.Pointer[Meter]
	root  weakref.Ref[*gtk.Box]
	area  *gtk.DrawingArea
	value *gtk.Label
	state *gtk.Label
	// Invisible swatches whose style colours the meter paints with.
	accent, success, failure, edge *gtk.Box

	st    settings.Settings
	b     *bus.Bus
	audio device.Opener

	level, peak float64 // meter fractions
	peakAt      time.Time
	clipAt      time.Time
	threshold   float64

	cancel   context.CancelFunc
	unwatch  func()
	poll     glib.SourceHandle
	lastBus  time.Time
	mon      *levelmon.Monitor
	starting bool // a microphone test is being opened
	// notAllowed: the microphone may not be used; the test is not tried
	// again until the meter shows anew or the microphone was allowed
	// (asking would only ask again).
	notAllowed bool
	monGen     int // invalidates monitor starts that finish too late
	// onNotAllowed is told whether the meter lacks a level because the
	// microphone is not allowed.
	onNotAllowed func(bool)
}

// New builds a meter bound to the vad-threshold setting. Without a
// connection it tests the microphone, opened through audio.
func New(st settings.Settings, b *bus.Bus, audio device.Opener) *Meter {
	m := &Meter{st: st, b: b, audio: audio, threshold: st.VADThreshold()}

	m.area = gtk.NewDrawingArea()
	m.area.SetContentHeight(int(areaHeight))
	m.area.SetHExpand(true)
	m.area.SetFocusable(true)
	m.area.SetCursorFromName("pointer")
	m.area.SetTooltipText(i18n.Tr("Drag the handle to set the activation threshold: speech louder than the handle is transmitted. Arrow keys move it by 1 dB."))
	root := gtk.NewBox(gtk.OrientationVertical, 2)
	m.root = weakref.New(root)
	m.self = weakref.Owned(root, m)
	ws := m.self
	m.area.SetDrawFunc(func(area *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		if m := ws.Value(); m != nil {
			m.draw(area, cr, width, height)
		}
	})

	drag := gtk.NewGestureDrag()
	drag.ConnectDragBegin(func(x, _ float64) {
		if m := ws.Value(); m != nil {
			m.area.GrabFocus()
			m.setThreshold(m.fractionAt(x))
		}
	})
	dragRef := weakref.New(drag)
	drag.ConnectDragUpdate(func(dx, _ float64) {
		m := ws.Value()
		drag, ok := dragRef.Get()
		if m == nil || !ok {
			return
		}
		if x, _, ok := drag.StartPoint(); ok {
			m.setThreshold(m.fractionAt(x + dx))
		}
	})
	m.area.AddController(drag)

	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
		m := ws.Value()
		if m == nil {
			return false
		}
		switch keyval {
		case gdk.KEY_Left, gdk.KEY_Down:
			m.setThreshold(m.threshold - dbStep)
		case gdk.KEY_Right, gdk.KEY_Up:
			m.setThreshold(m.threshold + dbStep)
		case gdk.KEY_Page_Down:
			m.setThreshold(m.threshold - 5*dbStep)
		case gdk.KEY_Page_Up:
			m.setThreshold(m.threshold + 5*dbStep)
		case gdk.KEY_Home:
			m.setThreshold(0)
		case gdk.KEY_End:
			m.setThreshold(1)
		default:
			return false
		}
		return true
	})
	m.area.AddController(keys)
	focus := gtk.NewEventControllerFocus()
	redraw := func() {
		if m := ws.Value(); m != nil {
			m.area.QueueDraw()
		}
	}
	focus.ConnectEnter(redraw)
	focus.ConnectLeave(redraw)
	m.area.AddController(focus)

	scale := gtk.NewCenterBox()
	scale.SetStartWidget(scaleLabel("−60 dB"))
	scale.SetCenterWidget(scaleLabel("−30 dB"))
	scale.SetEndWidget(scaleLabel("0 dB"))

	m.value = gtk.NewLabel("")
	m.value.SetXAlign(0)
	m.value.SetHExpand(true)
	m.value.AddCSSClass("numeric")
	m.state = gtk.NewLabel("")
	m.state.SetXAlign(1)
	m.state.AddCSSClass("dimmed")
	m.state.AddCSSClass("numeric")
	info := gtk.NewBox(gtk.OrientationHorizontal, 6)
	info.Append(m.value)
	info.Append(m.state)

	root.AddCSSClass("level-meter")
	root.Append(m.area)
	root.Append(scale)
	root.Append(info)
	m.accent = swatch(root, "meter-accent")
	m.success = swatch(root, "meter-success")
	m.failure = swatch(root, "meter-error")
	m.edge = swatch(root, "meter-edge")
	// The drawing's own style does not change with the accent colour or
	// high contrast (a switch to dark changes its text colour and redraws
	// it anyway): while shown, those redraw it.
	var styleWatch []coreglib.SignalHandle
	sm := adw.StyleManagerGetDefault()
	root.ConnectMap(func() {
		for _, prop := range []string{"accent-color-rgba", "high-contrast"} {
			styleWatch = append(styleWatch, sm.NotifyProperty(prop, redraw))
		}
	})
	root.ConnectUnmap(func() {
		for _, h := range styleWatch {
			sm.HandlerDisconnect(h)
		}
		styleWatch = nil
	})
	root.ConnectMap(func() {
		if m := ws.Value(); m != nil {
			m.start()
		}
	})
	root.ConnectUnmap(func() {
		if m := ws.Value(); m != nil {
			m.stop()
		}
	})
	m.updateLabels()
	return m
}

// swatch adds an invisible box with class to root: its style colour is a
// colour the meter paints with (style.css), which follows the accent
// colour, the dark style and high contrast.
func swatch(root *gtk.Box, class string) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	b.AddCSSClass(class)
	b.SetVisible(false)
	root.Append(b)
	return b
}

// rgb is w's style colour.
func rgb(w *gtk.Box) (r, g, b float64) {
	c := w.Color()
	if c == nil {
		return 0.5, 0.5, 0.5
	}
	return float64(c.Red()), float64(c.Green()), float64(c.Blue())
}

// Root returns the widget to pack (nil once it no longer exists).
func (m *Meter) Root() *gtk.Box {
	root, _ := m.root.Get()
	return root
}

// OnNotAllowed calls f with true when the meter has no level because the
// microphone is not allowed, and with false once that is over. f must not
// hold the meter's widgets or their ancestors.
func (m *Meter) OnNotAllowed(f func(notAllowed bool)) { m.onNotAllowed = f }

func (m *Meter) reportNotAllowed(notAllowed bool) {
	if m.onNotAllowed != nil {
		m.onNotAllowed(notAllowed)
	}
}

func scaleLabel(text string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass("caption")
	l.AddCSSClass("dimmed")
	l.AddCSSClass("numeric")
	return l
}

// --- level source ---------------------------------------------------------

func (m *Meter) start() {
	var ctx context.Context
	ctx, m.cancel = context.WithCancel(context.Background())
	m.lastBus = time.Time{}
	m.notAllowed = false
	bus.SubscribeCtx(ctx, m.b, func(ev bus.InputLevel) {
		m.lastBus = time.Now()
		m.stopMonitor()
		m.reportNotAllowed(false)
		m.feed(ev.LevelDB, ev.Clipping)
	})
	bus.SubscribeCtx(ctx, m.b, func(bus.AudioPermissionGranted) { m.notAllowed = false })
	m.unwatch = m.st.ConnectChanged(func(key string) {
		if key == "vad-threshold" {
			if t := m.st.VADThreshold(); t != m.threshold {
				m.threshold = t
				m.updateLabels()
				m.area.QueueDraw()
			}
		}
	})
	m.poll = glib.TimeoutAdd(uint(busQuiet/time.Millisecond), func() bool {
		if m.mon == nil && !m.starting && !m.notAllowed && time.Since(m.lastBus) > busQuiet {
			m.startMonitor()
		}
		return true
	})
}

func (m *Meter) stop() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.unwatch != nil {
		m.unwatch()
		m.unwatch = nil
	}
	if m.poll != 0 {
		glib.SourceRemove(m.poll)
		m.poll = 0
	}
	m.monGen++
	m.stopMonitor()
}

// startMonitor opens the microphone test off the main loop (opening the
// device blocks briefly) and adopts it unless the meter was hidden or the
// engine's levels arrived meanwhile.
func (m *Meter) startMonitor() {
	m.monGen++
	gen := m.monGen
	dev := m.st.AudioInputDevice()
	// The test applies the same noise suppression as the voice engine, so
	// it shows what voice detection would see.
	var process func([]int16)
	if level := m.st.NoiseSuppression(); level > 0 {
		if proc, err := apm.New(apm.ForLevel(level)); err == nil {
			process = func(f []int16) { _ = proc.Process(f) }
		}
	}
	m.starting = true
	audio := device.WithStreamNames(m.audio, MonitorStream(), "")
	go func() {
		mon, err := levelmon.Start(audio, dev, process, func(l levelmon.Level) {
			glib.IdleAdd(func() {
				if gen == m.monGen {
					m.feed(l.DB, l.Clipping)
				}
			})
		})
		glib.IdleAdd(func() {
			if gen == m.monGen {
				m.starting = false
			}
			if err != nil {
				if gen == m.monGen {
					if errors.Is(err, device.ErrCaptureNotAllowed) {
						// As the hint at the microphone button says.
						m.state.SetText(i18n.Tr("Microphone Not Allowed"))
						m.notAllowed = true
					} else {
						m.state.SetText(i18n.Tr("No microphone"))
					}
					m.reportNotAllowed(m.notAllowed)
				}
				return
			}
			if gen != m.monGen {
				go mon.Stop()
				return
			}
			m.mon = mon
			m.reportNotAllowed(false)
		})
	}()
}

func (m *Meter) stopMonitor() {
	if m.starting {
		m.starting = false
		m.monGen++ // the start in flight discards its monitor
	}
	if m.mon == nil {
		return
	}
	mon := m.mon
	m.mon = nil
	m.monGen++
	go mon.Stop()
}

// --- state ----------------------------------------------------------------

func (m *Meter) feed(db float64, clipping bool) {
	f := pipeline.LevelFraction(db)
	m.level = max(f, m.level-releasePerUpdate)
	now := time.Now()
	if f >= m.peak || now.Sub(m.peakAt) > peakHold {
		m.peak, m.peakAt = f, now
	}
	if clipping {
		m.clipAt = now
	}
	m.updateLabels()
	m.area.QueueDraw()
}

func (m *Meter) setThreshold(x float64) {
	x = math.Round(min(1, max(0, x))/dbStep) * dbStep // whole dB
	if x == m.threshold {
		return
	}
	m.threshold = x
	m.st.SetVADThreshold(x)
	m.updateLabels()
	m.area.QueueDraw()
}

func (m *Meter) fractionAt(x float64) float64 {
	left, width := m.track()
	return (x - left) / width
}

// track returns the horizontal extent of the meter track: inset by the
// knob radius so the handle stays fully visible at both ends.
func (m *Meter) track() (left, width float64) {
	w := float64(m.area.Width())
	return knobRadius, max(1, w-2*knobRadius)
}

func (m *Meter) updateLabels() {
	m.value.SetText(fmt.Sprintf(i18n.Tr("Threshold: %d dB"), int(math.Round(pipeline.ThresholdDB(m.threshold)))))
	switch {
	case time.Since(m.clipAt) < peakHold:
		m.state.SetText(i18n.Tr("Too loud"))
	case m.level >= m.threshold && m.level > 0:
		m.state.SetText(i18n.Tr("Speech detected"))
	case m.level > 0:
		m.state.SetText(i18n.Tr("Below threshold"))
	default:
		m.state.SetText("")
	}
}

// --- drawing --------------------------------------------------------------

func (m *Meter) draw(area *gtk.DrawingArea, cr *cairo.Context, width, height int) {
	left, tw := m.track()
	mid := float64(height) / 2
	top := mid - trackHeight/2

	fg := area.Color()
	r, g, b := 0.5, 0.5, 0.5
	if fg != nil {
		r, g, b = float64(fg.Red()), float64(fg.Green()), float64(fg.Blue())
	}
	setFG := func(a float64) { cr.SetSourceRGBA(r, g, b, a) }

	// Track and scale ticks every 10 dB.
	setFG(0.10)
	roundedRect(cr, left, top, tw, trackHeight, trackHeight/2)
	cr.Fill()
	setFG(0.25)
	for i := 0; i <= 6; i++ {
		x := math.Round(left+tw*float64(i)/6) + 0.5
		cr.MoveTo(x, top+trackHeight+2)
		cr.LineTo(x, top+trackHeight+5)
	}
	cr.SetLineWidth(1)
	cr.Stroke()

	// Level: grey below the threshold, green above, red in the clip zone.
	clipX := left + tw*clipFraction
	thrX := left + tw*m.threshold
	lvX := left + tw*m.level
	cr.Save()
	roundedRect(cr, left, top, tw, trackHeight, trackHeight/2)
	cr.Clip()
	if lvX > left {
		setFG(0.40)
		cr.Rectangle(left, top, min(lvX, thrX)-left, trackHeight)
		cr.Fill()
		if lvX > thrX {
			sr, sg, sb := rgb(m.success)
			cr.SetSourceRGBA(sr, sg, sb, 1)
			cr.Rectangle(thrX, top, min(lvX, clipX)-thrX, trackHeight)
			cr.Fill()
		}
		if lvX > clipX {
			er, eg, eb := rgb(m.failure)
			cr.SetSourceRGBA(er, eg, eb, 1)
			cr.Rectangle(clipX, top, lvX-clipX, trackHeight)
			cr.Fill()
		}
	}
	// Peak hold.
	if m.peak > 0 {
		px := math.Round(left + tw*m.peak)
		setFG(0.6)
		cr.Rectangle(px-1, top, 2, trackHeight)
		cr.Fill()
	}
	cr.Restore()

	// Threshold handle: a line across the track and a round knob.
	ar, ag, ab := rgb(m.accent)
	cr.SetSourceRGBA(ar, ag, ab, 1)
	cr.Rectangle(math.Round(thrX)-1, top-3, 2, trackHeight+6)
	cr.Fill()
	cr.Arc(thrX, mid, knobRadius-1, 0, 2*math.Pi)
	cr.SetSourceRGBA(ar, ag, ab, 1)
	cr.FillPreserve()
	gr, gg, gb := rgb(m.edge)
	cr.SetSourceRGBA(gr, gg, gb, 1)
	cr.SetLineWidth(2)
	cr.Stroke()
	if area.HasFocus() {
		cr.Arc(thrX, mid, knobRadius+2, 0, 2*math.Pi)
		cr.SetSourceRGBA(ar, ag, ab, 0.5)
		cr.SetLineWidth(2)
		cr.Stroke()
	}
}

func roundedRect(cr *cairo.Context, x, y, w, h, r float64) {
	r = min(r, min(w, h)/2)
	cr.NewPath()
	cr.Arc(x+w-r, y+r, r, -math.Pi/2, 0)
	cr.Arc(x+w-r, y+h-r, r, 0, math.Pi/2)
	cr.Arc(x+r, y+h-r, r, math.Pi/2, math.Pi)
	cr.Arc(x+r, y+r, r, math.Pi, 3*math.Pi/2)
	cr.ClosePath()
}

// MonitorStream is the name of the microphone stream a level display
// opens, as the system's volume controls show it.
func MonitorStream() string {
	// TRANSLATORS: Name of Murmel's sound stream in the system's volume
	// controls, while a level display listens to the microphone.
	return i18n.Tr("Microphone level")
}
