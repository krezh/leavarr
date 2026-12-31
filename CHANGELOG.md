# Changelog

## [0.1.7](https://github.com/krezh/leavarr/compare/0.1.6...0.1.7) (2026-12-31)


### Performance Improvements

* read the file details of Jellyfin's lists only once ([2750131](https://github.com/krezh/leavarr/commit/2750131c648623081df7e03d05fe14e00902880d))

## [0.1.6](https://github.com/krezh/leavarr/compare/0.1.5...0.1.6) (2026-12-31)


### Bug Fixes

* only warn about unknown settings ([f8444fb](https://github.com/krezh/leavarr/commit/f8444fb1515664cf8062f0dbe85f8e388d7795d1))

## [0.1.5](https://github.com/krezh/leavarr/compare/0.1.4...0.1.5) (2026-12-31)


### Features

* list removed people apart from the others ([b034d5d](https://github.com/krezh/leavarr/commit/b034d5d560698af1426c9fdae713ae14b6ea8686))
* prepare the small posters after each load ([1fa242f](https://github.com/krezh/leavarr/commit/1fa242feb210d745f1d68abfffedd914b55baf2a))
* remove qBittorrent support ([1872a83](https://github.com/krezh/leavarr/commit/1872a835d1a7fcd529ff3f964c9c5d634e65e0cf))


### Performance Improvements

* don't load the import history without a torrent client ([f830b87](https://github.com/krezh/leavarr/commit/f830b87a6a9dc73850ac759907a544c9d23d6d8d))

## [0.1.4](https://github.com/krezh/leavarr/compare/0.1.3...0.1.4) (2026-12-31)


### Bug Fixes

* don't run out of memory when many posters are shown ([187d711](https://github.com/krezh/leavarr/commit/187d7118dbc82bfdf47a9c5d0f1f1915fa1dad9d))

## [0.1.3](https://github.com/krezh/leavarr/compare/0.1.2...0.1.3) (2026-12-31)


### Features

* name the tag of waiting titles after the rule ([2029e83](https://github.com/krezh/leavarr/commit/2029e8330118e1c2f3be0cd20ffed93ab7dee276))
* tag titles in Sonarr and Radarr while they wait to leave ([928bdbf](https://github.com/krezh/leavarr/commit/928bdbf43278ae8cd94f5e747f96ea60bcdadbb5))


### Bug Fixes

* show the time left on posters that Plex doesn't store itself ([aa6920f](https://github.com/krezh/leavarr/commit/aa6920fce1437c104953b659e4b398b48f0e048a))


### Miscellaneous Chores

* add the icon as a PNG ([3d36708](https://github.com/krezh/leavarr/commit/3d367085e136de9323bb9d6a460678ca6ca56998))

## [0.1.2](https://github.com/krezh/leavarr/compare/0.1.1...0.1.2) (2026-12-30)


### Bug Fixes

* sign people out when Plex doesn't accept them anymore ([7ca326c](https://github.com/krezh/leavarr/commit/7ca326ca845e1d879fcee35c2d10a6c3a96839a3))
* start the grace period again when someone watches a title, and keep what could have been watched as another one ([f404f0a](https://github.com/krezh/leavarr/commit/f404f0a230c9520a3d5c6380d006e2356513e1cc))

## [0.1.1](https://github.com/krezh/leavarr/compare/0.1.0...0.1.1) (2026-12-30)


### Features

* **deps:** update dependency svelte (5.63.0 ➔ 5.64.0) ([#3](https://github.com/krezh/leavarr/issues/3)) ([69cb00d](https://github.com/krezh/leavarr/commit/69cb00d6319908a1e115c573bef8eaf9a0858a6b))


### Bug Fixes

* check every hour what people can open on Plex and Jellyfin ([6ee8e84](https://github.com/krezh/leavarr/commit/6ee8e84f5ee939cb15a994f4bcf69579ac2d1534))
* end the links of posters in .jpg, so that CrowdSec doesn't see a crawler ([992b344](https://github.com/krezh/leavarr/commit/992b3440c96bc370a6dbbaea4a3e4bab39c0b944))
* keep titles when Plex and Jellyfin don't agree about them ([513c4a1](https://github.com/krezh/leavarr/commit/513c4a16578cd55db2b442407acdd685d58b3ea0))

## 0.1.0 (2026-12-30)


### Features

* initial commit ([7da44aa](https://github.com/krezh/leavarr/commit/7da44aae35499c2d2410e92fb6d4f5b84a00e69e))
