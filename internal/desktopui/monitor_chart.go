package desktopui

import (
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

const monitorWindow = time.Minute

// Keep only the three graph values, not prior process and mount lists.
type monitorPoint struct {
	at       time.Time
	cpu      float64
	received float64
	sent     float64
}

func (panel *monitorPanel) record(s sshproxy.ServerStats) {
	if panel.paused.Load() || !s.Time.After(panel.sample.Time) {
		panel.alerts = [2]monitorAlert{}
		return
	}
	if s.Uptime < panel.sample.Uptime {
		panel.history = nil
		panel.alerts = [2]monitorAlert{}
	}
	panel.alerts[alertCPU].record(s.Time, s.CPU)
	memory := -1.0
	if s.MemoryTotal > 0 {
		memory = 100 * float64(s.MemoryUsed) / float64(s.MemoryTotal)
	}
	panel.alerts[alertMemory].record(s.Time, memory)
	panel.sample = s
	for len(panel.history) > 0 && s.Time.Sub(panel.history[0].at) > monitorWindow {
		panel.history = panel.history[1:]
	}
	panel.history = append(panel.history, monitorPoint{
		at: s.Time, cpu: s.CPU,
		received: float64(s.ReceivedPerSecond), sent: float64(s.SentPerSecond),
	})
}

func monitorChart(c *ui.Context, history []monitorPoint, network bool) {
	palette := colors(c)
	ui.Box(c).Height(60).FillWidth().DrawOver(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 4 || r.H <= 4 {
			return
		}
		r.X, r.Y, r.W, r.H = r.X+2, r.Y+2, r.W-4, r.H-4
		var grid ui.Path
		grid.Dash(0, 3, 5)
		for i := range 3 {
			y := r.Y + float32(i)*r.H/2
			grid.MoveTo(r.X, y).LineTo(r.X+r.W, y)
		}
		p.StrokePath(&grid, 1, palette.Divider)
		if len(history) == 0 {
			return
		}
		if !network {
			plotMonitorSeries(p, r, history, 100, palette.AccentText, func(v monitorPoint) float64 { return v.cpu })
			return
		}
		// Throughput series share a vertical scale so they can be compared.
		peak := 1.0
		for _, v := range history {
			peak = max(peak, v.received, v.sent)
		}
		plotMonitorSeries(p, r, history, peak, palette.Success, func(v monitorPoint) float64 { return v.received })
		plotMonitorSeries(p, r, history, peak, palette.AccentText, func(v monitorPoint) float64 { return v.sent })
	})
}

func plotMonitorSeries(p *ui.Painter, r ui.Rect, history []monitorPoint, peak float64, color ui.Color, value func(monitorPoint) float64) {
	last := history[len(history)-1].at
	span := max(last.Sub(history[0].at), monitorInterval)
	bottom := r.Y + r.H
	var line, area ui.Path
	var drawing bool
	for i, point := range history {
		v := value(point)
		// A missing delta (first sample, counter reset or resume) breaks the line.
		if v < 0 {
			continue
		}
		x := r.X + r.W*(1-float32(last.Sub(point.at))/float32(span))
		y := bottom - r.H*float32(min(1, v/peak))
		if !drawing {
			line.MoveTo(x, y)
			area.MoveTo(x, bottom)
		} else {
			line.LineTo(x, y)
		}
		area.LineTo(x, y)
		drawing = i+1 < len(history) && value(history[i+1]) >= 0
		if !drawing {
			area.LineTo(x, bottom).Close()
			p.Fill(ui.Rect{X: x - 2, Y: y - 2, W: 4, H: 4}, color, 2)
		}
	}
	p.FillPathGradient(&area, ui.LinearGradient{From: color.Alpha(.20), To: color.Alpha(.02), Angle: 180})
	p.StrokePath(&line, 1.5, color)
}
