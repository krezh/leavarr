package media

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// DiskName returns the last part of a path in lower case. Services can see the
// same files below different folders.
func DiskName(path string) string {
	path = strings.TrimRight(path, `/\`)
	return strings.ToLower(path[strings.LastIndexAny(path, `/\`)+1:])
}

// fileSizes returns the sizes of a movie's files, with 0 for each that isn't
// known.
func (i *LibraryItem) fileSizes() []int64 {
	if i.Kind == Series {
		return nil
	}
	var sizes []int64
	for _, file := range i.Files {
		size, _ := strconv.ParseInt(file[strings.LastIndex(file, ":")+1:], 10, 64)
		sizes = append(sizes, size)
	}
	return sizes
}

// Apart reports whether the copy surely has other files than the manager.
func (m *ManagedItem) Apart(item *LibraryItem) bool {
	if m.OnDisk == "" || len(item.OnDisk) == 0 || slices.Contains(item.OnDisk, m.OnDisk) || slices.Contains(item.OnDisk, "") {
		return false
	}
	if m.Kind == Series {
		return true
	}
	sizes := item.fileSizes()
	return m.FileSize > 0 && len(sizes) > 0 && !slices.Contains(sizes, 0) && !slices.Contains(sizes, m.FileSize)
}

// SameFiles reports whether two copies seem to have a file in common.
func (i *LibraryItem) SameFiles(other *LibraryItem) bool {
	common := func(name string) bool { return name != "" && slices.Contains(other.OnDisk, name) }
	sizes := other.fileSizes()
	return slices.ContainsFunc(i.OnDisk, common) ||
		slices.ContainsFunc(i.fileSizes(), func(size int64) bool { return size > 0 && slices.Contains(sizes, size) })
}

// diskKeys returns what the title has on the disk.
func (t *Title) diskKeys() []string {
	var keys []string
	add := func(names []string, sizes []int64) {
		for _, name := range names {
			if name != "" {
				keys = append(keys, "name/"+name)
			}
		}
		for _, size := range sizes {
			if size > 0 {
				keys = append(keys, fmt.Sprint("size/", size))
			}
		}
	}
	for i := range t.Library {
		add(t.Library[i].OnDisk, t.Library[i].fileSizes())
	}
	for _, item := range t.Managed {
		add([]string{item.OnDisk}, []int64{item.FileSize})
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// couldBe reports whether two titles with the same name could be one. Services
// can be a year apart.
func (t *Title) couldBe(other *Title) bool {
	if t.Kind == Movie && t.Year != 0 && other.Year != 0 && max(t.Year-other.Year, other.Year-t.Year) > 1 {
		return false
	}
	return !t.apart(other)
}

// markDoubles finds the titles that could be the same, although no ID says so,
// and returns those of each. The same files are enough even if the IDs say that
// they aren't.
func markDoubles(titles map[string]*Title) map[*Title][]*Title {
	doubles := map[*Title][]*Title{}
	named, stored := map[string][]*Title{}, map[string][]*Title{}
	add := func(to map[string][]*Title, key string, t *Title) {
		if !slices.Contains(to[key], t) {
			to[key] = append(to[key], t)
		}
	}
	for _, t := range titles {
		addName := func(name string) {
			if strings.ContainsFunc(name, inName) {
				add(named, nameKey(t.Kind, name, 0), t)
			}
		}
		for _, item := range t.Library {
			addName(item.Title)
		}
		for _, item := range t.Managed {
			addName(item.Title)
		}
		for _, key := range t.diskKeys() {
			add(stored, string(t.Kind)+"/"+key, t)
		}
	}
	mark := func(groups map[string][]*Title, same func(a, b *Title) bool) {
		for _, group := range groups {
			for _, t := range group {
				for _, other := range group {
					if t == other || slices.Contains(doubles[t], other) || !same(t, other) {
						continue
					}
					doubles[t] = append(doubles[t], other)
					for _, item := range other.Library {
						t.Doubles = append(t.Doubles, item.Server)
					}
				}
			}
		}
	}
	mark(named, (*Title).couldBe)
	mark(stored, func(_, _ *Title) bool { return true })
	for _, t := range titles {
		slices.Sort(t.Doubles)
		t.Doubles = slices.Compact(t.Doubles)
	}
	return doubles
}
