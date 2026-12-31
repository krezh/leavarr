package fake

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Services are stand-ins that remember what was changed.
type Services struct {
	services map[string]service

	mu      sync.Mutex
	changes []string
	playing string
	broken  string
	// forbidden is what is answered with 403.
	forbidden string
	// failing is what can't be read.
	failing string
	busy    string
	// imports has what else a manager imported, by its name.
	imports map[string][]map[string]any
	// torrents is what qBittorrent lists instead, if that was changed.
	torrents string

	files map[string]bool
	tags  []map[string]any
	// tagged has the IDs of the tags that titles got, by manager and ID.
	tagged  map[string][]int
	added   []map[string]any
	noticed bool
	refused bool
	// unclear is what is done although the answer is an error.
	unclear string
	// lingers is true if Plex keeps listing what a manager deleted.
	lingers bool
	// before runs once when a request that starts with awaited arrives.
	awaited string
	before  func()
	// sizes has the changed sizes of the files of movies in Radarr.
	sizes map[string]int64
	// episode is when Plex and Jellyfin got the last episode, or zero.
	episode time.Time
	// requested has when titles were requested again, by their entry's ID.
	requested map[int]time.Time
	// withdrawn has the requests that are gone, by ID.
	withdrawn map[string]bool
	continues bool
	// extra is how many episodes Plex has that Sonarr doesn't.
	extra int
	// deleted has the titles that are gone, by service and ID.
	deleted map[string]bool
	// collected has the items of each collection, by server and name.
	collected map[string][]string
	excluded  map[string][]map[string]any
	// posters has the posters of items, by service and ID.
	posters map[string]*itemPoster
}

// New returns stand-ins in which nothing was changed.
func New() *Services {
	return &Services{services: routes(), files: map[string]bool{}, deleted: map[string]bool{}, requested: map[int]time.Time{}, collected: map[string][]string{}, excluded: map[string][]map[string]any{}, posters: map[string]*itemPoster{}, tagged: map[string][]int{}}
}

// Tag gives titles in a manager a tag, such as 50 for the first new one.
func (s *Services) Tag(name string, tag int, ids ...int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		key := fmt.Sprint(name, " ", id)
		s.tagged[key] = append(s.tagged[key], tag)
	}
}

// Tagged returns the titles in a manager that got a tag.
func (s *Services) Tagged(name string, tag int) []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := []int{}
	for key, tags := range s.tagged {
		if id, ok := strings.CutPrefix(key, name+" "); ok && slices.Contains(tags, tag) {
			number, _ := strconv.Atoi(id)
			ids = append(ids, number)
		}
	}
	slices.Sort(ids)
	return ids
}

// editTags does what the editor of a manager does with tags.
func (s *Services) editTags(name string, body map[string]any) {
	ids, _ := body["movieIds"].([]any)
	if name == "sonarr" {
		ids, _ = body["seriesIds"].([]any)
	}
	tags, _ := body["tags"].([]any)
	for _, id := range ids {
		key := fmt.Sprint(name, " ", id)
		for _, tag := range tags {
			number := int(tag.(float64))
			s.tagged[key] = slices.DeleteFunc(s.tagged[key], func(t int) bool { return t == number })
			if body["applyTags"] == "add" {
				s.tagged[key] = append(s.tagged[key], number)
			}
		}
	}
}

// showTags adds the tags that a title got.
func (s *Services) showTags(name string, title map[string]any) {
	if tags := s.tagged[fmt.Sprint(name, " ", title["id"])]; len(tags) > 0 {
		had, _ := title["tags"].([]any)
		for _, tag := range tags {
			had = append(had, tag)
		}
		title["tags"] = had
	}
}

// Changes returns every change, such as "radarr DELETE /api/v3/movie/1".
func (s *Services) Changes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.changes)
}

// Play makes someone watch the item with this ID on Plex.
func (s *Services) Play(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.playing = id
}

// Forget makes a manager lose a file.
func (s *Services) Forget(name string, file int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[fmt.Sprint(name, " ", file)] = true
}

// Notice makes Seerr see that files are gone.
func (s *Services) Notice() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noticed = true
}

// Collect puts items in a collection.
func (s *Services) Collect(name string, items ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.collected[name] = append(s.collected[name], items...)
}

// Collected returns the items of a collection, such as "plex Leaving soon".
func (s *Services) Collected(name string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.collected[name])
}

// Request requests a title again.
func (s *Services) Request(tmdb int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requested[tmdb] = time.Now().Add(time.Second)
}

// Break makes changes that start with this text fail.
func (s *Services) Break(change string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broken = change
}

// Forbid makes a service refuse changes that start with this text.
func (s *Services) Forbid(change string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forbidden = change
}

// Fail makes requests that start with this text, such as "plex GET /library",
// fail.
func (s *Services) Fail(request string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing = request
}

// Import makes a manager get files of a title from a torrent.
func (s *Services) Import(name string, id int, download string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.imports == nil {
		s.imports = map[string][]map[string]any{}
	}
	s.imports[name] = append(s.imports[name], map[string]any{"id": 100 + len(s.imports[name]), "movieId": id, "downloadId": download})
}

// history returns the imports that a manager has.
func (s *Services) history(name string, has func(record map[string]any) bool) []map[string]any {
	var page struct{ Records []map[string]any }
	if err := json.Unmarshal([]byte(s.services[name].routes["/api/v3/history"].first), &page); err != nil {
		panic(err)
	}
	records := []map[string]any{}
	for _, record := range slices.Concat(page.Records, s.imports[name]) {
		if has(record) {
			records = append(records, record)
		}
	}
	return records
}

// Torrents changes what qBittorrent lists.
func (s *Services) Torrents(list string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.torrents = list
}

// Confuse makes changes that start with this text happen, but answers them with
// an error.
func (s *Services) Confuse(change string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unclear = change
}

// Delay answers the next change that starts with this text with a request to
// slow down.
func (s *Services) Delay(change string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = change
}

// Leave makes a manager lose a title that the media servers keep.
func (s *Services) Leave(name string, id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleted[fmt.Sprint(name, " ", id)], s.lingers = true, true
}

// Linger makes Plex keep listing what a manager deletes, or stop doing that.
func (s *Services) Linger(lingers bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lingers = lingers
}

// Before does something once, when a request such as "sonarr GET /api/v3/tag"
// arrives and before it is answered.
func (s *Services) Before(request string, do func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.awaited, s.before = request, do
}

// Resize changes the size of a movie's file in Radarr, but not that of the movie.
func (s *Services) Resize(movie int, size int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes = map[string]int64{strconv.Itoa(movie): size}
}

// AddEpisode gives every series on the media servers an episode.
func (s *Services) AddEpisode(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episode = at
}

func (s *Services) arrives(request string) {
	s.mu.Lock()
	do := s.before
	if do == nil || !strings.HasPrefix(request, s.awaited) {
		s.mu.Unlock()
		return
	}
	s.before = nil
	s.mu.Unlock()
	do()
}

func (s *Services) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	path := "/" + rest
	s.arrives(name + " " + r.Method + " " + path)
	service, ok := s.services[name]
	switch {
	case !ok:
		http.NotFound(w, r)
		return
	case r.Header.Get(service.header) != service.value || strings.Contains(r.URL.RawQuery, Key):
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failing != "" && strings.HasPrefix(name+" "+r.Method+" "+path, s.failing) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodGet {
		s.change(w, r, name, path)
		return
	}
	if name == "plex" && path == "/photo/:/transcode" {
		if data := s.converted(r.URL.Query()); data != nil {
			_, _ = w.Write(data)
			return
		}
	}
	if s.getPoster(w, name, path) || (name == "discord" && s.getDiscord(w, r, path)) {
		return
	}
	if body, ok := s.current(name, path, r.URL.Query()); ok {
		_ = json.NewEncoder(w).Encode(body)
		return
	}
	found, body, ok := service.find(path, r.URL.Query())
	if !ok {
		http.NotFound(w, r)
		return
	}
	if name == "plex" && strings.HasPrefix(path, "/library/sections/") && strings.HasSuffix(path, "/all") {
		body = s.library(found, r.URL.Query().Get("X-Plex-Container-Start"))
	}
	_, _ = w.Write([]byte(s.withPosters(name, body)))
}

// inPlex has the item that Plex has of what a manager deletes.
var inPlex = map[string]string{"radarr 1": "10", "radarr 2": "11", "radarr 3": "12", "sonarr 5": "20"}

// deletedInPlex reports whether Plex doesn't list an item any more.
func (s *Services) deletedInPlex(id string) bool {
	if s.deleted["plex "+id] {
		return true
	}
	for managed, item := range inPlex {
		if item == id && s.deleted[managed] && !s.lingers {
			return true
		}
	}
	return false
}

// library returns a page of a Plex library without what is gone.
func (s *Services) library(found route, start string) string {
	there := slices.DeleteFunc(itemsOf(found.first, found.later), func(item map[string]any) bool { return s.deletedInPlex(fmt.Sprint(item["ratingKey"])) })
	from, _ := strconv.Atoi(start)
	from = min(from, len(there))
	to := min(from+max(len(itemsOf(found.first)), 1), len(there))
	data, err := json.Marshal(map[string]any{"MediaContainer": map[string]any{"totalSize": len(there), "Metadata": there[from:to]}})
	if err != nil {
		panic(err)
	}
	return string(data)
}

// find returns the route of a request and the page that it asks for.
func (s service) find(path string, query url.Values) (found route, page string, ok bool) {
	most := -1
	for pattern, candidate := range s.routes {
		wantPath, wantQuery, _ := strings.Cut(pattern, "?")
		if want, _ := url.ParseQuery(wantQuery); wantPath == path && len(want) > most && contains(query, want) {
			found, most = candidate, len(want)
		}
	}
	for _, offset := range []string{"X-Plex-Container-Start", "startIndex", "start", "skip"} {
		if start := query.Get(offset); start != "" && start != "0" {
			return found, found.later, most >= 0
		}
	}
	return found, found.first, most >= 0
}

func (s *Services) list(name, path string) []map[string]any {
	var list []map[string]any
	if err := json.Unmarshal([]byte(s.services[name].routes[path].first), &list); err != nil {
		panic(err)
	}
	return list
}

// requests returns a page of the requests in Seerr that weren't withdrawn.
func (s *Services) requests(skip string) []map[string]any {
	if skip != "" && skip != "0" {
		return []map[string]any{}
	}
	var page struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(s.services["seerr"].routes["/api/v1/request"].first), &page); err != nil {
		panic(err)
	}
	return slices.DeleteFunc(page.Results, func(request map[string]any) bool { return s.withdrawn[fmt.Sprint(request["id"])] })
}

// Withdraw removes a request from Seerr.
func (s *Services) Withdraw(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.withdrawn == nil {
		s.withdrawn = map[string]bool{}
	}
	s.withdrawn[strconv.Itoa(id)] = true
}

// Shift makes Plex number an episode more than Sonarr does.
func (s *Services) Shift() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.extra = 1
}

// Continue makes Sonarr expect more episodes of every series.
func (s *Services) Continue() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.continues = true
}

func (s *Services) gone(name string, id any) bool { return s.files[fmt.Sprint(name, " ", id)] }

// itemsOf returns what is on these pages of Plex.
func itemsOf(pages ...string) []map[string]any {
	list := []map[string]any{}
	for _, body := range pages {
		var page struct {
			MediaContainer struct{ Metadata []map[string]any }
		}
		if body == "" {
			continue
		}
		if err := json.Unmarshal([]byte(body), &page); err != nil {
			panic(err)
		}
		list = append(list, page.MediaContainer.Metadata...)
	}
	return list
}

func withID(list []map[string]any, name string, query url.Values) []map[string]any {
	return slices.DeleteFunc(list, func(item map[string]any) bool { return fmt.Sprint(item[name]) != query.Get(name) })
}

// Add makes Radarr know a movie without a file.
func (s *Services) Add(id, tmdb int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.added = append(s.added, map[string]any{"id": id, "tmdbId": tmdb})
}

func (s *Services) movies() []map[string]any {
	list := append(s.list("radarr", "/api/v3/movie"), s.added...)
	list = slices.DeleteFunc(list, func(movie map[string]any) bool { return s.deleted[fmt.Sprint("radarr ", movie["id"])] })
	for _, movie := range list {
		s.showTags("radarr", movie)
		if size, ok := s.sizes[fmt.Sprint(movie["id"])]; ok {
			movie["movieFile"].(map[string]any)["size"] = size
		}
		if file, ok := movie["movieFile"].(map[string]any); ok && s.gone("radarr", file["id"]) {
			movie["hasFile"], movie["sizeOnDisk"] = false, 0
			delete(movie, "movieFile")
		}
	}
	return list
}

func (s *Services) episodes() []map[string]any {
	list := s.list("sonarr", "/api/v3/episode")
	for _, episode := range list {
		if s.gone("sonarr", episode["episodeFileId"]) {
			episode["hasFile"] = false
			delete(episode, "episodeFile")
			delete(episode, "episodeFileId")
		}
	}
	return list
}

func (s *Services) episodeFiles() []map[string]any {
	files := []map[string]any{}
	for _, episode := range s.episodes() {
		if file, ok := episode["episodeFile"].(map[string]any); ok {
			file["id"] = episode["episodeFileId"]
			files = append(files, file)
		}
	}
	return files
}

func (s *Services) series() []map[string]any {
	list := slices.DeleteFunc(s.list("sonarr", "/api/v3/series"), func(series map[string]any) bool { return s.deleted[fmt.Sprint("sonarr ", series["id"])] })
	files, size := s.episodeFiles(), 0.0
	for _, file := range files {
		size += file["size"].(float64)
	}
	for _, series := range list {
		s.showTags("sonarr", series)
		if s.continues {
			series["status"] = "continuing"
		}
		if len(files) < len(s.list("sonarr", "/api/v3/episode"))-1 {
			maps.Copy(series["statistics"].(map[string]any), map[string]any{"episodeFileCount": len(files), "sizeOnDisk": size})
		}
	}
	return list
}

// current returns what depends on the changes.
func (s *Services) current(name, path string, query url.Values) (any, bool) {
	byID := func(list []map[string]any) (any, bool) {
		id := path[strings.LastIndex(path, "/")+1:]
		index := slices.IndexFunc(list, func(item map[string]any) bool { return fmt.Sprint(item["id"]) == id })
		if index < 0 {
			return nil, false
		}
		return list[index], true
	}
	switch at := name + path; {
	case strings.HasSuffix(at, "arr/api/v3/history") && query.Has("downloadId"):
		records := s.history(name, func(record map[string]any) bool { return record["downloadId"] == query.Get("downloadId") })
		return map[string]any{"totalRecords": len(records), "records": records}, true
	case strings.HasSuffix(at, "arr/api/v3/history/movie") || strings.HasSuffix(at, "arr/api/v3/history/series"):
		id := query.Get("movieId") + query.Get("seriesId")
		return s.history(name, func(record map[string]any) bool { return fmt.Sprint(record["movieId"]) == id }), true
	case at == "qbittorrent/api/v2/torrents/info" && s.torrents != "":
		return json.RawMessage(s.torrents), true
	case strings.HasSuffix(at, "arr/api/v3/tag"):
		return append(s.list(name, "/api/v3/tag"), s.tags...), true
	case strings.HasPrefix(at, "seerr/api/v1/movie/") || strings.HasPrefix(at, "seerr/api/v1/tv/"):
		status := 5
		if s.noticed {
			status = 7
		}
		// The ID of its entry is that of the title, plus 1,000.
		id, _ := strconv.Atoi(path[strings.LastIndex(path, "/")+1:])
		if s.deleted[fmt.Sprint("seerr ", id+1000)] {
			return map[string]any{}, true
		}
		requests := []map[string]any{}
		for _, request := range s.requests(query.Get("skip")) {
			if request["media"].(map[string]any)["tmdbId"] == float64(id) && (request["type"] == "tv") == strings.Contains(path, "/tv/") {
				requests = append(requests, request)
			}
		}
		if at, ok := s.requested[id]; ok {
			requests = append(requests, map[string]any{"createdAt": at})
		}
		return map[string]any{"mediaInfo": map[string]any{"id": id + 1000, "status": status, "requests": requests}}, true
	case at == "seerr/api/v1/request":
		list := s.requests(query.Get("skip"))
		return map[string]any{"pageInfo": map[string]any{"results": len(s.requests(""))}, "results": list}, true
	case at == "plex/library/sections/1/all" && query.Get("type") == "18":
		list := []map[string]any{{"ratingKey": "90", "title": "Favourites"}}
		if _, ok := s.collected["plex Leaving soon"]; ok {
			list = append(list, map[string]any{"ratingKey": "91", "title": "Leaving soon"})
		}
		return map[string]any{"MediaContainer": map[string]any{"totalSize": len(list), "Metadata": list}}, true
	case at == "plex/library/sections/2/all" && query.Get("type") == "18":
		list := []map[string]any{}
		if _, ok := s.collected["plex shows"]; ok {
			list = append(list, map[string]any{"ratingKey": "92", "title": "Leaving soon"})
		}
		return map[string]any{"MediaContainer": map[string]any{"totalSize": len(list), "Metadata": list}}, true
	case at == "plex/library/collections/92/children":
		list := []map[string]any{}
		for _, id := range s.collected["plex shows"] {
			list = append(list, map[string]any{"ratingKey": id})
		}
		return map[string]any{"MediaContainer": map[string]any{"totalSize": len(list), "Metadata": list}}, true
	case at == "plex/library/collections/91/children":
		list := []map[string]any{}
		for _, id := range s.collected["plex Leaving soon"] {
			list = append(list, map[string]any{"ratingKey": id})
		}
		return map[string]any{"MediaContainer": map[string]any{"totalSize": len(list), "Metadata": list}}, true
	case at == "jellyfin/Items" && query.Get("includeItemTypes") == "BoxSet":
		list := []map[string]any{}
		if _, ok := s.collected["jellyfin Leaving soon"]; ok {
			list = append(list, map[string]any{"Id": "C1", "Name": "Leaving soon"})
		}
		return map[string]any{"TotalRecordCount": len(list), "Items": list}, true
	case at == "jellyfin/Items" && query.Get("parentId") == "c1", at == "jellyfin/Items" && query.Get("parentId") == "C1":
		list := []map[string]any{}
		for _, id := range s.collected["jellyfin Leaving soon"] {
			list = append(list, map[string]any{"Id": id})
		}
		return map[string]any{"TotalRecordCount": len(list), "Items": list}, true
	case at == "jellyfin/Items" && query.Get("includeItemTypes") == "Episode":
		list := []map[string]any{}
		if !s.episode.IsZero() {
			list = append(list, map[string]any{"Id": "e1", "DateCreated": s.episode})
		}
		return map[string]any{"TotalRecordCount": len(list), "Items": list}, true
	case at == "plex/status/sessions" && s.playing != "":
		return map[string]any{"MediaContainer": map[string]any{"Metadata": []map[string]string{{"ratingKey": s.playing}}}}, true
	case at == "plex/library/sections/2/all" && query.Get("type") == "4":
		list := []map[string]any{}
		for number := range 2 + s.extra {
			list = append(list, map[string]any{"ratingKey": strconv.Itoa(21 + number), "grandparentRatingKey": "20", "parentIndex": 1, "index": 1 + number})
		}
		return map[string]any{"MediaContainer": map[string]any{"totalSize": len(list), "Metadata": list}}, true
	case strings.HasPrefix(at, "plex/library/metadata/"):
		id := strings.TrimPrefix(at, "plex/library/metadata/")
		if parent, ok := strings.CutSuffix(id, "/children"); ok {
			children := []map[string]any{}
			switch {
			case parent == "20":
				// Plex also has an entry for all episodes, without a key.
				children = append(children, map[string]any{"title": "All episodes"}, map[string]any{"ratingKey": "25", "index": 1})
			case !s.episode.IsZero():
				children = append(children, map[string]any{"ratingKey": "26", "addedAt": s.episode.Unix()})
			}
			return map[string]any{"MediaContainer": map[string]any{"totalSize": len(children), "Metadata": children}}, true
		}
		ids, list := strings.Split(id, ","), []any{}
		for i, all := range []string{"/library/sections/1/all?type=1", "/library/sections/2/all?type=2"} {
			found := s.services["plex"].routes[all]
			for _, item := range itemsOf(found.first, found.later) {
				if key := fmt.Sprint(item["ratingKey"]); slices.Contains(ids, key) && !s.deletedInPlex(key) {
					item["librarySectionID"] = i + 1
					if i == 1 {
						item["Location"] = []map[string]string{{"path": "/tv/Some Show"}}
					}
					list = append(list, item)
				}
			}
		}
		return map[string]any{"MediaContainer": map[string]any{"Metadata": list}}, len(list) > 0
	case at == "radarr/api/v3/movie" && query.Has("tmdbId"):
		return withID(s.movies(), "tmdbId", query), true
	case at == "sonarr/api/v3/series" && query.Has("tvdbId"):
		return withID(s.series(), "tvdbId", query), true
	case at == "radarr/api/v3/movie":
		return s.movies(), true
	case at == "sonarr/api/v3/episode":
		return s.episodes(), true
	case at == "sonarr/api/v3/series":
		return s.series(), true
	case strings.HasPrefix(at, "radarr/api/v3/movie/"):
		return byID(s.movies())
	case strings.HasPrefix(at, "sonarr/api/v3/series/"):
		return byID(s.series())
	case at == "radarr/api/v3/moviefile":
		files := []any{}
		for _, movie := range s.movies() {
			if file, ok := movie["movieFile"]; ok && fmt.Sprint(movie["id"]) == query.Get("movieId") {
				files = append(files, file)
			}
		}
		return files, true
	case at == "radarr/api/v3/exclusions" || at == "sonarr/api/v3/importlistexclusion":
		return append([]map[string]any{}, s.excluded[name]...), true
	}
	return nil, false
}

// change accepts only what Leavarr needs.
func (s *Services) change(w http.ResponseWriter, r *http.Request, name, path string) {
	data, _ := io.ReadAll(r.Body)
	change := strings.TrimSpace(name + " " + r.Method + " " + path + " " + string(data))
	if s.broken != "" && strings.HasPrefix(change, s.broken) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if s.forbidden != "" && strings.HasPrefix(change, s.forbidden) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if s.busy != "" && strings.HasPrefix(change, s.busy) {
		s.busy = ""
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if name == "discord" && s.changeDiscord(w, r, path, data) {
		return
	}
	if s.changePoster(r, name, path, data) {
		s.changes = append(s.changes, strings.TrimSpace(name+" "+r.Method+" "+path+" "+r.URL.RawQuery))
		return
	}
	var body map[string]any
	if r.Header.Get("Content-Type") == "application/json" {
		if err := json.Unmarshal(data, &body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	status := http.StatusOK
	parent, last := path[:strings.LastIndex(path, "/")], path[strings.LastIndex(path, "/")+1:]
	_, err := strconv.Atoi(last)
	number := err == nil
	query := r.URL.Query()
	items := strings.Split(query.Get("ids"), ",")
	if uri := query.Get("uri"); uri != "" {
		items = strings.Split(strings.TrimPrefix(uri, "server://plex-id/com.plexapp.plugins.library/library/metadata/"), ",")
	}
	if len(query) > 0 {
		change += "?" + r.URL.RawQuery
	}
	var answer any
	collected := name + " Leaving soon"
	switch at := name + " " + r.Method + " "; {
	case at+path == "radarr PUT /api/v3/movie/editor", at+path == "sonarr PUT /api/v3/series/editor":
		s.editTags(name, body)
	case at+path == "sonarr PUT /api/v3/episode/monitor":
	case at+path == "gotify POST /message" && body["message"] != "":
	case name == "webhook" && r.Method == http.MethodPost && body["event"] != nil:
	case at+path == "discord POST /hook" && body["content"] != "":
		status = http.StatusNoContent
	case at+path == "radarr POST /api/v3/exclusions", at+path == "sonarr POST /api/v3/importlistexclusion":
		s.excluded[name] = append(s.excluded[name], body)
		status = http.StatusCreated
	case at+path == "radarr POST /api/v3/tag", at+path == "sonarr POST /api/v3/tag":
		answer = map[string]any{"id": 50, "label": body["label"]}
		s.tags = append(s.tags, answer.(map[string]any))
	case at+path == "seerr POST /api/v1/request":
		status, answer = http.StatusCreated, map[string]any{"id": 40}
	case at+path == "plex POST /library/collections" && query.Get("title") == "Leaving soon" && query.Get("sectionId") == "1",
		at+path == "jellyfin POST /Collections" && query.Get("name") == "Leaving soon":
		s.collected[collected] = items
	case at+path == "plex POST /library/collections" && query.Get("sectionId") == "2" && query.Get("type") == "2":
		s.collected["plex shows"] = items
	case at+parent == "plex DELETE /library/collections/92/items":
		s.collected["plex shows"] = slices.DeleteFunc(s.collected["plex shows"], func(id string) bool { return id == last })
	case at+path == "plex PUT /library/collections/91/items", at+path == "jellyfin POST /Collections/c1/Items":
		s.collected[collected] = append(s.collected[collected], items...)
	case at+parent == "plex DELETE /library/collections/91/items":
		s.collected[collected] = slices.DeleteFunc(s.collected[collected], func(id string) bool { return id == last })
	case at+path == "jellyfin DELETE /Collections/c1/Items":
		s.collected[collected] = slices.DeleteFunc(s.collected[collected], func(id string) bool { return slices.Contains(items, id) })
	case number && query.Get("deleteFiles") == "true" && (at+parent == "radarr DELETE /api/v3/movie" || at+parent == "sonarr DELETE /api/v3/series"):
		s.deleted[name+" "+last] = true
	case number && at+parent == "seerr DELETE /api/v1/media":
		s.deleted[name+" "+last] = true
		status = http.StatusNoContent
	case at+path == "sonarr DELETE /api/v3/episodefile/bulk":
		for _, id := range body["episodeFileIds"].([]any) {
			s.files[fmt.Sprint(name, " ", id)] = true
		}
	case at+path == "qbittorrent POST /api/v2/torrents/delete" && r.Header.Get("Content-Type") == "application/x-www-form-urlencoded":
	case number && at+parent == "plex DELETE /library/metadata":
		s.deleted[name+" "+last] = true
	case at+parent == "jellyfin DELETE /Items":
		status = http.StatusNoContent
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.changes = append(s.changes, change)
	if s.unclear != "" && strings.HasPrefix(change, s.unclear) {
		status, answer = http.StatusInternalServerError, nil
	}
	w.WriteHeader(status)
	if answer != nil {
		_ = json.NewEncoder(w).Encode(answer)
	}
}

// ReturnFile restores a file hidden by Forget.
func (s *Services) ReturnFile(name string, file int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, fmt.Sprint(name, " ", file))
}
