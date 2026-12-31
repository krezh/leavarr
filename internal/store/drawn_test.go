package store

import (
	"context"
	"reflect"
	"testing"
)

func TestDrawnPosters(t *testing.T) {
	ctx := context.Background()
	s := open(t)()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expect := func(data string, want ...DrawnPoster) {
		t.Helper()
		if got, err := s.DrawnPosters(ctx); err != nil || !reflect.DeepEqual(got, want) && len(got)+len(want) > 0 {
			t.Errorf("posters = %+v, %v, want %+v", got, err, want)
		}
		if image, ok, err := s.OriginalPoster(ctx, "plex/main", "1"); err != nil || ok != (data != "") || string(image.Data) != data {
			t.Errorf("original = %q, %v, %v, want %q", image.Data, ok, err, data)
		}
	}
	expect("")
	poster := DrawnPoster{Server: "plex/main", Item: "1", Source: "metadata://posters/a", Locked: true, Drawn: []string{"one"}}
	other := DrawnPoster{Server: "plex/main", Item: "2", Drawn: []string{"three"}}
	check(s.AddDrawnPoster(ctx, poster, Image{"image/png", []byte("first")}))
	check(s.AddDrawnPoster(ctx, other, Image{"image/png", []byte("other")}))
	expect("first", poster, other)

	poster.Drawn, poster.Look, poster.Tag = []string{"one", "two"}, "badge", "/thumb/2"
	check(s.UpdateDrawnPoster(ctx, poster))
	expect("first", poster, other)
	if original, _, err := s.OriginalPoster(ctx, "plex/main", "1"); err != nil || original.Tag != "/thumb/2" || original.Type != "image/png" {
		t.Errorf("original = %+v, %v", original, err)
	}

	poster = DrawnPoster{Server: "plex/main", Item: "1", Drawn: []string{"four"}}
	check(s.AddDrawnPoster(ctx, poster, Image{"image/jpeg", []byte("second")}))
	expect("second", poster, other)

	check(s.RemoveDrawnPoster(ctx, "plex/main", "1"))
	expect("", other)
}
