// Package fake has stand-ins for the connected services, for tests.
package fake

import (
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Poster is the image of the only title with a poster.
const Poster = "\x89PNG\r\n\x1a\nposter"

// Key is the API key that every service accepts.
const Key = "test-key"

func ago(days int) time.Time        { return time.Now().AddDate(0, 0, -days) }
func unixAgo(days int) string       { return strconv.FormatInt(ago(days).Unix(), 10) }
func isoAgo(days int) string        { return ago(days).UTC().Format(time.RFC3339) }
func page(body, empty string) route { return route{body, empty} }

// route has the response of the first page and of later pages.
type route struct{ first, later string }

type service struct {
	header, value string
	routes        map[string]route
}

// Handler serves all services, each below its own path such as /plex. Any
// request without the right key fails.
func Handler() http.Handler { return New() }

func routes() map[string]service {
	return map[string]service{
		"plex": {"X-Plex-Token", Key, map[string]route{
			"/status/sessions":                       {`{"MediaContainer":{"size":0}}`, ""},
			"/identity":                              {`{"MediaContainer":{"machineIdentifier":"plex-id","version":"1.0"}}`, ""},
			"/library/sections":                      {`{"MediaContainer":{"Directory":[{"key":"1","type":"movie","title":"Movies"},{"key":"2","type":"show","title":"Shows"},{"key":"3","type":"artist","title":"Music"}]}}`, ""},
			"/library/sections/1/genre":              {`{"MediaContainer":{"Directory":[{"key":"7","title":"Drama"}]}}`, ""},
			"/library/sections/1/label":              {`{"MediaContainer":{"Directory":[{"key":"8","title":"Keep"}]}}`, ""},
			"/library/sections/2/genre":              {`{"MediaContainer":{}}`, ""},
			"/library/sections/2/label":              {`{"MediaContainer":{}}`, ""},
			"/library/sections/1/all?type=1&genre=7": {`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"10"}]}}`, ""},
			"/library/sections/1/all?type=1&label=8": {`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"12"}]}}`, ""},
			"/library/sections/1/all?type=18":        {`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"90","title":"Favourites"}]}}`, ""},
			"/library/sections/2/all?type=18":        {`{"MediaContainer":{"totalSize":0}}`, ""},
			"/library/collections/90/children":       {`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"12"}]}}`, ""},
			"/library/sections/1/all?type=1": {`{"MediaContainer":{"totalSize":4,"Metadata":[
				{"ratingKey":"10","guid":"plex://movie/old","thumb":"/library/metadata/10/thumb/1","title":"Old Movie","year":2001,"addedAt":` + unixAgo(400) + `,"rating":5.5,"audienceRating":7.5,"Rating":[{"value":1}],"Guid":[{"id":"tmdb://100"},{"id":"imdb://tt100"}],"Media":[{"videoResolution":"4k","Part":[{"id":1010,"size":4000000000}]}]},
				{"ratingKey":"11","guid":"plex://movie/seen","title":"Seen Movie","year":2002,"addedAt":` + unixAgo(400) + `,"Guid":[{"id":"tmdb://101"}],"Media":[{"videoResolution":"1080","Part":[{"id":1011,"size":2000000000}]}]}]}}`,
				`{"MediaContainer":{"totalSize":4,"Metadata":[
				{"ratingKey":"12","title":"Seeding Movie","year":2003,"addedAt":` + unixAgo(400) + `,"Guid":[{"id":"tmdb://102"}]},
				{"ratingKey":"13","title":"Unmanaged Movie","year":2004,"addedAt":` + unixAgo(400) + `,"Guid":[{"id":"tmdb://103"}],"Media":[{"videoResolution":"1080","Part":[{"id":1013,"size":1000000000}]}]}]}}`},
			"/photo/:/transcode?url=/library/metadata/10/thumb/1": {Poster, ""},
			"/library/sections/2/all?type=3":                      {`{"MediaContainer":{"totalSize":2,"Metadata":[{"ratingKey":"24","parentRatingKey":"20","index":0,"title":"Specials","thumb":"/library/metadata/20/thumb/1"},{"ratingKey":"25","parentRatingKey":"20","index":1,"title":"Season 1","thumb":"/library/metadata/25/thumb/1"}]}}`, ""},
			"/library/sections/2/all?type=2":                      {`{"MediaContainer":{"totalSize":1,"Metadata":[{"ratingKey":"20","title":"Some Show","year":2010,"addedAt":` + unixAgo(300) + `,"Guid":[{"id":"tvdb://200"}]}]}}`, ""},
		}},
		"jellyfin": {"Authorization", `MediaBrowser Token="` + Key + `"`, map[string]route{
			"/Sessions":                            {`[{"Id":"idle"}]`, ""},
			"/System/Info":                         {`{"Version":"12.0","Id":"jf"}`, ""},
			"/Items?includeItemTypes=Movie,Series": page(`{"TotalRecordCount":1,"Items":[{"Id":"AAAA-1","Name":"Old Movie","Type":"Movie","ProductionYear":2001,"DateCreated":"`+isoAgo(390)+`","Genres":["Drama"],"Tags":[],"ProviderIds":{"Tmdb":"100"},"MediaSources":[{"Id":"aaaa1","Size":4000000000,"MediaStreams":[{"Type":"Video","Width":3840,"Height":1600}]}]}]}`, `{"TotalRecordCount":1,"Items":[]}`),
			"/Library/VirtualFolders":              {`[{"Name":"Films","ItemId":"f1"},{"Name":"Music","ItemId":"f2"}]`, ""},
			"/Items?includeItemTypes=Movie,Series&parentId=f2": {`{"TotalRecordCount":0,"Items":[]}`, ""},
			"/Items?includeItemTypes=Season":                   {`{"TotalRecordCount":0,"Items":[]}`, ""},
			"/Items?includeItemTypes=BoxSet":                   {`{"TotalRecordCount":0,"Items":[]}`, ""},
		}},
		"radarr": {"X-Api-Key", Key, map[string]route{
			"/api/v3/system/status":  {`{"version":"7.0"}`, ""},
			"/api/v3/tag":            {`[{"id":1,"label":"keep"}]`, ""},
			"/api/v3/qualityprofile": {`[{"id":4,"name":"HD"}]`, ""},
			"/api/v3/history":        {`{"totalRecords":2,"records":[{"id":1,"movieId":3,"downloadId":"ABCDEF"},{"id":2,"movieId":1,"downloadId":"012345"}]}`, ""},
			"/api/v3/movie": {`[
				{"id":1,"title":"Old Movie","year":2001,"tmdbId":100,"imdbId":"tt100","hasFile":true,"sizeOnDisk":4000000000,"monitored":true,"qualityProfileId":4,"tags":[1],"genres":["Drama"],"ratings":{"imdb":{"value":6.5}},"movieFile":{"id":11,"dateAdded":"` + isoAgo(395) + `","size":4000000000,"quality":{"quality":{"resolution":2160}}}},
				{"id":2,"title":"Seen Movie","year":2002,"tmdbId":101,"added":"` + isoAgo(396) + `","hasFile":true,"sizeOnDisk":2000000000,"monitored":true,"qualityProfileId":4,"movieFile":{"id":12,"size":2000000000,"dateAdded":"` + isoAgo(395) + `"}},
				{"id":3,"title":"Seeding Movie","year":2003,"tmdbId":102,"hasFile":true,"sizeOnDisk":3000000000,"monitored":true,"qualityProfileId":4,"movieFile":{"id":13,"size":3000000000,"dateAdded":"` + isoAgo(395) + `"}},
				{"id":4,"title":"Wanted Movie","year":2026,"tmdbId":104,"hasFile":false,"monitored":true,"qualityProfileId":4}]`, ""},
		}},
		"sonarr": {"X-Api-Key", Key, map[string]route{
			"/api/v3/system/status":  {`{"version":"4.0"}`, ""},
			"/api/v3/tag":            {`[]`, ""},
			"/api/v3/qualityprofile": {`[{"id":1,"name":"HD"}]`, ""},
			"/api/v3/history":        {`{"totalRecords":0,"records":[]}`, ""},
			"/api/v3/series":         {`[{"id":5,"title":"Some Show","path":"/data/tv/Some Show","year":2010,"tvdbId":200,"added":"` + isoAgo(301) + `","status":"ended","monitored":true,"qualityProfileId":1,"statistics":{"episodeFileCount":2,"sizeOnDisk":6000000000}}]`, ""},
			"/api/v3/episode": {`[
				{"id":51,"seasonNumber":0,"episodeNumber":1,"hasFile":true,"episodeFileId":1,"episodeFile":{"size":1000000000,"dateAdded":"` + isoAgo(300) + `"}},
				{"id":52,"seasonNumber":1,"episodeNumber":1,"hasFile":true,"episodeFileId":2,"episodeFile":{"size":2000000000,"dateAdded":"` + isoAgo(290) + `"}},
				{"id":53,"seasonNumber":1,"episodeNumber":2,"hasFile":true,"episodeFileId":3,"episodeFile":{"size":3000000000,"dateAdded":"` + isoAgo(280) + `"}},
				{"id":54,"seasonNumber":1,"episodeNumber":3,"hasFile":false}]`, ""},
		}},
		"tracearr": {"Authorization", "Bearer " + Key, map[string]route{
			"/api/v2/public/servers": {`{"tracearr_version":"3.0","data":[{"server_id":"s1","server_name":"Living room","server_type":"jellyfin"},{"server_id":"s2","server_name":"Upstairs","server_type":"plex"}]}`, ""},
			"/api/v2/public/users":   {`{"data":[{"id":"u1","username":"alex-jf","plex_account_id":42,"accounts":[{"server_type":"jellyfin","external_user_id":"BBBB-2"}]},{"id":"u2","username":"alex"},{"id":"u3","username":"robin","plex_account_id":77,"accounts":[{"server_type":"plex","external_user_id":"77","removed_at":"2026-05-04T03:02:01Z"},{"server_type":"jellyfin","external_user_id":"CCCC-3","removed_at":"2026-06-05T04:03:02Z"}]}],"meta":{"nextCursor":null}}`, ""},
			"/api/v2/public/history": {`{"data":[{"id":"p1","server_id":"s1","media_type":"movie","media_title":"Old Movie","year":2001,"rating_key":"aaaa1","percent_complete":20,"watched":false,"started_at":"` + isoAgo(200) + `","user":{"id":"u1","username":"alex-jf"}},
				{"id":"p2","server_id":"s2","media_type":"movie","media_title":"Seen Movie","year":2002,"rating_key":"11","percent_complete":95,"watched":true,"started_at":"` + isoAgo(70) + `","user":{"id":"u1","username":"alex-jf"}},
				{"id":"p3","server_id":"s2","media_type":"movie","media_title":"Gone Movie","year":1999,"rating_key":"999","percent_complete":95,"watched":true,"started_at":"` + isoAgo(5) + `","user":{"id":"u1","username":"alex-jf"}},
				{"id":"p4","server_id":"s2","media_type":"episode","media_title":"One","show_title":"Some Show","season_number":1,"episode_number":1,"rating_key":"21","grandparent_rating_key":"20","percent_complete":100,"watched":true,"started_at":"` + isoAgo(100) + `","user":{"id":"u1","username":"alex-jf"}},
				{"id":"p5","server_id":"s2","media_type":"episode","media_title":"Two","show_title":"Some Show","season_number":1,"episode_number":2,"rating_key":"22","grandparent_rating_key":"20","percent_complete":100,"watched":true,"started_at":"` + isoAgo(99) + `","user":{"id":"u1","username":"alex-jf"}},
				{"id":"p6","server_id":"s2","media_type":"episode","media_title":"One","show_title":"Some Show","season_number":1,"episode_number":1,"rating_key":"21","grandparent_rating_key":"20","percent_complete":100,"watched":true,"started_at":"` + isoAgo(700) + `","user":{"id":"u1","username":"alex-jf"}}],"meta":{"nextCursor":null}}`, ""},
		}},
		"seerr": {"X-Api-Key", Key, map[string]route{
			"/api/v1/status": {`{"version":"3.0"}`, ""},
			"/api/v1/request": page(`{"pageInfo":{"results":3},"results":[
				{"id":1,"type":"movie","status":5,"createdAt":"`+isoAgo(398)+`","media":{"tmdbId":101},"requestedBy":{"id":3,"displayName":"Alex","plexId":42}},
				{"id":2,"type":"tv","status":2,"createdAt":"`+isoAgo(310)+`","media":{"tmdbId":555,"tvdbId":200},"requestedBy":{"id":3,"displayName":"Alex","plexId":42}},
				{"id":3,"type":"movie","status":3,"createdAt":"`+isoAgo(310)+`","media":{"tmdbId":100},"requestedBy":{"id":4,"displayName":"Sam"}}]}`,
				`{"pageInfo":{"results":3},"results":[]}`),
		}},
		"gotify":  {"X-Gotify-Key", Key, nil},
		"discord": {"", "", nil},
		"webhook": {"", "", nil},
		"qbittorrent": {"X-Api-Key", Key, map[string]route{
			"/api/v2/torrents/info": {`[{"hash":"abcdef","state":"stalledUP","seeding_time":864000,"ratio":1.5},{"hash":"012345","state":"stoppedUP","seeding_time":86400,"ratio":2}]`, ""},
		}},
	}
}

func contains(query, want url.Values) bool {
	for name := range want {
		if query.Get(name) != want.Get(name) {
			return false
		}
	}
	return true
}
