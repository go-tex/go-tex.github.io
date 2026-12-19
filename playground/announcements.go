// Copyright (c) the go-tex authors.
// SPDX-License-Identifier: BSD-3-Clause

package playground

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-widgets/mvvm"
	"github.com/go-widgets/painter"
	"github.com/go-widgets/toolkit"
)

// This file is the playground's ANNOUNCEMENTS zone: short notices shown under the
// brand line in the topZone, each dismissible. Their CONTENT is never written in
// Go — it is a data file served with the site (static/announcements.json, fetched
// by the page and handed to [State.SetAnnouncementsJSON]), so a notice is edited
// and shipped without rebuilding the wasm.
//
// The file is untrusted-ish input (a CDN or a bad deploy could serve anything), so
// it is bounded and refused WHOLE rather than trimmed: a refused file leaves the
// current list (and the boot) untouched, and the caller is told why.
//
// Boot notices (the sample repository or the git client failing) are a different
// surface — they are drawn in the workspace sidebar (see sidebar.go), below this
// band, so an announcement can never hide one.

// Bounds on the announcements file. Generous for the intended use (a few
// sentences), small enough that a hostile file cannot grow the band without end.
const (
	maxAnnouncementsFileBytes = 16 << 10
	maxAnnouncements          = 5
	maxAnnouncementIDLen      = 64
	maxAnnouncementTextRunes  = 700
)

// Announcement is one notice: a stable id (what a dismissal is remembered by) and
// the text shown.
type Announcement struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// announcementsFile is the on-disk shape: {"announcements":[{"id":…,"text":…}]}.
type announcementsFile struct {
	Announcements []Announcement `json:"announcements"`
}

// ParseAnnouncements decodes and validates an announcements file. Any violation of
// the bounds (size, count, id charset/length, text length, duplicates, control
// characters, invalid UTF-8) refuses the whole file.
func ParseAnnouncements(data []byte) ([]Announcement, error) {
	if len(data) > maxAnnouncementsFileBytes {
		return nil, fmt.Errorf("announcements file is %d bytes, over the %d limit", len(data), maxAnnouncementsFileBytes)
	}
	// encoding/json silently turns invalid UTF-8 into U+FFFD, so refuse it on the raw bytes.
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("announcements file is not valid UTF-8")
	}
	var f announcementsFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("announcements file: %w", err)
	}
	if len(f.Announcements) > maxAnnouncements {
		return nil, fmt.Errorf("announcements file lists %d notices, over the %d limit", len(f.Announcements), maxAnnouncements)
	}
	seen := map[string]bool{}
	for i, a := range f.Announcements {
		if err := validAnnouncementID(a.ID); err != nil {
			return nil, fmt.Errorf("announcement %d: %w", i, err)
		}
		if seen[a.ID] {
			return nil, fmt.Errorf("announcement %d: duplicate id %q", i, a.ID)
		}
		seen[a.ID] = true
		if strings.TrimSpace(a.Text) == "" {
			return nil, fmt.Errorf("announcement %q: empty text", a.ID)
		}
		if n := utf8.RuneCountInString(a.Text); n > maxAnnouncementTextRunes {
			return nil, fmt.Errorf("announcement %q: text is %d characters, over the %d limit", a.ID, n, maxAnnouncementTextRunes)
		}
		for _, r := range a.Text {
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				return nil, fmt.Errorf("announcement %q: text holds a control character", a.ID)
			}
		}
	}
	return f.Announcements, nil
}

// validAnnouncementID admits [A-Za-z0-9._-] only, so an id is safe to persist in a
// comma-separated localStorage value and to echo in a log line.
func validAnnouncementID(id string) error {
	if id == "" {
		return errors.New("empty id")
	}
	if len(id) > maxAnnouncementIDLen {
		return fmt.Errorf("id is %d bytes, over the %d limit", len(id), maxAnnouncementIDLen)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
		if !ok {
			return fmt.Errorf("id %q holds a character outside [A-Za-z0-9._-]", id)
		}
	}
	return nil
}

// annRow is one laid-out notice: its wrapped lines, its rect, and the rect of its
// Dismiss button (device pixels, surface coordinates).
type annRow struct {
	id        string
	lines     []string
	rect      toolkit.Rect
	closeRect toolkit.Rect
}

// announcementBand is the band under the brand line. The list is an observable;
// changing it (or a dismissal) relays the scene out, since the band's height moves
// everything below it.
type announcementBand struct {
	s         *State
	items     *mvvm.Observable[[]Announcement]
	dismissed map[string]bool

	rows   []annRow
	bounds toolkit.Rect
	height int

	bg     *toolkit.Backdrop
	stripe *toolkit.Backdrop
	rule   *toolkit.Backdrop
	labels []*toolkit.Label
	btns   map[string]*toolkit.Button
}

func newAnnouncementBand(s *State) *announcementBand {
	b := &announcementBand{
		s:         s,
		items:     mvvm.NewObservableEq([]Announcement(nil), slices.Equal[[]Announcement]),
		dismissed: map[string]bool{},
		bg:        &toolkit.Backdrop{},
		stripe:    &toolkit.Backdrop{},
		rule:      &toolkit.Backdrop{},
		btns:      map[string]*toolkit.Button{},
	}
	b.items.Subscribe(func([]Announcement) { b.changed() })
	return b
}

// changed re-lays the scene out after the visible set moved.
func (b *announcementBand) changed() {
	b.s.layout()
	b.s.dirty = true
}

// visible is the list minus the dismissed notices, in file order.
func (b *announcementBand) visible() []Announcement {
	var out []Announcement
	for _, a := range b.items.Get() {
		if !b.dismissed[a.ID] {
			out = append(out, a)
		}
	}
	return out
}

func (b *announcementBand) dismiss(id string) {
	if b.dismissed[id] {
		return
	}
	b.dismissed[id] = true
	if b.s.OnAnnouncementDismissed != nil {
		b.s.OnAnnouncementDismissed(id)
	}
	b.changed()
}

// button is the reusable Dismiss button of a notice.
func (b *announcementBand) button(id string) *toolkit.Button {
	if bt, ok := b.btns[id]; ok {
		return bt
	}
	bt := toolkit.NewButton("Dismiss", func() { b.dismiss(id) })
	b.btns[id] = bt
	return bt
}

// ellipsize ends a cut line with " …" and keeps it within maxW: the line was
// already wrapped to maxW, so appending the mark alone could overflow it. Words
// are dropped from the end until it fits; a single word wider than maxW loses
// runes instead.
func ellipsize(line string, maxW int) string {
	const mark = " …"
	for toolkit.TextWidth(line+mark) > maxW && line != "" {
		if i := strings.LastIndexByte(line, ' '); i >= 0 {
			line = line[:i]
			continue
		}
		r := []rune(line)
		line = string(r[:len(r)-1])
	}
	return line + mark
}

// announcementLineH is the height of one text line, never below one pixel: the
// metric scale follows devicePixelRatio, and below about 0.025 Scaled rounds the
// line to 0, which measure divides by.
func announcementLineH() int {
	return max(1, toolkit.Scaled(baseFontPx+4))
}

// measure wraps every visible notice to width w and returns the band's height
// (0 when nothing is visible, so the band costs no space).
func (b *announcementBand) measure(w int) int {
	b.rows = b.rows[:0]
	vis := b.visible() // none visible: no rows, height 0, the band costs no space
	padX, padY := toolkit.Scaled(12), toolkit.Scaled(8)
	lineH := announcementLineH()
	btnW := toolkit.TextWidth("Dismiss") + 2*toolkit.Scaled(10)
	btnH := toolkit.Scaled(24)
	maxW := w - 2*padX - btnW - toolkit.Scaled(10)
	if maxW < 1 {
		maxW = 1
	}
	spaceW := toolkit.TextWidth(" ")
	// The band never takes more than a third of the surface, so the editor keeps
	// its room whatever the file holds: a notice that does not fit is cut to the
	// lines that do (ending in an ellipsis) and the ones after it wait until a
	// dismissal frees the space. One row is always shown.
	capH := b.s.h / 3
	if minRow := btnH + 2*padY; capH < minRow {
		capH = minRow
	}
	maxLines := (capH - 2*padY) / lineH
	if maxLines < 1 {
		maxLines = 1
	}
	y := 0
	for _, a := range vis {
		var lines []string
		for _, ln := range wrapTokens(plainTokens(a.Text), maxW, spaceW) {
			parts := make([]string, len(ln))
			for i, t := range ln {
				parts[i] = t.text
			}
			lines = append(lines, strings.Join(parts, " "))
		}
		if len(lines) > maxLines {
			lines = lines[:maxLines]
			lines[maxLines-1] = ellipsize(lines[maxLines-1], maxW)
		}
		h := len(lines)*lineH + 2*padY
		if h < btnH+2*padY {
			h = btnH + 2*padY
		}
		if y > 0 && y+h > capH {
			break
		}
		b.rows = append(b.rows, annRow{
			id:        a.ID,
			lines:     lines,
			rect:      toolkit.Rect{X: 0, Y: y, W: w, H: h},
			closeRect: toolkit.Rect{X: w - padX - btnW, Y: y + padY, W: btnW, H: btnH},
		})
		y += h
	}
	b.height = y
	return y
}

// place fixes the absolute coordinates for the band's final bounds.
func (b *announcementBand) place(r toolkit.Rect) {
	b.bounds = r
	for i := range b.rows {
		b.rows[i].rect.X += r.X
		b.rows[i].rect.Y += r.Y
		b.rows[i].closeRect.X += r.X
		b.rows[i].closeRect.Y += r.Y
	}
}

// draw paints each notice: a ground, an accent stripe, the wrapped Labels and the
// Dismiss button — toolkit widgets only.
func (b *announcementBand) draw(p painter.Painter, theme *toolkit.Theme) {
	padX := toolkit.Scaled(12)
	lineH := announcementLineH()
	n := 0
	for _, row := range b.rows {
		b.bg.Fill = theme.Background
		b.bg.SetBounds(row.rect)
		b.bg.Draw(p, theme)
		b.stripe.Fill = theme.Accent
		b.stripe.SetBounds(toolkit.Rect{X: row.rect.X, Y: row.rect.Y, W: toolkit.Scaled(4), H: row.rect.H})
		b.stripe.Draw(p, theme)
		b.rule.Fill = theme.Border
		b.rule.SetBounds(toolkit.Rect{X: row.rect.X, Y: row.rect.Y + row.rect.H - toolkit.Scaled(1), W: row.rect.W, H: toolkit.Scaled(1)})
		b.rule.Draw(p, theme)
		for i, ln := range row.lines {
			for len(b.labels) <= n {
				b.labels = append(b.labels, &toolkit.Label{})
			}
			lb := b.labels[n]
			n++
			lb.Text().Set(ln)
			lb.SetBounds(toolkit.Rect{X: row.rect.X + padX, Y: row.rect.Y + toolkit.Scaled(8) + i*lineH, W: row.closeRect.X - row.rect.X - padX, H: lineH})
			lb.VAlign = toolkit.VMiddle
			lb.Ink = theme.OnSurface
			lb.Draw(p, theme)
		}
		bt := b.button(row.id)
		bt.SetBounds(row.closeRect)
		bt.Draw(p, theme)
	}
}

// handleClick presses a Dismiss button when the click lands on one.
func (b *announcementBand) handleClick(x, y int) bool {
	for _, row := range b.rows {
		if row.closeRect.Contains(x, y) {
			bt := b.button(row.id)
			bt.SetBounds(row.closeRect)
			bt.OnEvent(toolkit.Event{Kind: toolkit.EventClick, X: x - row.closeRect.X, Y: y - row.closeRect.Y})
			return true
		}
	}
	return false
}

// SetAnnouncements replaces the list (already validated by the caller).
func (s *State) SetAnnouncements(list []Announcement) { s.announce.items.Set(slices.Clone(list)) }

// SetAnnouncementsJSON parses the announcements file and shows its notices. A file
// the bounds refuse changes nothing and returns the reason; the boot goes on.
func (s *State) SetAnnouncementsJSON(data []byte) error {
	list, err := ParseAnnouncements(data)
	if err != nil {
		return err
	}
	s.SetAnnouncements(list)
	return nil
}

// SetDismissedAnnouncements restores the ids the reader already dismissed (read
// from localStorage by the host) without firing [State.OnAnnouncementDismissed].
func (s *State) SetDismissedAnnouncements(ids []string) {
	for _, id := range ids {
		if validAnnouncementID(id) == nil {
			s.announce.dismissed[id] = true
		}
	}
	s.announce.changed()
}

// DismissAnnouncement hides one notice and reports it to OnAnnouncementDismissed.
func (s *State) DismissAnnouncement(id string) { s.announce.dismiss(id) }

// VisibleAnnouncements is the ids of the notices currently shown (introspection).
func (s *State) VisibleAnnouncements() []string {
	var ids []string
	for _, a := range s.announce.visible() {
		ids = append(ids, a.ID)
	}
	return ids
}

// AnnouncementRects is the device-pixel [x,y,w,h] of the announcements band and,
// parallel to the visible notices, each Dismiss button (introspection).
func (s *State) AnnouncementRects() (band [4]int, dismiss [][4]int) {
	r := s.announce.bounds
	band = [4]int{r.X, r.Y, r.W, r.H}
	for _, row := range s.announce.rows {
		c := row.closeRect
		dismiss = append(dismiss, [4]int{c.X, c.Y, c.W, c.H})
	}
	return band, dismiss
}
