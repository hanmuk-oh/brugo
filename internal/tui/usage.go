package tui

// What brugo itself costs, at the right of the status line. It is read every few seconds and
// the screen is only drawn again when what it says changed.

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

const usageEvery = 5 * time.Second

type usageMeter struct {
	text string
	cpu  time.Duration
	at   time.Time
}

// usageText is memory in MB and processor use in whole percent of one core, "" where the system
// isn't measured. since is 0 on the first reading, which has no processor figure.
func usageText(memory uint64, used, since time.Duration) string {
	if memory == 0 {
		return ""
	}
	s := fmt.Sprintf("%d MB", (memory+1<<19)>>20)
	if since > 0 {
		s += fmt.Sprintf(" · CPU %.0f%%", max(float64(used)/float64(since)*100, 0))
	}
	return s
}

// sample takes a reading and returns what to show.
func (u *usageMeter) sample(memory uint64, cpu time.Duration, now time.Time) string {
	var used, since time.Duration
	if !u.at.IsZero() {
		used, since = cpu-u.cpu, now.Sub(u.at)
	}
	u.cpu, u.at = cpu, now
	return usageText(memory, used, since)
}

// watchUsage reads the figures until the program ends.
func (m *Model) watchUsage() {
	var meter usageMeter
	shown := ""
	for {
		if s := meter.sample(runner.ResidentMemory(), runner.CPUTime(), time.Now()); s != shown {
			shown = s
			m.post(func() { m.usage = s })
		}
		time.Sleep(usageEvery)
	}
}

// footer is the status line, w wide: the message or the key hints, and the usage where there is
// room. Hints make room by losing keys from before the last two; a message is never cut for it.
func (m *Model) footer(message string, w int) string {
	left := " " + clean(message)
	usage := m.usage
	// Where both don't fit, the CPU figure goes before any shortcut does.
	if lipgloss.Width(left)+lipgloss.Width(usage)+2 > w {
		usage, _, _ = strings.Cut(usage, " · ")
	}
	// The version goes in the corner, after the usage, where it fits.
	if ver := versionShort(); usage == "" {
		usage = ver
	} else if lipgloss.Width(left)+lipgloss.Width(usage)+lipgloss.Width(ver)+6 <= w {
		usage += "  " + ver
	}
	room := w - lipgloss.Width(usage) - 2
	const tail = "  ^P palette  ^Q quit"
	if head, ok := strings.CutSuffix(left, tail); ok && usage != "" {
		for lipgloss.Width(head+tail) > room {
			i := strings.LastIndex(head, "  ")
			if i < 0 {
				break
			}
			head = head[:i]
		}
		left = head + tail
	}
	if usage == "" || lipgloss.Width(left) > room {
		return muted.Render(cut(left, w))
	}
	return muted.Render(pad(left, room) + " " + usage)
}
