package fake

import (
	"crypto/sha1" //nolint:gosec // Plex names uploaded posters by their SHA-1.
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ShownPoster is the poster that a media server shows for an item.
type ShownPoster struct {
	// Source is what Plex calls it.
	Source string
	Locked bool
	Data   []byte
}

type itemPoster struct {
	ShownPoster
	version int
	// images has every poster that Plex keeps, by source.
	images map[string][]byte
	// elsewhere is the source of a poster that Plex only has an address of.
	elsewhere string
}

// MovePoster makes Plex redirect to the current poster of an item. It can still
// convert it.
func (s *Services) MovePoster(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.posters[name].elsewhere = s.posters[name].Source
}

// converted returns what Plex's converter makes of a poster that it has the
// address of.
func (s *Services) converted(query url.Values) []byte {
	for name, poster := range s.posters {
		id := strings.TrimPrefix(name, "plex ")
		if poster.elsewhere != "" && query.Get("url") == fmt.Sprintf("/library/metadata/%s/thumb/%d", id, poster.version) && query.Get("width") == "2000" {
			return poster.images[poster.elsewhere]
		}
	}
	return nil
}

func (p *itemPoster) show(source string, data []byte) {
	p.images[source] = data
	p.Source, p.Data = source, data
	p.version++
}

func (p *itemPoster) sources() []string {
	var list []string
	for source := range p.images {
		list = append(list, source)
	}
	slices.Sort(list)
	return list
}

// SetPoster gives an item another poster, such as "plex 11".
func (s *Services) SetPoster(name, source string, locked bool, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.posters[name] == nil {
		s.posters[name] = &itemPoster{images: map[string][]byte{}}
	}
	s.posters[name].show(source, data)
	s.posters[name].Locked = locked
}

// ShownPoster returns the current poster of an item.
func (s *Services) ShownPoster(name string) ShownPoster {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.posters[name].ShownPoster
}

// ForgetPoster makes Plex lose a poster that isn't shown.
func (s *Services) ForgetPoster(name, source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.posters[name].images, source)
}

// Touch gives the poster of an item another version without changing it.
func (s *Services) Touch(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.posters[name].version++
}

// posterOf returns the item in a path such as /library/metadata/11/posters, and
// what comes after it.
func (s *Services) posterOf(name, path string) (*itemPoster, string) {
	prefix := map[string]string{"plex": "/library/metadata/", "jellyfin": "/Items/"}[name]
	rest, ok := strings.CutPrefix(path, prefix)
	if prefix == "" || !ok {
		return nil, ""
	}
	id, what, _ := strings.Cut(rest, "/")
	return s.posters[name+" "+id], what
}

func (s *Services) getPoster(w http.ResponseWriter, name, path string) bool {
	poster, what := s.posterOf(name, path)
	if poster == nil {
		return false
	}
	var fields, choices []map[string]any
	thumb := fmt.Sprintf("%s/thumb/%d", path, poster.version)
	if poster.Locked {
		fields = append(fields, map[string]any{"name": "thumb", "locked": true})
	}
	for _, source := range poster.sources() {
		choices = append(choices, map[string]any{"ratingKey": source, "selected": source == poster.Source})
	}
	answer := func(metadata any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{"Metadata": metadata}})
	}
	switch {
	case poster.elsewhere != "" && poster.elsewhere == poster.Source && what == fmt.Sprint("thumb/", poster.version):
		w.Header().Set("Location", "https://images.example/poster.jpg")
		w.WriteHeader(http.StatusFound)
	case name == "jellyfin" && what == "Images/Primary", name == "plex" && what == fmt.Sprint("thumb/", poster.version):
		_, _ = w.Write(poster.Data)
	case name == "plex" && what == "":
		answer([]map[string]any{{"thumb": thumb, "Field": fields}})
	case name == "plex" && what == "posters":
		answer(choices)
	default:
		return false
	}
	return true
}

func (s *Services) changePoster(r *http.Request, name, path string, data []byte) bool {
	poster, what := s.posterOf(name, path)
	if poster == nil {
		return false
	}
	switch at := name + " " + r.Method + " " + what; {
	case at == "plex POST posters":
		sum := sha1.Sum(data) //nolint:gosec // As Plex does it.
		folder := ""
		if strings.HasPrefix(path, "/library/metadata/25/") {
			folder = "seasons/1/"
		}
		poster.show("upload://posters/"+folder+hex.EncodeToString(sum[:]), data)
		poster.Locked = true
	case at == "plex PUT poster":
		source := r.URL.Query().Get("url")
		if poster.images[source] == nil {
			return false
		}
		poster.show(source, poster.images[source])
		poster.Locked = true
	case at == "plex PUT " && r.URL.RawQuery == "thumb.locked=0":
		poster.Locked = false
	case at == "jellyfin POST Images/Primary" && strings.HasPrefix(r.Header.Get("Content-Type"), "image/"):
		image, err := base64.StdEncoding.DecodeString(string(data))
		if err != nil {
			return false
		}
		poster.show("", image)
	default:
		return false
	}
	return true
}

// withPosters adds the current posters to a list of items.
func (s *Services) withPosters(name, body string) string {
	key, list, id := "Metadata", "MediaContainer", "ratingKey"
	if name == "jellyfin" {
		key, list, id = "Items", "", "Id"
	}
	var content map[string]any
	if len(s.posters) == 0 || json.Unmarshal([]byte(body), &content) != nil {
		return body
	}
	inside := content
	if list != "" {
		inside, _ = content[list].(map[string]any)
	}
	items, _ := inside[key].([]any)
	for _, entry := range items {
		item, _ := entry.(map[string]any)
		itemID, _ := item[id].(string)
		poster := s.posters[name+" "+strings.ToLower(strings.ReplaceAll(itemID, "-", ""))]
		switch {
		case poster == nil:
		case name == "plex":
			item["thumb"] = fmt.Sprintf("/library/metadata/%s/thumb/%d", itemID, poster.version)
		default:
			item["ImageTags"] = map[string]string{"Primary": fmt.Sprint(poster.version)}
		}
	}
	data, err := json.Marshal(content)
	if err != nil {
		return body
	}
	return string(data)
}
