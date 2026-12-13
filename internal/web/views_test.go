package web

import (
	"net/url"
	"reflect"
	"testing"

	"jellyfin-watched/internal/library"
)

func users(names ...string) []library.User {
	out := make([]library.User, len(names))
	for i, n := range names {
		out[i] = library.User{ID: "id-" + n, Name: n}
	}
	return out
}

// Users take --series-1…8 in Jellyfin's order; everyone past the eighth
// shares --series-other (hue 9).
func TestUserTagsFollowJellyfinOrderThenShareOther(t *testing.T) {
	all := users("u1", "u2", "u3", "u4", "u5", "u6", "u7", "u8", "u9", "u10", "u11")
	tags := newUserTags(all)
	for i, u := range all {
		want := min(i+1, 9)
		if got := tags[u.ID].Hue; got != want {
			t.Errorf("%s hue = %d, want %d", u.Name, got, want)
		}
	}
	if got := tags["id-u1"]; got.Name != "u1" {
		t.Errorf("tag = %+v", got)
	}
}

func TestCompletionGroupsFiveOrMoreUsers(t *testing.T) {
	all := users("Sam", "Priya", "Jonas", "Mei", "Alex", "Theo")
	tags := newUserTags(all)

	none := newCompletion(nil, nil, tags, len(all))
	if len(none.Completed.Tags) != 0 || none.Completed.Collapsed {
		t.Errorf("none = %+v", none)
	}

	four := newCompletion(all[:4], nil, tags, len(all))
	if four.Completed.Collapsed || len(four.Completed.Tags) != 4 {
		t.Errorf("four = %+v", four)
	}

	five := newCompletion(all[1:], nil, tags, len(all))
	if g := five.Completed; !g.Collapsed || g.CountPrefix != "" || g.Count != "5" || g.CountSuffix != " users" {
		t.Errorf("five = %+v", g)
	}

	every := newCompletion(all, nil, tags, len(all))
	if g := every.Completed; !g.Collapsed || g.CountPrefix != "All " || g.Count != "6" || g.CountSuffix != " users" {
		t.Errorf("all = %+v", g)
	}
	wantNames := []string{"Sam", "Priya", "Jonas", "Mei", "Alex", "Theo"}
	var got []string
	for _, tg := range every.Completed.Tags {
		got = append(got, tg.Name)
	}
	if !reflect.DeepEqual(got, wantNames) {
		t.Errorf("tags = %v", got)
	}
}

func TestNewSize(t *testing.T) {
	if s := newSize(0); !s.Unknown || s.Value != "" {
		t.Errorf("newSize(0) = %+v, want Unknown", s)
	}
	if s := newSize(15676630630); s.Unknown || s.Value != "14.6" || s.Unit != "GB" {
		t.Errorf("newSize = %+v", s)
	}
}

func TestProgressTag(t *testing.T) {
	tags := newUserTags(users("Priya", "Kwame"))
	for _, tc := range []struct {
		played, available int
		want              UserTag
	}{
		{9, 12, UserTag{Name: "Priya", Hue: 1, Played: "9", Available: "12"}},
		{1, 200, UserTag{Name: "Priya", Hue: 1, Played: "1", Available: "200"}},
		{1199, 1200, UserTag{Name: "Priya", Hue: 1, Played: "1,199", Available: "1,200"}},
	} {
		got := newProgressTag(tags["id-Priya"], library.Progress{User: library.User{ID: "id-Priya"}, Played: tc.played, Available: tc.available})
		if got != tc.want {
			t.Errorf("%d / %d = %+v, want %+v", tc.played, tc.available, got, tc.want)
		}
	}
	c := newCompletion(nil, []library.Progress{{User: library.User{ID: "id-Kwame"}, Played: 3, Available: 4}}, tags, 2)
	if len(c.InProgress) != 1 || c.InProgress[0].Name != "Kwame" || c.InProgress[0].Hue != 2 || c.InProgress[0].Played != "3" {
		t.Errorf("InProgress = %+v", c.InProgress)
	}
}

func TestNewSumSize(t *testing.T) {
	for _, tc := range []struct {
		bytes   int64
		unknown int
		want    Size
	}{
		{38 << 30, 0, Size{Value: "38.0", Unit: "GB"}},
		{38 << 30, 2, Size{Value: "38.0", Unit: "GB", UnknownCount: 2}},
		{0, 3, Size{Unknown: true}},
		{0, 0, Size{Value: "0", Unit: "B"}}, // nothing on disk at all
	} {
		if got := newSumSize(tc.bytes, tc.unknown); got != tc.want {
			t.Errorf("newSumSize(%d, %d) = %+v, want %+v", tc.bytes, tc.unknown, got, tc.want)
		}
	}
}

// The sort select lists each key's first-click order first, and marks the
// current one; the list head links reverse the current key and start the
// others at their first-click order.
func TestSortControlAndListHead(t *testing.T) {
	v := library.View{Search: "an", Sort: library.SortSize, Desc: true}
	c := newListControls("/tv", v, "all", "tv-expand-all")
	var values, selected []string
	for _, o := range c.Sort.Options {
		values = append(values, o.Value)
		if o.Selected {
			selected = append(selected, o.Label)
		}
	}
	if want := []string{"title", "title-desc", "year-desc", "year", "added-desc", "added", "size-desc", "size"}; !reflect.DeepEqual(values, want) {
		t.Errorf("options = %v, want %v", values, want)
	}
	if !reflect.DeepEqual(selected, []string{"Size, largest first"}) {
		t.Errorf("selected = %v", selected)
	}
	if c.SelectOOB != "#sort-control,#tv-expand-all" {
		t.Errorf("SelectOOB = %q", c.SelectOOB)
	}

	h := newListHead("/tv", v, "all", "Completed by", "tv-expand-all")
	want := map[string]SortHeader{
		"title": {ID: "sort-title", Key: "title", Label: "Title", Href: "/tv?q=an&seasons=all", Hint: "Sort by title, A to Z"},
		"year":  {ID: "sort-year", Key: "year", Label: "Year", Href: "/tv?dir=desc&q=an&seasons=all&sort=year", Hint: "Sort by year, newest first"},
		"added": {ID: "sort-added", Key: "added", Label: "Added", Href: "/tv?dir=desc&q=an&seasons=all&sort=added", Hint: "Sort by added, newest first"},
		"size": {ID: "sort-size", Key: "size", Label: "Size", Href: "/tv?q=an&seasons=all&sort=size", Hint: "Sort by size, smallest first",
			Active: true, Desc: true, Sorted: "sorted largest first"},
	}
	if len(h.Columns) != 4 {
		t.Fatalf("columns = %+v", h.Columns)
	}
	for _, col := range h.Columns {
		if col != want[col.Key] {
			t.Errorf("%s = %+v, want %+v", col.Key, col, want[col.Key])
		}
	}
	if h.Completion != "Completed by" {
		t.Errorf("Completion = %q", h.Completion)
	}
}

func TestParseViewSetOrder(t *testing.T) {
	for q, want := range map[string]library.View{
		"sort=title&set-order=size-desc":    {Sort: library.SortSize, Desc: true},
		"sort=size&dir=desc&set-order=year": {Sort: library.SortYear},
		"set-order=bogus-desc":              {Sort: library.SortTitle, Desc: true},
	} {
		vals, _ := url.ParseQuery(q)
		if got := parseView(vals); got != want {
			t.Errorf("parseView(%s) = %+v, want %+v", q, got, want)
		}
	}
}
