package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"jellyfin-watched/internal/library"
)

type stubSnapshots struct {
	snap library.Snapshot
	ok   bool
}

// Status reports the snapshot as loaded by one refresh when ok, and no
// refresh running.
func (s stubSnapshots) Status() library.Status {
	st := library.Status{Snapshot: s.snap, Loaded: s.ok}
	if s.ok {
		st.Generation = 1
	}
	return st
}

func (s stubSnapshots) RefreshNow() bool { return false }

// stubPosters serves a fixed image for every poster and records requests.
type stubPosters struct {
	mu    sync.Mutex
	calls []string // "id/tag"
	err   error
}

func (p *stubPosters) Poster(_ context.Context, id, tag string) ([]byte, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, id+"/"+tag)
	if p.err != nil {
		return nil, "", p.err
	}
	return []byte("RIFF-webp-" + id), "image/webp", nil
}

func newTestHandler(t *testing.T, s Library) http.Handler {
	t.Helper()
	return newTestHandlerWithPosters(t, s, &stubPosters{})
}

func newTestHandlerWithPosters(t *testing.T, s Library, p Posters) http.Handler {
	t.Helper()
	h, err := NewHandler(s, p, slog.New(slog.NewTextHandler(io.Discard, nil)), "")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestMoviesPageListsTitlesAndYears(t *testing.T) {
	h := newTestHandler(t, stubSnapshots{ok: true, snap: library.Snapshot{Movies: []library.Movie{
		{ID: "a", Title: "Alien", Year: 1979},
		{ID: "b", Title: "Dr. Strangelove or: How I Learned to Stop Worrying & Love the Bomb", Year: 1964},
		{ID: "c", Title: "No Year Known"},
	}}})
	rec := get(t, h, "/movies")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Alien", "1979",
		"Dr. Strangelove or: How I Learned to Stop Worrying &amp; Love the Bomb", "1964",
		"No Year Known", "3 movies",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	// The header's tab counts are numbers too; only the list matters here.
	if strings.Contains(body[strings.Index(body, "<main"):], ">0<") {
		t.Error("unknown year rendered as 0")
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestMoviesPageBeforeFirstLoad(t *testing.T) {
	rec := get(t, newTestHandler(t, stubSnapshots{}), "/movies")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Loading your library.") {
		t.Errorf("status %d body %s", rec.Code, rec.Body)
	}
}

func TestMoviesPageEmptyLibrary(t *testing.T) {
	rec := get(t, newTestHandler(t, stubSnapshots{ok: true}), "/movies")
	if !strings.Contains(rec.Body.String(), "There are no movies on this server") {
		t.Errorf("body %s", rec.Body)
	}
}

func TestRootRedirectsToMovies(t *testing.T) {
	rec := get(t, newTestHandler(t, stubSnapshots{}), "/")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/movies" {
		t.Errorf("status %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get(t, newTestHandler(t, stubSnapshots{}), "/nope"); rec.Code != http.StatusNotFound {
		t.Errorf("/nope status %d", rec.Code)
	}
}

// Everything the page references is served from the binary; nothing comes
// from a CDN or any other host.
func TestAssetsEmbeddedAndLocal(t *testing.T) {
	h := newTestHandler(t, stubSnapshots{ok: true})
	body := get(t, h, "/movies").Body.String()

	refs := regexp.MustCompile(`(?:src|href)="([^"]*)"`).FindAllStringSubmatch(body, -1)
	if len(refs) < 2 {
		t.Fatalf("expected stylesheet and script references, got %v", refs)
	}
	for _, m := range refs {
		ref := m[1]
		if !strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") {
			t.Errorf("non-local reference %q", ref)
			continue
		}
		if rec := get(t, h, ref); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("GET %s: status %d, %d bytes", ref, rec.Code, rec.Body.Len())
		}
	}
	for _, want := range []string{"/static/htmx.min.js", "/static/app.js", "/static/css/components.css"} {
		if !strings.Contains(body, want) {
			t.Errorf("page does not reference %s", want)
		}
	}
	if !strings.Contains(get(t, h, "/static/htmx.min.js").Body.String(), "htmx") {
		t.Error("htmx.min.js is not htmx")
	}
}

// Every page carries the error slot, hidden, for static/app.js to fill when
// an htmx request fails.
func TestPagesCarryHiddenErrorSlot(t *testing.T) {
	h := newTestHandler(t, stubSnapshots{ok: true})
	for _, path := range []string{"/movies", "/tv"} {
		body := get(t, h, path).Body.String()
		if !strings.Contains(body, `<div id="error-slot" class="page__banner" hidden>`) {
			t.Errorf("GET %s: no hidden error slot", path)
		}
	}
	if !strings.Contains(get(t, h, "/static/app.js").Body.String(), "htmx:responseError") {
		t.Error("app.js has no htmx error handler")
	}
}

func TestMovieRowShowsYearAndAddedDate(t *testing.T) {
	h := newTestHandler(t, stubSnapshots{ok: true, snap: library.Snapshot{Movies: []library.Movie{
		{ID: "a", Title: "2001: A Space Odyssey", Year: 1968, Added: time.Date(2024, 2, 14, 23, 0, 0, 0, time.UTC)},
		{ID: "b", Title: "Undated"},
	}}})
	body := get(t, h, "/movies").Body.String()
	for _, want := range []string{
		`<span class="media-row__year">1968</span>`,
		`<span class="media-row__added">Added 14 Feb 2024</span>`,
		// The same facts in columns of their own on a wide screen.
		`<div class="media-row__col media-row__col--year" aria-hidden="true">1968</div>`,
		`<div class="media-row__col media-row__col--added" aria-hidden="true">14 Feb 2024</div>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %s", want)
		}
	}
	if strings.Count(body, `<span class="media-row__added">`) != 1 {
		t.Error("a movie with no added date still shows an added date")
	}
	// Neither movie has a poster in Jellyfin, so both show the missing one.
	if n := strings.Count(body, `class="poster poster--missing"`); n != 2 {
		t.Errorf("%d missing posters, want 2", n)
	}
}

func TestShellHasNameTabsTitleAndRefreshSlot(t *testing.T) {
	movies := make([]library.Movie, 1284)
	h := newTestHandler(t, stubSnapshots{ok: true, snap: library.Snapshot{Movies: movies, Series: make([]library.Series, 212)}})
	body := get(t, h, "/movies").Body.String()
	for _, want := range []string{
		`<a class="app-nav__brand" href="/movies">Jellyfin-watched</a>`,
		`<nav id="app-tabs" class="app-nav__tabs" aria-label="Library">`,
		`<span class="app-nav__label">Movies</span> <span class="app-nav__count">1,284</span></a>`,
		`<a class="app-nav__tab" href="/movies" aria-current="page"><svg class="icon"`,
		`<span class="app-nav__label">TV shows</span> <span class="app-nav__count">212</span></a>`,
		`<a class="app-nav__tab" href="/tv"><svg class="icon"`,
		`class="page-header__actions"`,
		`<h1 class="page-header__title">Movies</h1>`,
		`<p id="page-summary" class="page-header__summary">1,284 movies</p>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %s", want)
		}
	}
}

func TestMovieCountHiddenBeforeFirstLoad(t *testing.T) {
	body := get(t, newTestHandler(t, stubSnapshots{}), "/movies").Body.String()
	if strings.Contains(body, "app-nav__count") {
		t.Error("tab shows a count before the library has loaded")
	}
}

func TestTVShowsPageShell(t *testing.T) {
	rec := get(t, newTestHandler(t, stubSnapshots{ok: true}), "/tv")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<title>TV shows · Jellyfin-watched</title>`,
		`<a class="app-nav__tab" href="/tv" aria-current="page"><svg class="icon"`,
		`<span class="app-nav__label">TV shows</span> <span class="app-nav__count">0</span></a>`,
		`<h1 class="page-header__title">TV shows</h1>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %s", want)
		}
	}
	if strings.Count(body, `aria-current="page"`) != 1 {
		t.Error("want exactly one current tab")
	}
}

func TestFaviconIsOneEmbeddedSVG(t *testing.T) {
	h := newTestHandler(t, stubSnapshots{ok: true})
	body := get(t, h, "/movies").Body.String()
	if !strings.Contains(body, `<link rel="icon" href="/static/favicon.svg" type="image/svg+xml">`) {
		t.Error("page does not link the SVG favicon")
	}
	rec := get(t, h, "/static/favicon.svg")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("favicon: status %d, Content-Type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	svg := rec.Body.String()
	if strings.Count(svg, "<svg") != 1 || strings.Contains(svg, "prefers-color-scheme") {
		t.Errorf("favicon is not a single dark-only SVG: %s", svg)
	}
}

func TestFontsEmbeddedWithLicence(t *testing.T) {
	h := newTestHandler(t, stubSnapshots{ok: true})
	css := get(t, h, "/static/css/components.css").Body.String()
	urls := regexp.MustCompile(`url\("\.\./fonts/([^"]+\.woff2)"\)`).FindAllStringSubmatch(css, -1)
	families := map[string]bool{}
	for _, m := range regexp.MustCompile(`font-family: "([^"]+)";`).FindAllStringSubmatch(css, -1) {
		families[m[1]] = true
	}
	if len(families) != 1 || !families["IBM Plex Sans"] {
		t.Errorf("@font-face families = %v", families)
	}
	if len(urls) < 2 {
		t.Fatalf("components.css declares %d woff2 fonts", len(urls))
	}
	for _, m := range urls {
		rec := get(t, h, "/static/fonts/"+m[1])
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "wOF2") {
			t.Errorf("font %s: status %d, not woff2", m[1], rec.Code)
		}
	}
	for _, lic := range []string{"OFL-IBMPlexSans.txt"} {
		if body := get(t, h, "/static/fonts/"+lic).Body.String(); !strings.Contains(body, "SIL Open Font License, Version 1.1") {
			t.Errorf("%s missing or not the OFL", lic)
		}
	}
	// The system stacks stay as the fallback.
	tokens := get(t, h, "/static/css/tokens.css").Body.String()
	if !strings.Contains(tokens, `--font-sans: "IBM Plex Sans", system-ui`) {
		t.Error("tokens.css lost the system font fallback")
	}
}

func TestMovieRowsShowSizeAndWhoCompleted(t *testing.T) {
	all := []library.User{
		{ID: "s", Name: "sally"}, {ID: "a", Name: "Anastasia Kowalczyk"}, {ID: "h", Name: "H"},
		{ID: "k", Name: "kayla"}, {ID: "b", Name: "bec"}, {ID: "f", Name: "follicle"},
	}
	h := newTestHandler(t, stubSnapshots{ok: true, snap: library.Snapshot{Users: all, Movies: []library.Movie{
		{ID: "1", Title: "Two Users", Size: 15676630630, CompletedBy: []library.User{all[1], all[2]}},
		{ID: "2", Title: "Nobody", Size: 85899345920},
		{ID: "3", Title: "Unknown Size", CompletedBy: all[:1]},
		{ID: "4", Title: "Everyone", Size: 1 << 30, CompletedBy: all},
	}}})
	body := get(t, h, "/movies").Body.String()

	for _, want := range []string{
		`<span class="size__value">14.6</span> <span class="size__unit">GB</span>`,
		`<span class="size__value">80.0</span> <span class="size__unit">GB</span>`,
		`<span class="size size--unknown">Unknown</span>`,
		// Tags carry the name, so colour is never the only way to tell
		// users apart; hues follow /Users order.
		`<span class="user-dot user-dot--hue-2" aria-hidden="true"></span><span class="user-tag__name">Anastasia Kowalczyk</span>`,
		`<span class="user-dot user-dot--hue-3" aria-hidden="true"></span><span class="user-tag__name">H</span>`,
		`<span class="user-dot user-dot--hue-1" aria-hidden="true"></span><span class="user-tag__name">sally</span>`,
		`<p class="completion__none">Not completed by anyone</p>`,
		// Five or more users collapse into an expandable group.
		`<details class="user-group">`,
		`All <span class="user-group__count">6</span> users`,
		`>Size</a>`,
		`<span class="list-head__completion">Completed by</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %s", want)
		}
	}
	if n := strings.Count(body, "Not completed by anyone"); n != 1 {
		t.Errorf(`"Not completed by anyone" appears %d times, want 1`, n)
	}
	if list := body[strings.Index(body, "<main"):]; strings.Contains(list, ">0<") || strings.Contains(list, ">0 B<") {
		t.Error("an unknown size rendered as a number")
	}
	// The same user has the same tag everywhere.
	if n := strings.Count(body, `<span class="user-dot user-dot--hue-1" aria-hidden="true"></span><span class="user-tag__name">sally</span>`); n != 2 {
		t.Errorf("sally's tag appears %d times, want 2", n)
	}
}

// DESIGN.md §3: nothing marks a row as big, unwatched or otherwise worth
// deleting. Every row carries exactly the same classes, whatever its data.
func TestMovieRowsAreStyledTheSameWhateverTheirData(t *testing.T) {
	h := newTestHandler(t, stubSnapshots{ok: true, snap: library.Snapshot{
		Users: []library.User{{ID: "s", Name: "sally"}},
		Movies: []library.Movie{
			{ID: "1", Title: "Huge Unwatched", Size: 85899345920},
			{ID: "2", Title: "Small Watched", Size: 1 << 20, CompletedBy: []library.User{{ID: "s", Name: "sally"}}},
		}}})
	body := get(t, h, "/movies").Body.String()
	rows := regexp.MustCompile(`<li class="([^"]*)"`).FindAllStringSubmatch(body, -1)
	var rowClasses []string
	for _, m := range rows {
		if strings.Contains(m[1], "movie-row") {
			rowClasses = append(rowClasses, m[1])
		}
	}
	if len(rowClasses) != 2 || rowClasses[0] != "media-row movie-row" || rowClasses[1] != "media-row movie-row" {
		t.Errorf("row classes = %v, want two plain media-row movie-row", rowClasses)
	}
	sizes := regexp.MustCompile(`<span class="(size[^"]*)"`).FindAllStringSubmatch(body, -1)
	for _, m := range sizes {
		if m[1] != "size" && m[1] != "size__value" && m[1] != "size__unit" {
			t.Errorf("size styled with %q", m[1])
		}
	}
}

var posterSnap = stubSnapshots{ok: true, snap: library.Snapshot{Movies: []library.Movie{
	{ID: "a1", Title: "Dr. Strangelove or: How I Learned to Stop Worrying & Love the Bomb", PosterTag: "t1"},
	{ID: "b2", Title: "Columbus"},
}}}

// Rows with a poster get a lazy <img> in the fixed 64×96 slot, pointing at
// the dashboard (never at Jellyfin), with the title as alt text.
func TestMovieRowPosterImage(t *testing.T) {
	body := get(t, newTestHandler(t, posterSnap), "/movies").Body.String()
	want := `<div class="poster"><img class="poster__image" src="/posters/a1/t1" alt="Dr. Strangelove or: How I Learned to Stop Worrying &amp; Love the Bomb" width="64" height="96" loading="lazy" decoding="async"></div>`
	if !strings.Contains(body, want) {
		t.Errorf("page missing %s", want)
	}
	// No poster in Jellyfin: the designed missing-poster box, not an image.
	if n := strings.Count(body, `<div class="poster poster--missing" aria-hidden="true">`); n != 1 {
		t.Errorf("%d missing posters, want 1", n)
	}
	if n := strings.Count(body, "<img"); n != 1 {
		t.Errorf("%d <img> tags, want 1", n)
	}
}

func TestPosterRouteServesCachedImage(t *testing.T) {
	p := &stubPosters{}
	h := newTestHandlerWithPosters(t, posterSnap, p)
	rec := get(t, h, "/posters/a1/t1")
	if rec.Code != http.StatusOK || rec.Body.String() != "RIFF-webp-a1" {
		t.Fatalf("status %d body %q", rec.Code, rec.Body)
	}
	want := http.Header{
		"Content-Type":           {"image/webp"},
		"Content-Length":         {"12"},
		"Cache-Control":          {"public, max-age=31536000, immutable"},
		"X-Content-Type-Options": {"nosniff"},
	}
	if !reflect.DeepEqual(rec.Header(), want) {
		t.Errorf("headers = %v, want %v", rec.Header(), want)
	}
	if !reflect.DeepEqual(p.calls, []string{"a1/t1"}) {
		t.Errorf("Poster calls = %v", p.calls)
	}
}

// A URL with an old tag (a page rendered before a refresh) still gets the
// current poster, but the browser mustn't keep it forever under that URL.
func TestPosterRouteStaleTagServesCurrentPoster(t *testing.T) {
	p := &stubPosters{}
	rec := get(t, newTestHandlerWithPosters(t, posterSnap, p), "/posters/a1/old")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("status %d Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if !reflect.DeepEqual(p.calls, []string{"a1/t1"}) {
		t.Errorf("Poster calls = %v", p.calls)
	}
}

// The route only serves posters of items in the library snapshot; it can't
// be used to make the dashboard fetch anything else from Jellyfin.
func TestPosterRouteOnlyServesKnownItems(t *testing.T) {
	p := &stubPosters{}
	h := newTestHandlerWithPosters(t, posterSnap, p)
	for _, path := range []string{
		"/posters/b2/x",          // in the library, but has no poster
		"/posters/zz/t1",         // not in the library
		"/posters/..%2FUsers/t1", // path tricks
		"/posters/a1%2F..%2F..%2FUsers/t1",
		"/posters/a1",
		"/posters/a1/t1/extra",
	} {
		if rec := get(t, h, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, rec.Code)
		}
	}
	if rec := get(t, newTestHandlerWithPosters(t, stubSnapshots{}, p), "/posters/a1/t1"); rec.Code != http.StatusNotFound {
		t.Errorf("before first load: status %d, want 404", rec.Code)
	}
	if len(p.calls) != 0 {
		t.Errorf("fetched posters for unknown items: %v", p.calls)
	}
}

func TestPosterRouteFetchFailure(t *testing.T) {
	p := &stubPosters{err: errors.New("jellyfin: GET /Items/a1/Images/Primary: unexpected status 500")}
	rec := get(t, newTestHandlerWithPosters(t, posterSnap, p), "/posters/a1/t1")
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status %d, want 502", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "jellyfin") {
		t.Errorf("body exposes the upstream error: %q", rec.Body)
	}
}
