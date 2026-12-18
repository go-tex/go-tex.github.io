// Copyright (c) the go-tex authors.
// SPDX-License-Identifier: BSD-3-Clause

package playground

import (
	"os"
	"strings"
	"testing"
)

func wrapAnn(items string) string { return `{"announcements":[` + items + `]}` }

func TestShippedAnnouncementsParse(t *testing.T) {
	data, err := os.ReadFile("../static/playground/announcements.json")
	if err != nil {
		t.Fatal(err)
	}
	list, err := ParseAnnouncements(data)
	if err != nil {
		t.Fatalf("shipped file refused: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("shipped file has no announcement")
	}
	for _, want := range []string{"WebAssembly", "GitHub Pages", "STUN/TURN", "mesocentre"} {
		if !strings.Contains(list[0].Text, want) {
			t.Errorf("first announcement lacks %q", want)
		}
	}
}

func TestParseAnnouncementsRefusals(t *testing.T) {
	many := wrapAnn(`{"id":"a","text":"x"},{"id":"b","text":"x"},{"id":"c","text":"x"},{"id":"d","text":"x"},{"id":"e","text":"x"},{"id":"f","text":"x"}`)
	if _, err := ParseAnnouncements([]byte(wrapAnn(`{"id":"a","text":"x"},{"id":"b","text":"x"},{"id":"c","text":"x"},{"id":"d","text":"x"},{"id":"e","text":"x"}`))); err != nil {
		t.Fatalf("exactly the cap must be accepted: %v", err)
	}
	cases := map[string]string{
		"malformed":   `{"announcements":[{"id":`,
		"empty text":  wrapAnn(`{"id":"a","text":""}`),
		"bad id":      wrapAnn(`{"id":"a b","text":"x"}`),
		"empty id":    wrapAnn(`{"id":"","text":"x"}`),
		"long id":     wrapAnn(`{"id":"` + strings.Repeat("a", 65) + `","text":"x"}`),
		"duplicate":   wrapAnn(`{"id":"a","text":"x"},{"id":"a","text":"y"}`),
		"long text":   wrapAnn(`{"id":"a","text":"` + strings.Repeat("x", 701) + `"}`),
		"control":     wrapAnn(`{"id":"a","text":"x\u0007y"}`),
		"too many":    many,
		"oversized":   wrapAnn(`{"id":"a","text":"x"}`) + strings.Repeat(" ", 17<<10),
		"not an obj":  `[{"id":"a","text":"x"}]`,
		"invalid utf": "{\"announcements\":[{\"id\":\"a\",\"text\":\"\xff\"}]}",
	}
	for name, in := range cases {
		if _, err := ParseAnnouncements([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAnnouncementShowsShiftsAndDismisses(t *testing.T) {
	s := newTestState(t, false)
	base, bodyY := s.topZoneH, s.bodyTop()
	var fired []string
	s.OnAnnouncementDismissed = func(id string) { fired = append(fired, id) }

	if err := s.SetAnnouncementsJSON([]byte(wrapAnn(`{"id":"n1","text":"hello announcement"}`))); err != nil {
		t.Fatal(err)
	}
	if got := s.VisibleAnnouncements(); len(got) != 1 || got[0] != "n1" {
		t.Fatalf("visible = %v", got)
	}
	if s.topZoneH <= base || s.bodyTop() <= bodyY {
		t.Fatalf("topZoneH %d bodyTop %d did not grow from %d/%d", s.topZoneH, s.bodyTop(), base, bodyY)
	}
	if _, dm := s.AnnouncementRects(); len(dm) != 1 {
		t.Fatalf("dismiss rects = %v", dm)
	}

	// A click on the Dismiss button dismisses it.
	_, dm := s.AnnouncementRects()
	if !s.HandleClick(dm[0][0]+dm[0][2]/2, dm[0][1]+dm[0][3]/2) {
		t.Fatal("click on Dismiss not consumed")
	}
	if len(s.VisibleAnnouncements()) != 0 || len(fired) != 1 || fired[0] != "n1" {
		t.Fatalf("after dismiss visible=%v fired=%v", s.VisibleAnnouncements(), fired)
	}
	if s.topZoneH != base || s.bodyTop() != bodyY {
		t.Fatalf("layout not restored: %d/%d want %d/%d", s.topZoneH, s.bodyTop(), base, bodyY)
	}
}

func TestDismissIsIdempotentAndButtonIsReused(t *testing.T) {
	s := newTestState(t, false)
	n := 0
	s.OnAnnouncementDismissed = func(string) { n++ }
	if err := s.SetAnnouncementsJSON([]byte(wrapAnn(`{"id":"n1","text":"a"}`))); err != nil {
		t.Fatal(err)
	}
	if s.announce.button("n1") != s.announce.button("n1") {
		t.Fatal("the Dismiss button is rebuilt on every call (hover/press state lost)")
	}
	s.DismissAnnouncement("n1")
	s.DismissAnnouncement("n1")
	if n != 1 {
		t.Fatalf("dismiss hook fired %d times, want 1", n)
	}
}

func TestDismissedAnnouncementsRestoreSilently(t *testing.T) {
	s := newTestState(t, false)
	fired := false
	s.OnAnnouncementDismissed = func(string) { fired = true }
	s.SetDismissedAnnouncements([]string{"n1"})
	if err := s.SetAnnouncementsJSON([]byte(wrapAnn(`{"id":"n1","text":"a"},{"id":"n2","text":"b"}`))); err != nil {
		t.Fatal(err)
	}
	if got := s.VisibleAnnouncements(); len(got) != 1 || got[0] != "n2" {
		t.Fatalf("visible = %v", got)
	}
	if fired {
		t.Fatal("restoring fired the dismiss hook")
	}
}

func TestRefusedAnnouncementsLeaveStateIntact(t *testing.T) {
	s := newTestState(t, false)
	if err := s.SetAnnouncementsJSON([]byte(wrapAnn(`{"id":"n1","text":"a"}`))); err != nil {
		t.Fatal(err)
	}
	h := s.topZoneH
	if err := s.SetAnnouncementsJSON([]byte(`{broken`)); err == nil {
		t.Fatal("malformed accepted")
	}
	if got := s.VisibleAnnouncements(); len(got) != 1 || s.topZoneH != h {
		t.Fatalf("state changed by a refused file: %v %d", got, s.topZoneH)
	}
}

func TestBootNoticeCoexistsWithAnnouncement(t *testing.T) {
	s := newTestState(t, false)
	if err := s.SetAnnouncementsJSON([]byte(wrapAnn(`{"id":"n1","text":"a"}`))); err != nil {
		t.Fatal(err)
	}
	s.SetBootNotice("boot problem")
	if s.BootNotice() != "boot problem" {
		t.Fatalf("boot notice = %q", s.BootNotice())
	}
	band, _ := s.AnnouncementRects()
	if body := s.paned.Bounds(); body.Y < band[1]+band[3] {
		t.Fatalf("body Y %d overlaps band bottom %d", body.Y, band[1]+band[3])
	}
}

// Five 700-character notices on a phone-width surface must not squeeze the
// editor out: the band keeps to a third of the surface, and the editor keeps a
// usable height. Dismissing the first notice shows the next one.
func TestAnnouncementBandIsCappedOnANarrowSurface(t *testing.T) {
	s := newTestState(t, false)
	s.Resize(390, 700)
	var items []string
	for _, id := range []string{"a1", "a2", "a3", "a4", "a5"} {
		items = append(items, `{"id":"`+id+`","text":"`+strings.Repeat("word ", 140)+`"}`)
	}
	if err := s.SetAnnouncementsJSON([]byte(wrapAnn(strings.Join(items, ",")))); err != nil {
		t.Fatal(err)
	}
	band, dm := s.AnnouncementRects()
	if band[3] > 700/3 {
		t.Fatalf("band is %d px high, over a third of 700", band[3])
	}
	if len(dm) < 1 || len(dm) >= 5 {
		t.Fatalf("%d notices laid out, want at least one and not all five", len(dm))
	}
	if edH := s.paned.Bounds().H; edH < 200 {
		t.Fatalf("editor body is %d px high, the band squeezed it", edH)
	}
	if got := s.announce.rows[0].lines; !strings.HasSuffix(got[len(got)-1], "…") {
		t.Fatalf("a cut notice must end in an ellipsis, last line %q", got[len(got)-1])
	}
	s.DismissAnnouncement("a1")
	if s.announce.rows[0].id != "a2" {
		t.Fatalf("after dismissing a1 the first row is %q", s.announce.rows[0].id)
	}
}
